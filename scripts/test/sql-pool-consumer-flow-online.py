#!/usr/bin/env python3
"""Isolated PostgreSQL/MySQL physical sessions for the real Console pool flow."""

import argparse
from collections import Counter
from contextlib import contextmanager
import hashlib
import tempfile
from concurrent.futures import ThreadPoolExecutor
from importlib import import_module
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import time
from threading import Barrier, Event
from urllib.parse import urlencode
import uuid

from scripts.test import online_browser

SUPPORT = import_module("scripts.test.security-transfer-protection-online")
REGISTRATION = import_module("scripts.test.online-engine-registration")
ROOT = Path(__file__).resolve().parents[2]
NAME = "sql-pool-consumer-flow"
DATABASE = "pool_fixture"
TABLE = "pool_source"
READER = "pool_reader"
READERS = (READER, "pool_reader_next")
PREWARM_READER = "pool_reader_warm"
LOAD_CASE_LIMITS = {"manager-preview-load": 2, "manager-preview-load-max4": 4}
PHASES = ("address", "account", "password", "pool")
LABEL = "addp.online.sql-pool"
LOCAL_RUN = "ADDP_SQL_POOL_LOCAL_RUN_ID"
LOCAL_LABEL = "com.addp.sql-pool-local"
LOCAL_RUN_PATTERN = r"addp-sql-pool-local-[0-9a-f]{32}"
PROVISIONER_ROLE = "tenant.infrastructure_administrator"
PROFILES = {"postgresql": ("postgres", 5432, "public", "schema"), "mysql": ("mysql", 3306, DATABASE, "database")}
PERMISSIONS = {
    "system.engine_catalog.read", "meta.catalog.read", "manager.data_item.read", "manager.content.read",
    "develop.task.read", "develop.task.execute", "develop.data_read.execute", "system.execution_authorization.create",
}


def require(condition, message):
    if not condition:
        raise SUPPORT.SuiteError(message)


def container(engine):
    local = os.environ.get(LOCAL_RUN)
    if local:
        require(re.fullmatch(LOCAL_RUN_PATTERN, local) and engine == "mysql",
                "local pool fixture requires an owned MySQL run")
        return f"{local}-mysql"
    return "addp-sql-pool-" + engine


def docker(*args, sql=None, check=True):
    result = subprocess.run(("docker", *args), input=sql, text=True, capture_output=True, timeout=240)
    if check and result.returncode:
        # Command output can contain seed SQL, native logs or credentials.
        raise SUPPORT.SuiteError(f"SQL pool fixture docker {args[0]} failed")
    return result


def sql(engine, statement, *, check=True):
    name = container(engine)
    if engine == "postgresql":
        args = ("sh", "-c", 'export PGPASSWORD="$POSTGRES_PASSWORD"; exec psql -XAt -v ON_ERROR_STOP=1 -h 127.0.0.1 -U fixture_admin -d pool_fixture')
    else:
        args = ("sh", "-c", 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql --batch --skip-column-names -h127.0.0.1 -uroot pool_fixture')
    return docker("exec", "-i", name, *args, sql=statement, check=check)


def private_write(path, payload):
    temporary = path.with_suffix(".tmp")
    with os.fdopen(os.open(temporary, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "w") as stream:
        stream.write(payload)
    temporary.replace(path)


def start(private, run_id, *, local=False):
    pins = (ROOT / "scripts/test/docker-compose.spark-federation-t2.yml").read_text()
    for engine in ("mysql",) if local else PROFILES:
        service, port, namespace, _ = PROFILES[engine]
        match = re.search(rf"(?m)^  {service}:\n    image: ([\w:.-]+@sha256:[0-9a-f]{{64}})$", pins)
        require(match, f"fixed {service} fixture image is missing")
        admin, password, next_password, rotated_password, invalidated_password, warm_password = (secrets.token_hex(24) for _ in range(6))
        private_write(private / f"{engine}-credentials.json", json.dumps({
            "initial": password, "account": next_password, "rotated": rotated_password,
            "invalidated": invalidated_password, "warm": warm_password,
        }))
        settings = (
            f"POSTGRES_DB={DATABASE}\nPOSTGRES_USER=fixture_admin\nPOSTGRES_PASSWORD={admin}\n"
            "POSTGRES_INITDB_ARGS=--auth-host=scram-sha-256 --auth-local=trust\n"
            if engine == "postgresql" else f"MYSQL_DATABASE={DATABASE}\nMYSQL_ROOT_PASSWORD={admin}\n"
        )
        directory = "/var/lib/postgresql/data" if engine == "postgresql" else "/var/lib/mysql"
        env_file = private / f"{engine}.env"
        private_write(env_file, settings)
        options = (
            "postgres", "-c", "log_statement=all", "-c", "log_line_prefix=pid=%p user=%u "
        ) if engine == "postgresql" else ()
        network = ("--network", run_id, "--label", f"{LOCAL_LABEL}={run_id}") if local else ("-p", f"127.0.0.1::{port}")
        docker("run", "-d", "--name", container(engine), "--label", f"{LABEL}={run_id}",
               "--env-file", str(env_file), "--tmpfs", directory, *network, match[1], *options)
        deadline = time.monotonic() + 150
        while sql(engine, "SELECT 1;", check=False).returncode != 0:
            require(time.monotonic() < deadline, f"{engine} fixture did not become ready")
            time.sleep(1)
        sample = f"pool-{engine}-sample"
        statement = (
            f"CREATE TABLE {TABLE} (id INT PRIMARY KEY, label VARCHAR(80) NOT NULL);"
            f"INSERT INTO {TABLE} VALUES (7, '{sample}');"
        )
        if engine == "postgresql":
            statement += (
                f"CREATE ROLE {READER} LOGIN PASSWORD '{password}';"
                f"GRANT SELECT ON {namespace}.{TABLE} TO {READER};"
                f"CREATE ROLE {READERS[1]} LOGIN PASSWORD '{next_password}';"
                f"GRANT SELECT ON {namespace}.{TABLE} TO {READERS[1]};"
            )
        else:
            statement += (
                f"CREATE USER '{READER}'@'%' IDENTIFIED BY '{password}';"
                f"GRANT SELECT ON {DATABASE}.{TABLE} TO '{READER}'@'%';"
                f"CREATE USER '{READERS[1]}'@'%' IDENTIFIED BY '{next_password}';"
                f"GRANT SELECT ON {DATABASE}.{TABLE} TO '{READERS[1]}'@'%';"
                "CREATE TABLE node_existing(id INT PRIMARY KEY); INSERT INTO node_existing VALUES (37);"
                f"GRANT SELECT ON {DATABASE}.node_existing TO '{READER}'@'%';"
                "SET GLOBAL log_output='TABLE'; SET GLOBAL general_log=ON;"
            )
        if not local:
            if engine == "postgresql":
                account = PREWARM_READER
                statement += f"CREATE ROLE {account} LOGIN PASSWORD '{warm_password}';"
            else:
                account = f"'{PREWARM_READER}'@'%'"
                statement += f"CREATE USER {account} IDENTIFIED BY '{warm_password}';"
            statement += f"GRANT SELECT ON {namespace}.{TABLE} TO {account};"
        sql(engine, statement)
        if local:
            host, connection_port, reader, secret = container(engine), port, READERS[1], next_password
        else:
            mapping = docker("port", container(engine), f"{port}/tcp").stdout.strip()
            require(re.fullmatch(r"127\.0\.0\.1:[1-9][0-9]{0,4}", mapping), "fixture must expose only its loopback port")
            host, connection_port, reader, secret = "127.0.0.1", int(mapping.split(":")[-1]), READER, password
        connection = {
            "host": host, "port": connection_port, "database": DATABASE,
            "user": reader, "password": secret, "pool_max_open_conns": 1 if local else 2, "pool_max_idle_conns": 1,
        }
        if engine == "postgresql":
            connection["sslmode"] = "disable"
        private_write(private / f"{engine}-engine.json", json.dumps({
            "name": f"{'Local' if local else 'Hosted'} SQL pool {engine}", "engine_type": engine, "engine_origin": "general",
            "description": "Disposable connection pool acceptance", "connection_info": connection,
        }))
        verify_native_passwords(engine, run_id, rotated_password, next_password, "preflight")


def stop(artifacts, run_id):
    for engine in PROFILES:
        name = container(engine)
        owned = docker("ps", "-aq", "--filter", f"label={LABEL}={run_id}", "--filter", f"name=^/{name}$").stdout.strip()
        if owned:
            docker("rm", "-fv", owned)
    remaining = docker("ps", "-aq", "--filter", f"label={LABEL}={run_id}").stdout.strip()
    (artifacts / "sql-pool-fixture-cleanup.json").write_text(json.dumps({
        "run_id": run_id, "remaining_containers": len(remaining.splitlines()),
    }))
    require(not remaining, "owned SQL pool containers remain")


def client(key):
    return SUPPORT.GatewayClient(SUPPORT.required_environment("GATEWAY_URL"), SUPPORT.required_environment(key), 30)


def verify_mysql_database_grant(preparer, consumer, tenant, engine, pending):
    operator, recipient = REGISTRATION.source_grant_participants(preparer, consumer, tenant, scan_preparation=True)
    target = REGISTRATION.ExactRecordGrants.target(engine, DATABASE, "node_existing", "table")
    scope = dict(target, segments=target["segments"][:-1])
    command = str(uuid.uuid4())
    base = f"/api/v1/system/engines/{engine}/access_grants"
    body = dict(request_id=command, catalog_path=scope, node_recursive=False, action="read",
                recipient_type="user", recipient_id=recipient, expiry_mode="until_revoked",
                reason="Disposable MySQL database Grant acceptance")
    pending(engine, command, target)
    receipt = preparer.request("POST", base, (201,), body).payload
    require(all(receipt.get(k) == body[k] for k in
                ("request_id", "catalog_path", "action", "recipient_type", "recipient_id", "expiry_mode"))
            and receipt.get("node_recursive") is False and not receipt.get("item_fingerprint")
            and receipt.get("engine_id") == str(engine) and receipt.get("operator_principal_id") == operator,
            "MySQL database Grant returned a different scope or identity")
    sql("mysql", f"""CREATE DATABASE pool_control;
        CREATE TABLE pool_control.node_future (id INT PRIMARY KEY);
        INSERT INTO pool_control.node_future VALUES (83);
        CREATE TABLE {DATABASE}.node_future (id INT PRIMARY KEY);
        INSERT INTO {DATABASE}.node_future VALUES (41);
        GRANT SELECT ON pool_control.node_future TO '{READER}'@'%';
        GRANT SELECT ON {DATABASE}.node_future TO '{READER}'@'%';""")
    scan = SUPPORT.wait_for_scan(preparer, engine, time.monotonic() + 120, scan_depth="basic",
                                 targets=[f"addp://engine/{engine}/path/{db}/node_future?type=table"
                                          for db in (DATABASE, "pool_control")])
    # Both allowed and denied statements are fully qualified and run as the same source reader.
    runner = import_module("scripts.test.security-mysql-owner-protection-online")
    evidence = {}
    def query(phase, db, table, expected, statement=None):
        # Each window runs exactly one known query under the isolated source account.
        # The fixture's business SQL is distinct from the provider-generated identity probe.
        def count():
            probe = f"SELECT 1 FROM `{db}`.`{table}` LIMIT 0"
            result = sql("mysql", f"""SELECT COUNT(*), COUNT(CASE WHEN BINARY argument=BINARY '{probe}' THEN 1 END)
                FROM mysql.general_log
                WHERE SUBSTRING_INDEX(user_host,'[',1)='{READER}' AND command_type IN ('Query','Execute')
                AND LOWER(CONVERT(argument USING utf8mb4)) REGEXP '^[[:space:]]*(select|with)[[:space:]]'
                AND LOWER(CONVERT(argument USING utf8mb4)) REGEXP '[[:space:]](from|join)[[:space:]]+`?{db}`?[.]`?{table}`?([^a-z_0-9]|$)';""")
            total, probes = map(int, result.stdout.split())
            return total - probes, probes

        before, probes_before = count()
        result = runner.develop_execution(consumer, engine, f"addp://engine/{engine}/path/{db}/{table}?type=table",
                    time.monotonic()+120, statement or f"SELECT id FROM {db}.{table} ORDER BY id", "sql")
        after, probes_after = count()
        delta = after - before
        observation = dict(execution_id=result.get("execution_id"), status=result.get("status"),
                           source_selects=delta, identity_probes=probes_after - probes_before)
        directory = Path(SUPPORT.required_environment("ADDP_ONLINE_ARTIFACT_DIR"))
        (directory / "mysql-node-read-observations.json").write_text(json.dumps({**evidence, phase: observation}))
        if expected is None:
            details = result.get("error_details") or {}
            diagnostic = details.get("diagnostic") or {}
            require(result.get("status") == "failed" and details.get("code") == "develop.query.source_read_denied"
                    and diagnostic.get("stage") == "authorization" and diagnostic.get("reason") == "permission_denied"
                    and not (result.get("metadata") or {}).get("result") and not result.get("rows_affected") and delta == 0,
                    f"MySQL {phase}: expected source authorization denial and zero business SELECTs")
        else:
            rows = (result.get("metadata") or {}).get("result", {}).get("summary", {}).get("preview_rows")
            require(result.get("status") == "success" and rows == [{"id": expected}] and delta > 0,
                    f"MySQL {phase}: missing expected row or native SELECT")
        execution = result.get("execution_id")
        require(execution and all(row["execution_id"] != execution for row in evidence.values()),
                "MySQL database Grant check reused a previous execution")
        evidence[phase] = observation

    query("existing", DATABASE, "node_existing", 37)
    query("future", DATABASE, "node_future", 41)
    query("same_name_outside", "pool_control", "node_future", None)
    query("join_outside", "pool_control", "node_future", None,
          f"SELECT a.id FROM {DATABASE}.node_future a JOIN pool_control.node_future b ON a.id=b.id")
    preparer.request("POST", f"{base}/{command}/revoke", (200,), {"reason":"End disposable MySQL database Grant"})
    query("revoked", DATABASE, "node_future", None)
    report = dict(engine_id=engine, principal_id=recipient, grant=command, scope=scope, scan=scan, checks=evidence)
    (Path(SUPPORT.required_environment("ADDP_ONLINE_ARTIFACT_DIR")) / "mysql-node-read.json").write_text(json.dumps(report))
    return command


def prepare(private, run_id, *, local=False):
    consumer = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    preparer = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    provisioner = client("ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN")
    tenant = SUPPORT.positive_int(SUPPORT.required_environment("ADDP_ONLINE_TEST_TENANT_ID"), "tenant")
    require(tenant > 1, "isolated tenant required")
    context = consumer.request("GET", "/api/v1/system/auth/context", (200,)).payload
    require({p for role in context["authorization"]["role_assignments"] for p in role["permissions"]} == PERMISSIONS,
            "unexpected pool consumer permissions")
    registration_context = provisioner.request("GET", "/api/v1/system/auth/context", (200,)).payload
    principal = registration_context["principal"]
    scope = registration_context["context"]
    operator_id = principal["id"]
    roles = registration_context["authorization"]["role_assignments"]
    require(principal["type"] == "user" and isinstance(operator_id, str)
            and re.fullmatch(r"[1-9][0-9]*", operator_id) and operator_id != context["principal"]["id"]
            and scope["type"] == "tenant" and scope["tenant_id"] == str(tenant),
            "pool configuration requires the separate Tenant registration user")
    require([role["role_key"] for role in roles] == [PROVISIONER_ROLE]
            and {"system.engine.read", "system.engine.update"} <= set(roles[0]["permissions"]),
            "pool registration user requires the published infrastructure role")
    grants = []

    def pending(engine_id, request_id, target):
        grants.append({"engine_id": engine_id, "request_id": request_id, "target": target})
        private_write(private / "pool-grants.json", json.dumps(grants))

    cases = []
    for engine in ("mysql",) if local else PROFILES:
        _, _, namespace, term = PROFILES[engine]
        descriptor = REGISTRATION.load_descriptor(private / f"{engine}-engine.json")
        engine_id = REGISTRATION.register_engine(provisioner.base_url, provisioner.token, descriptor)
        scan_id = SUPPORT.wait_for_scan(preparer, engine_id, time.monotonic() + 120)
        if engine == "mysql" and not local:
            node_grant = verify_mysql_database_grant(preparer, consumer, tenant, engine_id, pending)
            grants[:] = [row for row in grants if row["request_id"] != node_grant]
            private_write(private / "pool-grants.json", json.dumps(grants))
            def on_metadata(rows):
                retained = [row for row in grants if row["engine_id"] != engine_id]
                grants[:] = retained + [{"engine_id": row["engine"], "request_id": row["request_id"], "target": row["target"]} for row in rows]
                private_write(private / "pool-grants.json", json.dumps(grants))
            REGISTRATION.verify_native_preview_metadata_only(preparer, consumer, tenant, engine_id, term, namespace, TABLE, on_change=on_metadata)
        REGISTRATION.initialize_exact_record_read_grants(
            preparer, consumer, tenant, [(engine_id, term, namespace, TABLE)],
            scan_preparation=True, on_pending=pending,
        )
        item = SUPPORT.find_item(consumer, engine_id, f"{namespace}.{TABLE}", "table")
        cases.append({
            "engine_id": engine_id, "engine_type": engine, "name": descriptor["name"], "namespace": namespace,
            "sample": f"pool-{engine}-sample", "table": TABLE, "scan_execution_id": scan_id, "item_id": item["id"],
            "locator": SUPPORT.build_item_locator(engine_id, item),
            "source_identity": fixture_identity(engine, run_id),
            "read_target": next(entry["target"] for entry in grants if entry["engine_id"] == engine_id),
        })
    if not local:
        private_write(private / "pool-processes-before-stop.json", json.dumps(process_identity()))
    private_write(private / "pool-expectations.json", json.dumps({
        "run_id": run_id, "tenant_id": str(tenant), "principal_id": str(context["principal"]["id"]),
        "permissions": sorted(PERMISSIONS), "cases": cases, "operator_principal_id": operator_id,
        "operator_role": PROVISIONER_ROLE, "operator_permissions": sorted(set(roles[0]["permissions"])),
    }))


def configure_cold(private, artifacts, run_id):
    require(not (ROOT / ".dev-pids/manager.pid").exists(), "Manager must be stopped before saving the policy")
    previous = json.loads((private / "pool-processes-before-stop.json").read_text())
    operator = client("ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN")
    expected = json.loads((private / "pool-expectations.json").read_text())
    mode = os.environ.get("ADDP_SQL_POOL_CASE", "lifecycle")
    limit = 2 if mode == "lifecycle" else LOAD_CASE_LIMITS[mode]
    cases = {}
    for sample in expected["cases"]:
        engine = sample["engine_type"]
        path = f"/api/v1/system/engines/{sample['engine_id']}"
        original = operator.request("GET", path, (200,)).payload
        secret = json.loads((private / f"{engine}-credentials.json").read_text())["warm"]
        info = dict(original["connection_info"], user=PREWARM_READER, password=secret,
                    pool_initial_conns=2, pool_max_idle_conns=2, pool_max_open_conns=limit, pool_prewarm_validation="select_1")
        saved = operator.request("PUT", path, (200,), {"version": original["version"], "connection_info": info}).payload
        require(operator.request("POST", path + "/test", (200,)).payload.get("success") is True,
                "cold-start source connection test failed")
        current = operator.request("GET", path, (200,)).payload
        require(current["version"] == saved["version"] > original["version"] and current["connection_status"] == "online"
                and all(current["connection_info"].get(key) == info[key] for key in
                        ("user", "database", "pool_initial_conns", "pool_prewarm_validation", "pool_max_idle_conns", "pool_max_open_conns")),
                "cold-start saved connection policy readback differs")
        stopped = observe(engine, run_id, PREWARM_READER)
        require(stopped["source_identity"] == sample["source_identity"] and not stopped["active_ids"]
                and not stopped["statement_counts"], "cold-start source has existing sessions or content reads")
        cases[engine] = {"engine_id": sample["engine_id"], "version": saved["version"], "stopped": stopped,
                         "pool_max_open": current["connection_info"]["pool_max_open_conns"]}
    (artifacts / "sql-pool-cold-config.json").write_text(json.dumps({
        "run_id": run_id, "before_stop": previous, "cases": cases}))


def cleanup(private, artifacts, run_id):
    preparer = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    consumer = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    journal = json.loads((private / "pool-grants.json").read_text())
    revoked = []
    for entry in journal:
        endpoint = f"/api/v1/system/engines/{entry['engine_id']}/access_grants/{entry['request_id']}/revoke"
        preparer.request("POST", endpoint, (200, 404), {"reason": "Disposable SQL pool acceptance finished"})
        consumer.request("POST", "/api/v1/system/engine-access/read-observations/current-source",
                         (403,), {"targets": [entry["target"]]})
        revoked.append({"engine_id": entry["engine_id"], "request_id": entry["request_id"], "read_denied": True})
    (artifacts / "sql-pool-grant-cleanup.json").write_text(json.dumps({"run_id": run_id, "grants": revoked}))


def pg_statement_counts(log, reader=READER):
    require(reader in (*READERS, PREWARM_READER), "unknown SQL pool fixture reader")
    entries = re.split(r"(?m)(?=^pid=)", log)
    table = r'\bFROM\s+(?:ONLY\s+)?(?:"?public"?\.)?"?pool_source"?(?![a-z_0-9])'
    cursor = r'(?:DECLARE\s+addp_(?:query|transfer)_read_cursor\s+NO\s+SCROLL\s+CURSOR\s+FOR\s+)?'
    header = re.compile(r'^pid=(\d+) user=' + re.escape(reader) + r' LOG:\s+(?:statement:|execute [^:]+:)\s*' + cursor + r'(?:SELECT|WITH)\b', re.I)
    return dict(Counter(
        int(match.group(1)) for entry in entries
        if (match := header.match(entry))
        and re.search(table, entry, re.I)
        and (reader != PREWARM_READER or '"label"' in entry)
    ))


def fixture_identity(engine, run_id):
    info = docker("inspect", "--format", '{{.Id}} {{index .Config.Labels "' + LABEL + '"}}', container(engine)).stdout.split()
    require(len(info) == 2 and info[1] == run_id, "SQL pool operation requires the owned fixture")
    native = sql(engine, f"SELECT oid::text FROM pg_database WHERE datname='{DATABASE}';"
                 if engine == "postgresql" else "SELECT @@server_uuid;").stdout.strip()
    require(bool(native), "native SQL pool source identity missing")
    return {"container_id": info[0], "database": DATABASE, "native_id": native}


def verify_native_passwords(engine, run_id, rejected_password, accepted_password, stage):
    reader = READERS[1]
    if engine == "postgresql":
        command = f'IFS= read -r PGPASSWORD; export PGPASSWORD; exec psql -XAt -v ON_ERROR_STOP=1 -h127.0.0.1 -U {reader} -d {DATABASE} -c "SELECT 1"'
    else:
        command = f'IFS= read -r MYSQL_PWD; export MYSQL_PWD; exec mysql --batch --skip-column-names -h127.0.0.1 -u{reader} {DATABASE} -e "SELECT 1"'
    old = docker("exec", "-i", container(engine), "sh", "-c", command, sql=rejected_password + "\n", check=False)
    new = docker("exec", "-i", container(engine), "sh", "-c", command, sql=accepted_password + "\n", check=False)
    rejected = old.returncode != 0 and ("password authentication failed" in old.stderr if engine == "postgresql"
                                      else "ERROR 1045 (28000)" in old.stderr)
    diagnostic = {"engine": engine, "run_id": run_id, "stage": stage,
                  "rejected_attempt": {"exit_code": old.returncode, "returned_one": old.stdout.strip() == "1", "authentication_denied": rejected},
                  "accepted_attempt": {"exit_code": new.returncode, "returned_one": new.stdout.strip() == "1"}}
    if engine == "postgresql":
        diagnostic["host_authentication_rules"] = json.loads(sql(engine, """SELECT json_agg(json_build_object(
            'type',type,'address',address,'method',auth_method,'error',error) ORDER BY line_number)
            FROM pg_hba_file_rules;""").stdout)
    artifact = Path(SUPPORT.required_environment("ADDP_ONLINE_ARTIFACT_DIR")) / "sql-pool-auth-observations.jsonl"
    with artifact.open("a") as stream:
        stream.write(json.dumps(diagnostic) + "\n")
    require(rejected and new.returncode == 0 and new.stdout.strip() == "1", "native password authentication proof failed")


def rotate_password(engine, private, artifacts, run_id):
    before = fixture_identity(engine, run_id)
    marker = private / f"{engine}-password-rotated"
    require(not marker.exists(), "fixture password rotation cannot be repeated")
    credentials = json.loads((private / f"{engine}-credentials.json").read_text())
    require(all(re.fullmatch(r"[0-9a-f]{48}", value) for value in credentials.values()), "invalid fixture credentials")
    reader = READERS[1]
    password = credentials["rotated"]
    set_reader_password(engine, password)
    marker.write_text("rotated\n")
    verify_native_passwords(engine, run_id, credentials["account"], password, "rotated")
    require(fixture_identity(engine, run_id) == before, "password rotation changed the source")
    proof = {"engine": engine, "run_id": run_id, "reader": reader, "source_identity": before,
             "old_password_rejected": True, "new_password_accepted": True}
    with (artifacts / "sql-pool-password-probes.jsonl").open("a") as stream:
        stream.write(json.dumps(proof) + "\n")
    print(json.dumps(proof))


def set_reader_password(engine, password):
    require(bool(re.fullmatch(r"[0-9a-f]{48}", password)), "invalid fixture password")
    reader = READERS[1]
    statement = (f"SET log_statement='none'; ALTER ROLE {reader} PASSWORD '{password}';"
                 if engine == "postgresql" else f"SET sql_log_off=1; ALTER USER '{reader}'@'%' IDENTIFIED BY '{password}';")
    sql(engine, statement)


def credential_fault(engine, private, artifacts, run_id, restore):
    before = fixture_identity(engine, run_id)
    require((private / f"{engine}-password-rotated").is_file(), "credential fault requires the completed rotation")
    invalidated = private / f"{engine}-password-invalidated"
    restored = private / f"{engine}-password-restored"
    require(invalidated.exists() is restore and not restored.exists(), "invalid credential fault transition")
    credentials = json.loads((private / f"{engine}-credentials.json").read_text())
    require(all(re.fullmatch(r"[0-9a-f]{48}", value) for value in credentials.values()), "invalid fixture credentials")
    accepted = credentials["rotated" if restore else "invalidated"]
    rejected = credentials["invalidated" if restore else "rotated"]
    set_reader_password(engine, accepted)
    (restored if restore else invalidated).write_text("applied\n")
    stage = "restored" if restore else "invalidated"
    verify_native_passwords(engine, run_id, rejected, accepted, stage)
    require(fixture_identity(engine, run_id) == before, "credential fault changed the source")
    proof = {"engine": engine, "run_id": run_id, "stage": stage, "reader": READERS[1], "source_identity": before,
             "configured_password_accepted": restore, "alternative_password_accepted": not restore}
    with (artifacts / "sql-pool-recovery-probes.jsonl").open("a") as stream:
        stream.write(json.dumps(proof) + "\n")
    print(json.dumps(proof))


BARRIER_SUFFIXES = {"concurrency": "", "queue": "_q", "native": "_n", "capacity": "_c", "lifetime-develop": "_ld", "lifetime-manager": "_lm"}


def concurrency_barrier(engine, private, artifacts, run_id, operation, purpose="concurrency"):
    source = fixture_identity(engine, run_id)
    local = re.fullmatch(LOCAL_RUN_PATTERN, run_id)
    require(local or re.fullmatch(r"run-[a-z0-9-]+", run_id), "invalid barrier run identity")
    marker = "addp_pool_" + (run_id[-32:] if local else run_id) + BARRIER_SUFFIXES[purpose]
    journal = private / f"{engine}-{purpose}-barrier.json"
    reader = PREWARM_READER if purpose == "capacity" else READERS[1]
    hold_seconds = 220 if purpose in ("queue", "native") else 90
    if engine == "postgresql":
        # Admission can block while locking the relation, before the user SELECT
        # or its cursor exists. Attribute these waiters by their native PIDs at
        # the separately submitted requests, independently of SQL comments.
        phase = "'reader'"
        predicate = ""
        table_read = f"""EXISTS (SELECT 1 FROM pg_locks l WHERE l.pid=pg_stat_activity.pid
                    AND l.locktype='relation' AND l.relation='public.{TABLE}'::regclass AND NOT l.granted)"""
        holder = f"(SELECT pid FROM pg_stat_activity WHERE application_name='{marker}' AND datname='{DATABASE}' AND wait_event='PgSleep')"
        inspection = f"""SELECT json_build_object('holder_id', {holder}, 'waiters', COALESCE(json_agg(
            json_build_object('id',pid,'phase',{phase})
            ORDER BY pid),'[]'::json)) FROM pg_stat_activity
            WHERE usename='{reader}' AND datname='{DATABASE}' AND state='active' AND wait_event_type='Lock'
              AND {holder}=ANY(pg_blocking_pids(pid)) AND {table_read}
              {predicate};"""
    else:
        holder = f"(SELECT ID FROM information_schema.PROCESSLIST WHERE ID=IS_USED_LOCK('{marker}') AND USER='root' AND DB='{DATABASE}' AND STATE='User sleep')"
        inspection = f"""SELECT JSON_OBJECT('holder_id',{holder},'waiters',COALESCE(JSON_ARRAYAGG(
            JSON_OBJECT('id',ID,'phase','reader')),JSON_ARRAY()))
            FROM information_schema.PROCESSLIST WHERE USER='{reader}' AND DB='{DATABASE}'
              AND STATE='Waiting for table metadata lock' AND INFO REGEXP '[[:space:]]FROM[[:space:]]+(`?{DATABASE}`?[.])?`?{TABLE}`?([^a-z_0-9]|$)';"""

    def snapshot():
        return json.loads(sql(engine, inspection).stdout)

    if operation == "acquire":
        require(not journal.exists(), "concurrency barrier cannot be repeated")
        if engine == "postgresql":
            statement = f"SET application_name='{marker}'; BEGIN; LOCK TABLE public.{TABLE} IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep({hold_seconds}); ROLLBACK;"
            command = 'export PGPASSWORD="$POSTGRES_PASSWORD"; exec psql -XAt -v ON_ERROR_STOP=1 -h127.0.0.1 -U fixture_admin -d pool_fixture -c "$1"'
        else:
            statement = f"SELECT GET_LOCK('{marker}',0); LOCK TABLES {TABLE} WRITE; SELECT SLEEP({hold_seconds}); UNLOCK TABLES; DO RELEASE_LOCK('{marker}');"
            command = 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql --batch -h127.0.0.1 -uroot pool_fixture -e "$1"'
        docker("exec", "-d", container(engine), "sh", "-c", command, "sh", statement)
        deadline = time.monotonic() + 10
        while not (state := snapshot())["holder_id"]:
            require(time.monotonic() < deadline, "native table barrier was not acquired")
            time.sleep(0.1)
        receipt = {"source_identity": source, "holder_id": state["holder_id"]}
        private_write(journal, json.dumps(receipt))
    else:
        receipt = json.loads(journal.read_text())
        require(receipt["source_identity"] == source, "barrier source changed")
        state = snapshot()
        require(state["holder_id"] == receipt["holder_id"], "owned native barrier disappeared")
        if operation == "observe":
            waiters = state["waiters"]
            if purpose in ("native", "capacity", "lifetime-develop", "lifetime-manager"):
                for waiter in waiters:
                    waiter["phase"] = "native"
            else:
                # The UI starts a second request only after capturing the first PID.
                phases = receipt.setdefault("reader_phases", {})
                names = ("old", "new") if purpose == "concurrency" else ("holder", "manager")
                unknown = [w for w in waiters if str(w["id"]) not in phases]
                if len(unknown) == 1 and len(phases) < len(names):
                    phases[str(unknown[0]["id"])] = names[len(phases)]
                    private_write(journal, json.dumps(receipt))
                for waiter in waiters:
                    waiter["phase"] = phases.get(str(waiter["id"]), "unattributed")
        if operation == "release":
            identity = receipt["holder_id"]
            require(type(identity) is int and identity > 0, "invalid owned barrier connection")
            sql(engine, f"SELECT pg_terminate_backend({identity});" if engine == "postgresql" else f"KILL CONNECTION {identity};")
            deadline = time.monotonic() + 10
            while (state := snapshot())["holder_id"] is not None or state["waiters"]:
                require(time.monotonic() < deadline, "owned native barrier was not released")
                time.sleep(0.1)
    proof = {"engine": engine, "run_id": run_id, "source_identity": source, "stage": operation,
             "holder_id": receipt["holder_id"], "held": state["holder_id"] == receipt["holder_id"],
             "waiters": sorted(state["waiters"], key=lambda item: item["id"])}
    with (artifacts / f"sql-pool-{purpose}-barriers.jsonl").open("a") as stream:
        stream.write(json.dumps(proof) + "\n")
    print(json.dumps(proof))


def mysql_log_contract():
    # general_log.argument is a BLOB; LOWER alone preserves its uppercase bytes.
    result = sql("mysql", """SELECT JSON_OBJECT(
        'argument_type', (SELECT DATA_TYPE FROM information_schema.COLUMNS
            WHERE TABLE_SCHEMA='mysql' AND TABLE_NAME='general_log' AND COLUMN_NAME='argument'),
        'binary_lower', HEX(LOWER(_binary 'SELECT')),
        'decoded_lower', HEX(LOWER(CONVERT(_binary 'SELECT' USING utf8mb4))));""")
    facts = json.loads(result.stdout)
    require(facts == {"argument_type": "mediumblob", "binary_lower": "53454C454354",
                      "decoded_lower": "73656C656374"}, "MySQL native log text contract changed")
    return facts


def mysql_content_counts(reader):
    content_only = "AND CONVERT(argument USING utf8mb4) LIKE '%`label`%'" if reader == PREWARM_READER else ""
    logged = sql("mysql", f"""SELECT thread_id, COUNT(*) FROM mysql.general_log
        WHERE SUBSTRING_INDEX(user_host, '[', 1) = '{reader}' AND command_type IN ('Query','Execute')
        AND BINARY argument <> BINARY 'SELECT 1 FROM `{DATABASE}`.`{TABLE}` LIMIT 0'
        AND LOWER(CONVERT(argument USING utf8mb4)) REGEXP '^[[:space:]]*(select|with)[[:space:]]'
        AND LOWER(CONVERT(argument USING utf8mb4)) REGEXP '[[:space:]]from[[:space:]]+(`?{DATABASE}`?[.])?`?{TABLE}`?([^a-z_0-9]|$)'
        {content_only}
        GROUP BY thread_id;""").stdout
    return dict(tuple(map(int, line.split())) for line in logged.splitlines())


def observe(engine, run_id, reader=READER):
    require(reader in (*READERS, PREWARM_READER), "unknown SQL pool fixture reader")
    source = fixture_identity(engine, run_id)
    if engine == "postgresql":
        result = docker("logs", container(engine))
        native_log = result.stdout + "\n" + result.stderr
        counts = pg_statement_counts(native_log, reader)
        reader_ids = sorted({int(match[1]) for match in re.finditer(r"(?m)^pid=(\d+) user=" + re.escape(reader) + r"(?=\s|$)", native_log)})
        if reader == PREWARM_READER:
            validated = {int(pid) for pid in re.findall(
                rf"^pid=(\d+) user={reader} LOG:[ \t]+(?:statement:|execute [^:\n]+:)[ \t]+SELECT 1[ \t]*$",
                native_log, re.MULTILINE)}
            sessions = sql(engine, f"SELECT pid, state FROM pg_stat_activity WHERE usename='{reader}';").stdout
            session_states = dict(line.split("|", 1) for line in sessions.splitlines())
            active = session_states.keys()
            idle_ids = sorted(int(pid) for pid, state in session_states.items() if state == "idle")
        else:
            active = sql(engine, f"SELECT pid FROM pg_stat_activity WHERE usename='{reader}';").stdout.split()
    else:
        log_contract = mysql_log_contract()
        counts = mysql_content_counts(reader)
        if reader == PREWARM_READER:
            validated = set(map(int, sql(engine, f"""SELECT DISTINCT thread_id FROM mysql.general_log
                WHERE SUBSTRING_INDEX(user_host, '[', 1) = '{reader}' AND command_type IN ('Query','Execute')
                AND BINARY argument = BINARY 'SELECT 1';""").stdout.split()))
            sessions = sql(engine, f"SELECT ID, COMMAND FROM information_schema.PROCESSLIST WHERE USER='{reader}';").stdout
            session_states = dict(line.split("\t", 1) for line in sessions.splitlines())
            active = session_states.keys()
            idle_ids = sorted(int(pid) for pid, state in session_states.items() if state == "Sleep")
        else:
            active = sql(engine, f"SELECT ID FROM information_schema.PROCESSLIST WHERE USER='{reader}';").stdout.split()
        reader_log = sql(engine, f"""SELECT JSON_OBJECT('thread_id', thread_id, 'command_type', command_type,
            'reader', SUBSTRING_INDEX(user_host, '[', 1) = '{reader}',
            'select', LOWER(CONVERT(argument USING utf8mb4)) REGEXP '^[[:space:]]*(select|with)[[:space:]]',
            'sample', LOWER(CONVERT(argument USING utf8mb4)) REGEXP '[[:space:]]from[[:space:]]+(`?{DATABASE}`?[.])?`?{TABLE}`?([^a-z_0-9]|$)')
            FROM mysql.general_log WHERE command_type IN ('Query','Execute');""").stdout
        log_entries = [json.loads(line) for line in reader_log.splitlines()]
        reader_ids = sorted({entry["thread_id"] for entry in log_entries if entry["reader"]})
    observation = {"reader": reader, "source_identity": source, "statement_ids": sorted(counts),
                   "statement_counts": counts, "active_ids": sorted(int(value) for value in active),
                   "reader_ids": reader_ids}
    if engine == "mysql":
        observation["native_log_filters"] = log_entries
        observation["native_log_contract"] = log_contract
    if reader == PREWARM_READER:
        observation["idle_ids"] = idle_ids
        observation["validated_idle_ids"] = sorted(validated.intersection(idle_ids))
    artifact = Path(SUPPORT.required_environment("ADDP_ONLINE_ARTIFACT_DIR")) / "sql-pool-observations.jsonl"
    with artifact.open("a") as stream:
        stream.write(json.dumps({"run_id": run_id, "engine": engine, **observation}) + "\n")
    return observation


def validate_recovery(case, run_id, executions):
    proof = case["recovery"]
    require(set(proof) == {"source_identity", "invalidated", "offline", "manager_unavailable", "develop_unavailable",
                           "failed_read_ids", "restored", "online", "restored_read_status", "consumers"},
            "unexpected credential recovery evidence fields")
    source, last = case["source_identity"], case["changes"][-1]
    require(proof["source_identity"] == source, "credential recovery source changed")
    for stage, restored in (("invalidated", False), ("restored", True)):
        require(proof[stage] == {"engine": case["engine_type"], "run_id": run_id, "stage": stage,
                "reader": READERS[1], "source_identity": source, "configured_password_accepted": restored,
                "alternative_password_accepted": not restored}, "missing native credential recovery proof")
    for stage, online in (("offline", False), ("online", True)):
        require(proof[stage] == {"engine_version": last["after_version"],
                "connection_status": "online" if online else "offline", "probe_success": online},
                "credential observation changed configuration or missed availability")
    require(proof["manager_unavailable"] == {"notice_visible": True, "stale_rows_visible": False, "preview_requests": 0},
            "Manager must clear stale rows and suppress unavailable preview")
    require(proof["develop_unavailable"] == {"engine_id": case["engine_id"], "connection_status": "offline",
            "disabled": True, "submitted_executions": 0, "source_read_status": 200},
            "Develop unavailable selection or unchanged authorization unproven")
    require(proof["failed_read_ids"] == [] and proof["restored_read_status"] == 200,
            "credential failure read or unchanged authorization unproven")
    require(set(proof["consumers"]) == {"manager", "develop"}, "missing recovery consumer")
    used = {value for change in case["changes"] for consumer in change["consumers"].values()
            for field in ("old_ids", "new_ids") for value in consumer[field]}
    for consumer, reading in proof["consumers"].items():
        require(set(reading) == {"new_ids", "active_after", "rows"} |
                ({"before_ids"} if consumer == "manager" else {"previous_execution_id", "execution_id"}),
                "unexpected recovery consumer fields")
        require(reading["rows"] == 1 and reading["active_after"] == [], "restored read or idle lifecycle unproven")
        fields = ("before_ids", "new_ids") if consumer == "manager" else ("new_ids",)
        for field in fields:
            values = reading[field]
            require(isinstance(values, list) and bool(values) and all(type(value) is int and value > 0 for value in values)
                    and len(set(values)) == len(values) and not used.intersection(values), "invalid or reused recovery sessions")
            used.update(values)
        if consumer == "develop":
            require(reading["previous_execution_id"] == last["consumers"]["develop"]["execution_ids"][1]
                    and isinstance(reading["execution_id"], str) and bool(reading["execution_id"])
                    and reading["execution_id"] not in executions, "reused or discontinuous recovery execution")
            executions.add(reading["execution_id"])


def validate_concurrency(case, run_id, executions):
    proof = case["concurrency"]
    require(set(proof) == {"acquired", "old_blocked", "both_blocked", "released", "configuration", "source_identity",
            "old_execution_id", "new_execution_id", "old_id", "new_id", "query_active_after", "manager_new_ids",
            "manager_active_after", "rows"}, "unexpected concurrency evidence fields")
    require(proof["source_identity"] == case["source_identity"], "concurrent source changed")
    last = case["changes"][-1]
    require(proof["configuration"] == {"before_version": last["after_version"], "after_version": last["after_version"] + 1,
            "phase": "concurrent", "changed_fields": ["pool_max_idle_conns"], "same_engine_confirmed": False,
            "host": "localhost", "database": DATABASE, "reader": READERS[1], "max_open": 2, "max_idle": 1,
            "connection_online": True}, "concurrent configuration differs from the confirmed change")
    ids = [proof["old_id"], proof["new_id"]]
    require(all(type(value) is int and value > 0 for value in ids) and len(set(ids)) == 2, "invalid concurrent session identities")
    used = {value for change in case["changes"] for consumer in change["consumers"].values()
            for field in ("old_ids", "new_ids") for value in consumer[field]}
    for consumer in case["recovery"]["consumers"].values():
        used.update(consumer["new_ids"])
        used.update(consumer.get("before_ids", []))
    require(not used.intersection(ids), "concurrent query reused a closed connection")
    holder = proof["acquired"]["holder_id"]
    require(type(holder) is int and holder > 0 and holder not in ids, "invalid owned barrier connection")
    old = [{"id": ids[0], "phase": "old"}]
    both = sorted(old + [{"id": ids[1], "phase": "new"}], key=lambda item: item["id"])
    for stage, operation, held, waiters in (("acquired", "acquire", True, []), ("old_blocked", "observe", True, old),
                                           ("both_blocked", "observe", True, both), ("released", "release", False, [])):
        require(proof[stage] == {"engine": case["engine_type"], "run_id": run_id, "source_identity": case["source_identity"],
                "stage": operation, "holder_id": holder, "held": held, "waiters": waiters}, "native query overlap is unproven")
    for field in ("query_active_after", "manager_new_ids", "manager_active_after"):
        values = proof[field]
        require(isinstance(values, list) and len(values) == len(set(values))
                and all(type(value) is int and value > 0 for value in values), "invalid concurrent native session list")
    manager = set(proof["manager_new_ids"])
    require(proof["rows"] == {"old": 1, "new": 1, "manager": 1}, "missing concurrent page result")
    require(proof["old_id"] not in proof["query_active_after"] and proof["new_id"] in proof["query_active_after"],
            "retired connection or new idle lifecycle differs from contract")
    require(manager and not manager.intersection(used | set(ids))
            and manager | {proof["new_id"]} <= set(proof["manager_active_after"])
            and proof["old_id"] not in proof["manager_active_after"], "Manager did not adopt the replacement configuration")
    for field in ("old_execution_id", "new_execution_id"):
        value = proof[field]
        require(isinstance(value, str) and bool(value) and value not in executions, "reused concurrent execution")
        executions.add(value)


def validate_saturation(case, run_id, executions, *, local=False):
    proof = case["saturation"]
    require(set(proof) == {"configuration", "queue", "holders", "queue_terminal", "released", "queued", "manager_native", "manager_queued", "engine_status",
                           "native", "holder_execution_id", "recovered_execution_id", "recovered_manager_rows"},
            "missing pool saturation evidence")
    version = None if local else case["concurrency"]["configuration"]["after_version"]
    configuration = None if local else {
        "before_version": version, "after_version": version + 1, "phase": "saturation",
        "changed_fields": ["pool_max_open_conns"], "same_engine_confirmed": False, "host": "localhost",
        "database": DATABASE, "reader": READERS[1], "max_open": 1, "max_idle": 1, "connection_online": True,
    }
    require(proof["configuration"] == configuration, "unexpected pool saturation configuration evidence")
    anchor = {"engine": case["engine_type"], "run_id": run_id, "source_identity": case["source_identity"]}
    holder = proof["queue"]["holder_id"]
    waiters = proof["holders"]["waiters"]
    ids = [holder, *(item["id"] for item in waiters)]
    require(proof["engine_status"] == "online" and sorted(item["phase"] for item in waiters) == ["holder", "manager"]
            and all(type(id) is int and id > 0 for id in ids)
            and len(set(ids)) == 3, "consumer pool holders were not distinct or engine went offline")
    for key, stage, held, readers in (
        ("queue", "acquire", True, []), ("holders", "observe", True, waiters),
        ("released", "release", False, []),
    ):
        require(proof[key] == {**anchor, "stage": stage, "held": held, "holder_id": holder, "waiters": readers},
                "native queue evidence lost its original holders")
    develop_holder = [item for item in waiters if item["phase"] == "holder"]
    require(proof["queue_terminal"] == {**proof["holders"], "waiters": develop_holder},
            "queue terminal must retain only the original Develop holder; Manager source wait must have ended")
    require(proof["queued"]["during"] == proof["holders"], "queued SQL reached the native table")
    native = proof["native"]["during"]
    require(native == {**anchor, "stage": "observe", "held": True, "holder_id": native["holder_id"],
                       "waiters": native["waiters"]}
            and native["holder_id"] != holder and len(native["waiters"]) == 1
            and native["waiters"][0]["phase"] == "native"
            and native["waiters"][0]["id"] != native["holder_id"], "SQL execution phase is not proven")
    for phase, reason in (("queued", "connection_acquisition_timeout"), ("native", "sql_execution_timeout")):
        outcome = proof[phase]
        require(set(outcome) == {"execution_id", "status", "reason", "elapsed_ms", "during", "heading"}
                and outcome["status"] == "timeout" and outcome["elapsed_ms"] >= 105_000
                and outcome["reason"] == reason and outcome["heading"],
                "missing Develop timeout panel evidence")
    for phase, code in (("manager_native", "preview_sql_execution_timeout"),
                        ("manager_queued", "preview_connection_acquisition_timeout")):
        manager = proof[phase]
        fields = {"http_status", "code", "elapsed_ms", "heading"}
        if phase == "manager_queued":
            fields.add("during")
            require(manager.get("during") == proof["holders"], "Manager acquisition timed out without the original occupied pool")
        require(set(manager) == fields and manager["elapsed_ms"] >= 50_000 and manager["http_status"] == 504
                and manager["code"] == code and manager["heading"], "missing Manager timeout panel evidence")
    require(proof["recovered_manager_rows"] == 1, "missing Manager recovery evidence")
    for execution in (proof["holder_execution_id"], proof["queued"]["execution_id"],
                      proof["native"]["execution_id"], proof["recovered_execution_id"]):
        require(isinstance(execution, str) and execution and execution not in executions,
                "reused saturation execution")
        executions.add(execution)


def validate_pool_snapshot(snapshot):
    require(set(snapshot) == {"active_ids", "counts"}
            and all(type(pid) is int and pid > 0 for pid in snapshot["active_ids"])
            and all(re.fullmatch(r"[1-9][0-9]*", pid) and type(count) is int and count > 0
                    for pid, count in snapshot["counts"].items()), "invalid native pool observation")


def changed_pool_sessions(before, after):
    previous, current = before["counts"], after["counts"]
    require(all(current.get(pid, 0) >= count for pid, count in previous.items()), "native counts went backwards")
    return {int(pid) for pid, count in current.items() if count > previous.get(pid, 0)}


def validate_idle_expiry(case, executions):
    proof = case["idle"]
    before_version = case["saturation"]["configuration"]["after_version"]
    config = proof["configuration"]
    require(set(proof) == {"configuration", "final_version", "consumers"} and config == {
        "before_version": before_version, "after_version": before_version + 1,
        "before_idle_seconds": 0, "idle_seconds": 20, "max_open": 1, "max_idle": 1,
    } and proof["final_version"] == config["after_version"], "idle expiry must keep the saved pool version")
    require(set(proof["consumers"]) == {"manager", "develop"}, "missing idle expiry consumer")
    sessions = set()
    for owner, observed in proof["consumers"].items():
        old, new = observed["old_id"], observed["new_id"]
        require(type(old) is int and type(new) is int and min(old, new) > 0
                and old != new and not ({old, new} & sessions), "invalid or reused idle expiry session")
        sessions.update((old, new))
        require(type(observed["reuse_ms"]) is int and 0 <= observed["reuse_ms"] < 20_000
                and type(observed["expired_ms"]) is int and 15_000 <= observed["expired_ms"] <= 42_000,
                "idle expiry did not follow the configured time window")
        snapshots = [observed[key] for key in ("before", "first", "repeated", "expired", "recovered")]
        for snapshot in snapshots:
            validate_pool_snapshot(snapshot)
        for start, end, read in zip(snapshots[:-1], snapshots[1:], (old, old, None, new), strict=True):
            require(changed_pool_sessions(start, end) == ({read} if read else set()),
                    "native read was missing, reached another session, or occurred during idle")
        _, first, repeated, expired, recovered = snapshots
        require(old in first["active_ids"] and old in repeated["active_ids"]
                and old not in expired["active_ids"] and old not in recovered["active_ids"]
                and new not in expired["active_ids"] and new in recovered["active_ids"], "idle connection was not retired and replaced")
        history = observed["executions"]
        require(len(history) == (3 if owner == "develop" else 0), "missing idle page execution evidence")
        for execution in history:
            require(isinstance(execution, str) and execution and execution not in executions, "reused idle page execution")
            executions.add(execution)


def validate_lifetime_expiry(case, executions):
    proof = case["lifetime"]
    before_version = case["idle"]["final_version"]
    config = proof["configuration"]
    require(set(proof) == {"configuration", "final_version", "consumers"} and config == {
        "before_version": before_version, "after_version": before_version + 1,
        "before_lifetime_seconds": 3600, "lifetime_seconds": 30, "idle_seconds": 20, "max_open": 1, "max_idle": 1,
    } and proof["final_version"] == config["after_version"], "connection lifetime must keep the saved pool version and idle limit")
    require(set(proof["consumers"]) == {"manager", "develop"}, "missing lifetime expiry consumer")
    lifetime_ms = config["lifetime_seconds"] * 1000
    idle_ms = config["idle_seconds"] * 1000
    sessions = set()
    for owner, observed in proof["consumers"].items():
        require(set(observed) == {"before", "reads"}, "unexpected lifetime expiry evidence fields")
        reads = observed["reads"]
        require(len(reads) >= 3, "connection lifetime was not exercised by reuse")
        previous = observed["before"]
        validate_pool_snapshot(previous)
        first, last = reads[0], reads[-1]
        old, new = first["id"], last["id"]
        require(all(type(pid) is int and pid > 0 for pid in (old, new)) and old != new
                and not ({old, new} & sessions) and old not in previous["active_ids"] and str(old) not in previous["counts"],
                "lifetime expiry requires a fresh, independent initial session")
        sessions.update((old, new))
        prior_read = None
        for read in reads:
            require(set(read) == {"id", "start_ms", "observed_ms", "snapshot", "execution"}, "unexpected lifetime read fields")
            start, observed_at, snapshot = read["start_ms"], read["observed_ms"], read["snapshot"]
            require(type(start) is int and type(observed_at) is int and 0 <= start < observed_at,
                    "invalid lifetime read interval")
            if prior_read is not None:
                # Both native reads are inside the recorded browser intervals. The outer gap bounds their idle time.
                require(start >= prior_read["observed_ms"] and observed_at - prior_read["start_ms"] < idle_ms,
                        "lifetime reads were not close enough to rule out idle expiry")
            validate_pool_snapshot(snapshot)
            pid = new if read is last else old
            require(read["id"] == pid and changed_pool_sessions(previous, snapshot) == {pid},
                    "lifetime read did not reach the expected physical session")
            if read is last:
                require(pid not in previous["active_ids"] and str(pid) not in previous["counts"]
                        and pid in snapshot["active_ids"] and old not in snapshot["active_ids"],
                        "expired session is still open or its replacement is not fresh")
            elif old not in snapshot["active_ids"]:
                require(read is reads[-2] and observed_at - first["start_ms"] >= lifetime_ms,
                        "old lifetime session disappeared before expiry")
            execution = read["execution"]
            if owner == "develop":
                require(isinstance(execution, str) and execution and execution not in executions,
                        "missing or reused lifetime page execution")
                executions.add(execution)
            else:
                require(execution is None, "Manager lifetime evidence must come from previews")
            previous, prior_read = snapshot, read
        require(last["observed_ms"] - first["start_ms"] >= lifetime_ms
                and last["observed_ms"] - first["observed_ms"] < lifetime_ms + idle_ms,
                "replacement was observed outside the configured lifetime window")


def validate_in_flight_lifetime(case, run_id, executions, item_id):
    develop = case["in_flight_lifetime"]
    settings = case["lifetime"]
    require(set(develop) == {"final_version", "develop"} and develop["final_version"] == settings["final_version"],
            "in-flight lifetime changed the configured engine version")
    manager = case["manager_in_flight_lifetime"]
    previous = develop["final_version"]
    require(set(manager) == {"configuration", "final_version", "manager"} and manager["configuration"] == {
        "before_version": previous, "after_version": previous + 1, "before_lifetime_seconds": 30,
        "lifetime_seconds": 12, "idle_seconds": 20, "max_open": 1, "max_idle": 1,
    } and manager["final_version"] == previous + 1, "Manager in-flight lifetime settings drifted")
    source = {"engine": case["engine_type"], "run_id": run_id, "source_identity": case["source_identity"]}
    validate_in_flight_read(develop["develop"], source, settings["configuration"]["lifetime_seconds"], executions)
    validate_in_flight_read(manager["manager"], source, manager["configuration"]["lifetime_seconds"], executions,
                            meta_target=f"/api/v1/meta/items/{item_id}/spatial")


def validate_in_flight_read(observed, source, lifetime_seconds, executions, *, meta_target=None):
    minimum_wait_ms = (lifetime_seconds + 1) * 1000
    require(set(observed) == {"acquired", "first_blocked", "still_blocked", "released", "wait_ms",
                              "old_id", "new_id", "before", "completed", "subsequent", "rows"}
            | ({"meta_response"} if meta_target else {"executions"}),
            "unexpected in-flight lifetime evidence fields")
    old, new = observed["old_id"], observed["new_id"]
    holder = observed["acquired"]["holder_id"]
    require(all(type(pid) is int and pid > 0 for pid in (old, new, holder)) and len({old, new, holder}) == 3,
            "invalid in-flight lifetime session")
    for key, stage, held, waiters in (
        ("acquired", "acquire", True, []),
        ("first_blocked", "observe", True, [{"id": old, "phase": "native"}]),
        ("still_blocked", "observe", True, [{"id": old, "phase": "native"}]),
        ("released", "release", False, []),
    ):
        require(observed[key] == {**source, "stage": stage, "holder_id": holder, "held": held, "waiters": waiters},
                "in-flight lineage did not preserve the same waiting session and table lock")
    require(type(observed["wait_ms"]) is int and observed["wait_ms"] >= minimum_wait_ms,
            "source wait did not cross the physical lifetime")
    before, completed, subsequent = (observed[key] for key in ("before", "completed", "subsequent"))
    for snapshot in (before, completed, subsequent):
        validate_pool_snapshot(snapshot)
    require(changed_pool_sessions(before, completed) == {old} and old not in completed["active_ids"],
            "blocked read did not complete on its original session and retire it")
    require(changed_pool_sessions(completed, subsequent) == {new} and new not in completed["active_ids"]
            and str(new) not in completed["counts"] and new in subsequent["active_ids"] and old not in subsequent["active_ids"],
            "subsequent read did not use a fresh session")
    require(observed["rows"] == [1, 1], "missing original and subsequent page rows")
    if meta_target:
        require(observed["meta_response"] == meta_target, "Manager barrier did not forward the exact sample metadata response")
        return
    history = observed["executions"]
    require(len(history) == 2, "missing in-flight lifetime page executions")
    for execution in history:
        require(isinstance(execution, str) and execution and execution not in executions,
                "reused in-flight lifetime execution")
        executions.add(execution)


def validate_prewarm(proof, sample, baseline_version, prior_counts, run_id):
    require(set(proof) == {"disabled", "enabled", "reset", "cold", "before", "after", "reused", "rows",
                           "requests_before", "requests_after", "capacity"}, "unexpected Manager prewarm evidence fields")
    disabled, enabled, reset = (proof[stage] for stage in ("disabled", "enabled", "reset"))
    for config, count, idle, reader in ((disabled, 0, 1, PREWARM_READER), (enabled, 2, 2, PREWARM_READER),
                                        (reset, 0, 1, READER)):
        require(config == {"version": config["version"], "initial": count, "idle": idle, "reader": reader},
                "prewarm configuration differs from the saved source policy")
    require(0 < disabled["version"] < enabled["version"] < reset["version"] == baseline_version,
            "prewarm configuration versions did not advance")
    cold, before, after = (proof[stage] for stage in ("cold", "before", "after"))
    for observation in (cold, before, after):
        require(observation["source_identity"] == sample["source_identity"] and observation["reader"] == PREWARM_READER,
                "prewarm observation used a different native source or account")
    require(cold["active_ids"] == cold["idle_ids"] == [] and cold["statement_counts"] == prior_counts,
            "zero initial connections had a pre-existing source session or read")
    require(proof["requests_before"] == 0 and proof["requests_after"] == proof["rows"] == 1,
            "prewarm evidence did not capture exactly the first Manager preview with a successful row")
    require(len(set(before["idle_ids"])) == 2 and before["active_ids"] == before["idle_ids"] and before["statement_counts"] == prior_counts,
            "two distinct idle source connections were required before any preview or content read")
    require(before["validated_idle_ids"] == before["idle_ids"], "not every prewarmed connection executed SELECT 1")
    reused = {int(session) for session, count in after["statement_counts"].items() if count > prior_counts.get(session, 0)}
    require(reused and reused <= set(before["idle_ids"]) and sorted(reused) == sorted(proof["reused"]),
            "first Manager content read did not reuse pre-established source sessions")

    capacity = proof["capacity"]
    acquired = capacity["acquired"]
    anchors = {"engine": sample["engine_type"], "run_id": run_id, "source_identity": sample["source_identity"],
               "holder_id": acquired["holder_id"]}
    require(type(anchors["holder_id"]) is int and anchors["holder_id"] > 0
            and acquired == {**anchors, "stage": "acquire", "held": True, "waiters": []},
            "capacity lock did not belong to the isolated source")
    ids = before["idle_ids"]
    snapshots = capacity["snapshots"]
    require(len(snapshots) == 4, "missing capacity observation windows")
    for index, point in enumerate(snapshots):
        require(point["active_ids"] == ids and point["sent"] == [1] * 4 and point["rows"] == [0] * 4
                and point["lock"] == {**anchors, "stage": "observe", "held": True,
                                      "waiters": [{"phase": "native", "id": pid} for pid in ids]},
                "four pending page previews must share two live native waiters")
        require(index == 0 or point["elapsed_ms"] - snapshots[index-1]["elapsed_ms"] >= 1000,
                "capacity observations do not cover distinct intervals")
    require(capacity["released"] == {**anchors, "stage": "release", "held": False, "waiters": []}
            and capacity["sent"] == capacity["rows"] == [4] * 4 and capacity["recovery_rows"] == 1,
            "pending previews or the final recovery page did not return the fixture row")
    final = capacity["final"]
    counts = final["statement_counts"]
    original = after["statement_counts"]
    require(final["reader"] == PREWARM_READER and final["source_identity"] == sample["source_identity"]
            and final["active_ids"] == final["idle_ids"] == ids and original.keys() <= counts.keys(),
            "capacity recovery used a different source or pool")
    delta = {int(pid): count - original.get(pid, 0) for pid, count in counts.items() if count != original.get(pid, 0)}
    require(delta and set(delta) <= set(ids) and min(delta.values()) > 0 and sum(delta.values()) == 17,
            "native content reads must account for all 17 previews on the two warmed connections")


def validate_cold(proof, sample):
    before, after = proof["before"], proof["after"]
    require(proof["version"] > 0 and proof["requests_before"] == 0 and proof["requests_after"] == proof["rows"] == 1,
            "cold start requires one successful preview after the source measurement")
    require(all(obs["source_identity"] == sample["source_identity"] and obs["reader"] == PREWARM_READER
                for obs in (before, after)), "cold-start source identity changed")
    require(len(set(before["idle_ids"])) == 2 and before["idle_ids"] == before["active_ids"]
            and not before["statement_counts"], "cold start did not establish two idle sessions before the first read")
    require(before["validated_idle_ids"] == before["idle_ids"], "not every cold-start connection executed SELECT 1")
    counts = after["statement_counts"]
    require(counts and all(int(k) in before["idle_ids"] and v > 0 for k, v in counts.items()),
            "cold-start content read used a different session")
    return counts


def validate_browser(evidence, expected):
    require(set(evidence) == {"schema_version", "run_id", "consumer_principal_id", "operator_principal_id", "cases"},
            "unexpected Console report fields")
    require(evidence.get("schema_version") == "addp.sql-pool-console/v16"
            and evidence.get("run_id") == expected["run_id"], "wrong Console evidence identity")
    require(evidence.get("consumer_principal_id") == expected["principal_id"], "wrong Console consumer")
    require(evidence.get("operator_principal_id") == expected["operator_principal_id"]
            and expected["operator_principal_id"] != expected["principal_id"],
            "configuration operator must be the registration user")
    cases = evidence.get("cases", [])
    require([case["engine_id"] for case in cases] == [case["engine_id"] for case in expected["cases"]], "missing or reordered Console cases")
    executions = set()
    for case, sample in zip(cases, expected["cases"], strict=True):
        require(set(case) == {"engine_id", "engine_type", "source_identity", "changes", "recovery", "concurrency",
                              "saturation", "idle", "lifetime", "in_flight_lifetime", "manager_in_flight_lifetime", "prewarm", "cold_start"},
                "unexpected Console case fields")
        require(case["engine_type"] == sample["engine_type"] and case["source_identity"] == sample["source_identity"],
                "Console source identity changed")
        require(set(case["source_identity"]) == {"container_id", "database", "native_id"}, "unexpected source identity fields")
        changes = case["changes"]
        require([change["phase"] for change in changes] == list(PHASES), "missing or reordered configuration phases")
        prior_counts = validate_cold(case["cold_start"], sample)
        validate_prewarm(case["prewarm"], sample, changes[0]["before_version"], prior_counts, expected["run_id"])
        version, previous, previous_execution = None, None, None
        for change in changes:
            phase = change["phase"]
            fields = {"address": ["host"], "account": ["password", "user"], "password": ["password"], "pool": ["pool_max_idle_conns"]}[phase]
            allowed = {"before_version", "after_version", "phase", "changed_fields", "same_engine_confirmed",
                       "host", "database", "reader", "max_open", "max_idle", "connection_online", "consumers"}
            require(set(change) == allowed | ({"password_proof"} if phase == "password" else set()), "unexpected configuration evidence fields")
            require(change["changed_fields"] == fields and change["same_engine_confirmed"] is (phase == "address"),
                    "configuration change differs from its phase")
            require(change["after_version"] > change["before_version"]
                    and (version is None or change["before_version"] == version), "configuration version did not advance continuously")
            version = change["after_version"]
            reader = READERS[0] if phase == "address" else READERS[1]
            old_reader = READERS[0] if phase in ("address", "account") else READERS[1]
            idle = 0 if phase == "pool" else 1
            require(change["host"] == "localhost" and change["database"] == DATABASE and change["reader"] == reader
                    and change["max_open"] == 2 and change["max_idle"] == idle and change["connection_online"] is True,
                    "source or pool settings differ from the confirmed contract")
            if phase == "password":
                require(change["password_proof"] == {
                    "engine": case["engine_type"], "run_id": expected["run_id"], "reader": READERS[1],
                    "source_identity": sample["source_identity"], "old_password_rejected": True, "new_password_accepted": True,
                }, "missing native password rotation proof")
            require(set(change["consumers"]) == {"manager", "develop"}, "missing one of the two consumers")
            old_ids, new_ids = set(), set()
            for consumer, proof in change["consumers"].items():
                require(set(proof) == {"old_ids", "new_ids", "old_active_after", "active_after", "old_reader", "reader",
                                       "before_rows", "after_rows"} | ({"execution_ids"} if consumer == "develop" else set()),
                        "unexpected physical session evidence fields")
                require(proof["before_rows"] == proof["after_rows"] == 1, "expected one row before and after the change")
                require(proof["old_reader"] == old_reader and proof["reader"] == reader, "physical connection belongs to wrong reader")
                for field in ("old_ids", "new_ids", "old_active_after", "active_after"):
                    values = proof[field]
                    require(isinstance(values, list) and all(type(value) is int and value > 0 for value in values)
                            and len(set(values)) == len(values), "invalid native session IDs")
                old, fresh = set(proof["old_ids"]), set(proof["new_ids"])
                require(old and fresh and not (old & fresh), "missing physical pool change")
                require(not (old & set(proof["old_active_after"])), "old physical connection remains open")
                require(old_reader != reader or proof["old_active_after"] == proof["active_after"],
                        "same reader has inconsistent active-session evidence")
                require(not (fresh & set(proof["active_after"])) if idle == 0 else fresh <= set(proof["active_after"]),
                        "new physical connection has wrong idle lifecycle")
                require(not (old_ids & old or new_ids & fresh), "one physical connection was attributed to both consumers")
                if previous is not None:
                    require(old == set(previous["consumers"][consumer]["new_ids"]), "physical session chain is discontinuous")
                old_ids.update(old)
                new_ids.update(fresh)
                if consumer == "develop":
                    pair = proof["execution_ids"]
                    require(len(pair) == 2 and pair[0] != pair[1] and pair[1] not in executions,
                            "Develop execution IDs must be distinct")
                    if previous_execution is None:
                        require(pair[0] not in executions, "Develop initial execution was reused")
                        executions.add(pair[0])
                    else:
                        require(pair[0] == previous_execution, "Develop execution chain is discontinuous")
                    executions.add(pair[1])
                    previous_execution = pair[1]
            require(not (old_ids & new_ids), "one consumer reused the other's old pool")
            previous = change
        validate_recovery(case, expected["run_id"], executions)
        validate_concurrency(case, expected["run_id"], executions)
        validate_saturation(case, expected["run_id"], executions)
        validate_idle_expiry(case, executions)
        validate_lifetime_expiry(case, executions)
        validate_in_flight_lifetime(case, expected["run_id"], executions, sample["item_id"])


def process_identity():
    # PID plus Linux process start time prevents accepting a restarted process.
    identity = {}
    for name in ("system", "manager", "develop"):
        pid = int((ROOT / f".dev-pids/{name}.pid").read_text())
        fields = Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()
        identity[name] = [pid, fields[19]]
    return identity


def preview_load_metrics(workers):
    requests = [record for worker in workers for record in worker]
    elapsed = max(end for _, end, _ in requests)
    latencies = sorted(end - start for start, end, _ in requests)
    outcomes = Counter(result for _, _, result in requests)
    peak = active = 0
    for _, change in sorted((instant, change) for start, end, _ in requests
                            for instant, change in ((start, 1), (end, -1))):
        active += change
        peak = max(peak, active)
    successes = outcomes.pop("ok", 0)
    timeouts = {key: outcomes.pop(key) for key in list(outcomes) if key.endswith("_timeout")}
    return {"peak_in_flight": peak, "attempts": len(requests), "success": successes, "elapsed_ms": elapsed / 1000,
            "success_per_minute": round(successes * 60_000_000 / elapsed, 2),
            "p95_ms": latencies[(95 * len(requests) + 99) // 100 - 1] / 1000,
            "timeouts": sum(timeouts.values()), "timeout_reasons": timeouts, "other_errors": dict(outcomes)}


def preview_load_stage(concurrency, preview, seconds=60):
    # Start all closed-loop workers together. Include outstanding requests in
    # the duration and latency distribution when the submission window ends.
    origin = 0
    def start_clock():
        nonlocal origin
        origin = time.monotonic_ns()
    ready = Barrier(concurrency, action=start_clock)
    stopped = Event()

    def worker():
        records = []
        ready.wait()
        while not stopped.is_set():
            start = (time.monotonic_ns() - origin) // 1000
            if start >= seconds * 1_000_000:
                break
            outcome = preview()
            end = (time.monotonic_ns() - origin) // 1000
            records.append([start, end, outcome])
            if outcome != "ok" and not outcome.endswith("_timeout"):
                stopped.set()
        return records

    with ThreadPoolExecutor(max_workers=concurrency) as executor:
        jobs = [executor.submit(worker) for _ in range(concurrency)]
        return [job.result() for job in jobs]


def benchmark_preview(consumer, path, expected_rows):
    try:
        response = consumer.request("GET", path, range(200, 600))
    except SUPPORT.SuiteError as exc:
        cause = exc.__cause__
        if isinstance(cause, TimeoutError) or isinstance(getattr(cause, "reason", None), TimeoutError):
            return "client_timeout"
        return "transport_or_response_error"
    if response.status in (408, 504):
        return f"http_{response.status}_timeout"
    if response.status != 200:
        return f"http_{response.status}"
    body = response.payload
    if (isinstance(body, dict) and body.get("preview_type") == "table"
            and isinstance(body.get("data"), dict) and body["data"].get("rows") == expected_rows):
        return "ok"
    return "wrong_sample"


def run_preview_load(expected, startup, artifacts, limit):
    consumer = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    consumer.timeout = 70  # Allow the native 55-second budget to report HTTP 504 first.
    context = consumer.request("GET", "/api/v1/system/auth/context", (200,)).payload
    require(context["principal"]["id"] == expected["principal_id"] and
            context["context"]["tenant_id"] == expected["tenant_id"], "wrong load-test identity")
    summary = {"run_id": expected["run_id"], "schema_version": "addp.manager-preview-load/v1", "cases": []}
    for sample in expected["cases"]:
        engine = sample["engine_type"]
        saved = startup["cases"][engine]
        require(saved["engine_id"] == sample["engine_id"] and saved["stopped"]["source_identity"] == sample["source_identity"],
                "load benchmark source differs from the configured cold-start engine")
        require(saved["pool_max_open"] == limit, "saved pool limit differs from the requested benchmark")
        path = "/api/v1/manager/preview?" + urlencode({"locator": sample["locator"], "page": 1, "page_size": 20})
        def preview():
            return benchmark_preview(consumer, path, [{"id": 7, "label": sample["sample"]}])
        deadline = time.monotonic() + 45
        while True:
            state = observe(engine, expected["run_id"], PREWARM_READER)
            ids = state["idle_ids"]
            if len(ids) == 2 and ids == state["active_ids"] == state["validated_idle_ids"]:
                break
            require(time.monotonic() < deadline, f"{engine} did not prewarm both native connections")
            time.sleep(1)
        require(preview() == "ok", f"{engine} warm-up preview failed")
        previous = mysql_content_counts(PREWARM_READER) if engine == "mysql" else {}
        for concurrency in (1, 2, 4, 8):
            since = time.time_ns()
            workers = preview_load_stage(concurrency, preview)
            metrics = preview_load_metrics(workers)
            if engine == "postgresql":
                since_arg = f"{since // 10**9}.{since % 10**9:09d}"
                result = docker("logs", "--since", since_arg, container(engine))
                reads = pg_statement_counts(result.stdout + "\n" + result.stderr, PREWARM_READER)
            else:
                counts = mysql_content_counts(PREWARM_READER)
                reads = {key: value - previous.get(key, 0) for key, value in counts.items() if value != previous.get(key, 0)}
                previous = counts
            report = {"engine": engine, "engine_id": sample["engine_id"], "version": saved["version"],
                      "source_identity": sample["source_identity"], "pool_max_open": limit, "warm_ids": ids,
                      "window_seconds": 60, "concurrency": concurrency, "content_reads": reads, **metrics}
            (artifacts / f"manager-preview-load-{engine}-{concurrency}.json").write_text(json.dumps(
                {"run_id": expected["run_id"], **report, "workers_us": workers}, separators=(",", ":")))
            print(json.dumps(report), flush=True)
            require(metrics["peak_in_flight"] == concurrency and metrics["elapsed_ms"] >= 59_999
                    and metrics["success"] and not metrics["other_errors"],
                    f"{engine} load at {concurrency} had a non-timeout failure or no successful preview")
            # With spare open capacity and only two idle slots, later requests can
            # legitimately use newly created sessions of the dedicated reader.
            if limit == len(ids) or concurrency == 1:
                require(set(reads) <= set(ids), f"{engine} load at {concurrency} lost its warmed sessions")
            require(metrics["success"] <= sum(reads.values()) <= metrics["attempts"],
                    f"{engine} load at {concurrency} did not match the fixture reader's content reads")
            summary["cases"].append(report)
        require(preview() == "ok", f"{engine} post-load recovery preview failed")
    (artifacts / "manager-preview-load.json").write_text(json.dumps(summary))
    print(json.dumps(summary))


def meta_control(gate, sample, operation):
    if operation in ("queue", "spatial"):
        target = (f"{sample['engine_id']}\n{sample['namespace']}.{sample['table']}" if operation == "queue"
                  else f"/api/v1/meta/items/{sample['item_id']}/spatial")
        for name in ("forwarded", "released"):
            (gate / name).unlink(missing_ok=True)
        private_write(gate / "armed", target)
    elif operation == "release":
        (gate / "released").touch()
    elif operation in ("held", "forwarded"):
        try:
            return {"target": (gate / operation).read_text()}
        except FileNotFoundError:
            return {"target": None}
    else:
        return False
    return {"ok": True}


def browser_fixture(action, environment, repository, samples):
    # Only the runner can supply the work directory, run identity and database profile.
    parts = action.split()
    if len(parts) < 2 or parts[1] not in PROFILES or parts[1] not in samples:
        return False
    command, engine, *args = parts
    local = environment.get(LOCAL_RUN)
    if local and engine != "mysql":
        return False
    if command == "meta" and len(args) == 1:
        if local and args[0] == "spatial":
            return False
        return meta_control(Path(environment["ADDP_POOL_META_GATE"]), samples[engine], args[0])
    if local and command != "barrier":
        return False
    flags = ["--engine", engine]
    if command == "barrier" and len(args) == 2:
        operation, purpose = args
        if operation not in ("acquire", "observe", "release") or purpose not in BARRIER_SUFFIXES:
            return False
        if local and purpose not in ("queue", "native"):
            return False
        flags.extend(["--barrier-operation", operation, "--barrier-purpose", purpose])
    elif command == "observe" and len(args) == 1 and args[0] in (*READERS, PREWARM_READER):
        flags.extend(["--reader", args[0]])
    elif args or command not in ("rotate-password", "invalidate-password", "restore-password"):
        return False
    return online_browser.fixture_result(["-m", "scripts.test.sql-pool-consumer-flow-online", command, *flags],
                                         environment, 30, cwd=repository)


@contextmanager
def browser_environment(environment, private, report, repository):
    env = online_browser.browser_env(environment, *online_browser.USER_API, LOCAL_RUN,
                                     "ADDP_ONLINE_POOL_OPERATOR_USERNAME", "ADDP_ONLINE_POOL_OPERATOR_PASSWORD")
    with tempfile.TemporaryDirectory(prefix="addp-pool-page-") as directory:
        inputs = Path(directory) / "inputs.json"
        expected = json.loads((private / "pool-expectations.json").read_text())
        samples = {sample["engine_type"]: sample for sample in expected["cases"]}
        require(set(samples) == ({"mysql"} if environment.get(LOCAL_RUN) else set(PROFILES)),
                "unexpected pool browser engines")
        forms, fingerprints = {}, {}
        for engine in samples:
            credentials = json.loads((private / f"{engine}-credentials.json").read_text())
            require(all(re.fullmatch(r"[0-9a-f]{48}", value) for value in credentials.values()),
                    "invalid fixture credentials")
            # Keep leak checks for fault passwords and local runs without giving them to the page.
            fingerprints[engine] = [hashlib.sha256(value.encode()).hexdigest() for value in credentials.values()]
            if not environment.get(LOCAL_RUN):
                forms[engine] = {key: credentials[key] for key in ("initial", "account", "rotated", "warm")}
        private_write(inputs, json.dumps(dict(expected=expected, forms=forms, fingerprints=fingerprints)))
        with online_browser.action_channel(lambda action: browser_fixture(action, environment, repository, samples)) as control:
            yield dict(env, ADDP_ONLINE_FIXTURE_CONTROL=control, ADDP_ONLINE_POOL_INPUTS=str(inputs),
                       ADDP_ONLINE_POOL_REPORT=str(report))


def run(private, artifacts):
    require(not any(os.environ.get(key) for key in ("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN",
                                                    "ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN")),
            "preparation credentials must not reach the browser")
    report = artifacts / "sql-pool-console.json"
    report.unlink(missing_ok=True)
    source = private / "pool-expectations.json"
    before = process_identity()
    startup = json.loads((artifacts / "sql-pool-cold-config.json").read_text())
    previous = startup["before_stop"]
    require(startup["run_id"] == os.environ["ADDP_ONLINE_TEST_RUN_ID"] and before["manager"] != previous["manager"]
            and all(previous[m] == before[m] for m in ("system", "develop")), "unexpected cold-start process identities")
    mode = os.environ.get("ADDP_SQL_POOL_CASE", "lifecycle")
    require(mode == "lifecycle" or mode in LOAD_CASE_LIMITS, "unknown SQL pool case")
    if mode in LOAD_CASE_LIMITS:
        run_preview_load(json.loads(source.read_text()), startup, artifacts, LOAD_CASE_LIMITS[mode])
        require(process_identity() == before, "service restarted during the load benchmark")
        return
    with browser_environment(os.environ, private, report, ROOT) as env:
        result = subprocess.run(
            ["npm", "exec", "--", "playwright", "test", "e2e/online/sql-pool-consumer-flow.spec.js",
             "--config=playwright.online.config.js"], cwd=ROOT / "console/frontend", env=env,
        )
    require(result.returncode == 0 and report.is_file(), "SQL pool Console flow failed or omitted evidence")
    evidence = json.loads(report.read_text())
    validate_browser(evidence, json.loads(source.read_text()))
    for case in evidence["cases"]:
        config = startup["cases"][case["engine_type"]]
        require(config["engine_id"] == case["engine_id"] and config["version"] == case["cold_start"]["version"],
                "first preview used a different configuration than the one saved before startup")
    require(process_identity() == before, "System, Manager or Develop restarted during the flow")
    (artifacts / "sql-pool-processes.json").write_text(json.dumps({"unchanged": True, "processes": before}))
    print(json.dumps(evidence, sort_keys=True))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("action", nargs="?", default="run", choices=("start", "stop", "prepare", "configure-cold", "cleanup", "observe", "rotate-password", "invalidate-password", "restore-password", "barrier", "run"))
    parser.add_argument("--engine", choices=PROFILES)
    parser.add_argument("--reader", choices=(*READERS, PREWARM_READER), default=READER)
    parser.add_argument("--barrier-operation", choices=("acquire", "observe", "release"))
    parser.add_argument("--barrier-purpose", choices=BARRIER_SUFFIXES, default="concurrency")
    args = parser.parse_args()
    private = Path(SUPPORT.required_environment("ADDP_ONLINE_SECRET_DIR"))
    artifacts = Path(SUPPORT.required_environment("ADDP_ONLINE_ARTIFACT_DIR"))
    run_id = SUPPORT.required_environment("ADDP_ONLINE_TEST_RUN_ID")
    local = os.environ.get(LOCAL_RUN)
    if local:
        require(local == run_id and re.fullmatch(LOCAL_RUN_PATTERN, local)
                and not any(os.environ.get(key) for key in ("GITHUB_ACTIONS", "ADDP_ONLINE_HOSTED", "ADDP_ONLINE_OWNER_MANAGED"))
                and args.action in {"start", "prepare", "cleanup", "barrier"}
                and (args.action != "barrier" or args.engine == "mysql"),
                "requires the isolated local SQL pool lifecycle")
        owned = docker("network", "inspect", "--format", '{{index .Labels "' + LOCAL_LABEL + '"}}', run_id).stdout.strip()
        require(owned == run_id, "local SQL pool network is not owned by this run")
    else:
        require(os.environ.get("GITHUB_ACTIONS") == "true" and os.environ.get("ADDP_ONLINE_HOSTED") == "1"
                and os.environ.get("ADDP_ONLINE_TEST") == "1" and os.environ.get("ONLINE_SUITE") == NAME,
                "requires the isolated SQL pool Hosted lifecycle")
    if args.action == "start":
        start(private, run_id, local=bool(local))
    elif args.action == "stop":
        stop(artifacts, run_id)
    elif args.action == "prepare":
        prepare(private, run_id, local=bool(local))
    elif args.action == "configure-cold":
        configure_cold(private, artifacts, run_id)
    elif args.action == "cleanup":
        cleanup(private, artifacts, run_id)
    elif args.action == "observe":
        require(args.engine is not None, "observer engine is required")
        print(json.dumps(observe(args.engine, run_id, args.reader)))
    elif args.action == "rotate-password":
        require(args.engine is not None, "password rotation engine is required")
        rotate_password(args.engine, private, artifacts, run_id)
    elif args.action in ("invalidate-password", "restore-password"):
        require(args.engine is not None, "credential fault engine is required")
        credential_fault(args.engine, private, artifacts, run_id, args.action == "restore-password")
    elif args.action == "barrier":
        require(args.engine is not None and args.barrier_operation is not None, "barrier engine and operation are required")
        concurrency_barrier(args.engine, private, artifacts, run_id, args.barrier_operation, args.barrier_purpose)
    else:
        run(private, artifacts)


if __name__ == "__main__":
    try:
        main()
    except (SUPPORT.SuiteError, REGISTRATION.RegistrationError) as error:
        raise SystemExit(str(error)) from None
