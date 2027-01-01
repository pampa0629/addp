"""Verify one Gateway scan against the isolated OceanBase deployment."""
from collections import namedtuple
import hashlib
from importlib import import_module
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
from uuid import UUID


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
claim = import_module("scripts.test.meta-scan-claim-online")
iam = import_module("scripts.test.platform-oceanbase-system-http")
preflight = import_module("scripts.test.online-preflight")


def inventory_hosts(work, layout):
    tables = {"meta_item", "authorization_basis_revisions", "data_item_changes", "catalog_feed_position"}
    indexes = {"uq_meta_item_fingerprint", "idx_meta_item_node", "idx_meta_item_engine_tenant",
               "idx_data_item_changes_source", "uq_catalog_feed_seq"}
    if layout == "grouped":
        members = (work / "meta-group.tsv").read_text().splitlines()
        claim.require(sorted(members) == sorted(f"{t}\tNONE" for t in tables), "unexpected Meta tablegroup")
    servers = {}
    for line in (work / "servers.tsv").read_text().splitlines():
        ip, zone, status = line.split("\t")
        claim.require(status == "ACTIVE", "inactive inventory server")
        servers[zone] = ip
    claim.require(len(servers) == len(set(servers.values())) == 3, "expected three inventory servers")
    replicas = {name: [] for name in tables | indexes}
    for line in (work / "meta-layout-before.tsv").read_text().splitlines():
        name, tablet, ls, zone, ip, role, kind = line.split("\t")
        claim.require(servers.get(zone) == ip and kind == "FULL" and role in ("LEADER", "FOLLOWER"),
                      f"unexpected replica for {name}")
        replicas[name].append((int(tablet), int(ls), ip, role))
    leaders = {}
    for name, rows in replicas.items():
        primary = [ip for _, _, ip, role in rows if role == "LEADER"]
        claim.require(len(rows) == 3 and {ip for _, _, ip, _ in rows} == set(servers.values())
                      and len({(tablet, ls) for tablet, ls, _, _ in rows}) == len(primary) == 1,
                      f"incomplete inventory tablet: {name}")
        leaders[name] = primary[0]
    if layout == "grouped" and len(set(leaders.values())) != 1:
        print("Meta tablegroup leaders have not converged", file=sys.stderr)
        sys.exit(3)
    claim.require(layout == "grouped" or len({leaders[t] for t in tables}) > 1,
                  "baseline already has one Meta leader")
    # Compare one local and one remote writer in both trials, regardless of primary zone.
    local = leaders["meta_item"]
    return [local] + [ip for ip in servers.values() if ip != local]


def inventory_metrics(work, layout, hosts):
    # The last reseed (100 rows per full INSERT) separates the disjoint phase
    # from the intentional deadlock and same-directory recovery.
    Audit = namedtuple("Audit", "start host trace sql tx elapsed rpc retries code affected kind")
    audit = [Audit(*line.split("\t")) for line in (work / "meta-inventory-audit.tsv").read_text().splitlines()]
    seed = max((int(r.start) for r in audit if r.kind == "INSERT" and r.affected == "100"
                and r.code == "0" and r.host == hosts[0]), default=0)
    updates = [r for r in audit if int(r.start) > seed and r.kind == "UPDATE"]
    try:
        size = int(os.environ.get("ADDP_TEST_CATALOG_FEED_SIZE", "1601"))
    except ValueError as exc:
        raise AssertionError("invalid ADDP_TEST_CATALOG_FEED_SIZE") from exc
    if size not in (401, 1601, 3201):
        raise AssertionError(f"unsupported ADDP_TEST_CATALOG_FEED_SIZE: {size}")
    expected_affected = sorted(min(800, size - offset) for offset in range(0, size, 800))
    expected_batches = len(expected_affected)
    claim.require(seed and len(updates) == len({r.trace for r in updates}) == expected_batches * 2
                  and len({r.sql for r in updates}) == 1 and len({r.tx for r in updates}) == 2
                  and all(r.code == "0" and int(r.tx) > 0
                          and r.rpc.isdecimal() and r.retries.isdecimal() and int(r.elapsed) > 0 for r in updates),
                  "missing or ambiguous disjoint inventory audit")
    log = (work / "meta-inventory-locks.log").read_text()
    scan = json.loads((work / "meta-scan.json").read_text())
    report = dict(sha=scan["sha"], layout=layout, reader=hosts[2], update_sql_id=updates[0].sql, writers=[])
    for side, ip in enumerate(hosts[:2]):
        batches = [r for r in updates if r.host == ip]
        claim.require(len(batches) == expected_batches and len({r.tx for r in batches}) == 1,
                      f"unexpected writer transaction: {ip}")
        claim.require(sorted(int(r.affected) for r in batches) == expected_affected,
                      f"unexpected writer batches: {ip}")
        full_batches = [r for r in batches if int(r.affected) == 800]
        samples = re.findall(rf"scope={side} rows={size} batches={expected_batches} .*?tenant_wait=(\S+) first_update=(\S+) "
                             r"first_return_to_commit_response=(\S+) total=(\S+)", log)
        claim.require(len(samples) == 1, f"missing or duplicate inventory timings: {ip}")
        wait, first, remaining, total = samples[0]
        report["writers"].append(dict(host=ip, item_leader=side == 0, tx_id=batches[0].tx,
                                      rpc_per_full_batch=[int(r.rpc) for r in full_batches],
                                      full_batch_elapsed_us=[int(r.elapsed) for r in full_batches],
                                      full_batch_retries=[int(r.retries) for r in full_batches],
                                      tenant_wait=wait, first_update=first,
                                      first_return_to_commit_response=remaining, total=total))
    return report


def source_count(source, *, waiting=False):
    if waiting:
        sql = """SELECT count(*) FROM pg_stat_activity
          WHERE usename='meta_scan_reader' AND wait_event_type='Lock'
            AND query ILIKE '%pg_total_relation_size%' AND cardinality(pg_blocking_pids(pid))>0"""
    else:
        sql = """SELECT COALESCE(sum(calls),0) FROM observation.pg_stat_statements
          WHERE userid='meta_scan_reader'::regrole AND query ILIKE '%pg_total_relation_size%'"""
    return int(subprocess.check_output(["docker", "exec", source, "psql", "-XqAt", "-v", "ON_ERROR_STOP=1",
                                        "-U", "postgres", "-d", "metric_fixture", "-c", sql], timeout=6))


def verify_lease(sample, original, previous):
    claim.require(sample["status"] == "running" and sample["attempt"] == 1
                  and sample["owner"] == original["owner"] and sample["token"] == original["token"]
                  and sample["remaining"] > 0 and sample["deadline"] >= previous["deadline"],
                  "scan lost its current lease, changed attempts or moved its deadline backwards")


def observe_renewals(read_sql, execution, owner, source, evidence, report):
    query = f"""SELECT JSON_OBJECT('owner',lease_owner,'token',SHA2(lease_token,256),
        'status',status,'attempt',attempt,'deadline',lease_expires_at,
        'age',TIMESTAMPDIFF(MICROSECOND,started_at,CURRENT_TIMESTAMP(6)),
        'remaining',TIMESTAMPDIFF(MICROSECOND,CURRENT_TIMESTAMP(6),lease_expires_at),
        'lifetime',TIMESTAMPDIFF(MICROSECOND,started_at,lease_expires_at))
        FROM common.task_executions WHERE execution_id='{execution}'"""
    first, = read_sql(query)
    claim.require(first["owner"] == owner and first["token"] and first["lifetime"] == 120_000_000,
                  "expected the original two-minute lease")
    claim.wait_for(lambda: source_count(source, waiting=True) == 1, 12, "scan did not reach the source lock")
    previous = first
    renewals = report["renewals"] = []
    issued = False
    deadline = time.monotonic() + 165
    samples = evidence / "worker-samples.jsonl"
    with samples.open("x") as stream:
        while time.monotonic() < deadline:
            try:
                current, = read_sql(query)
            except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as error:
                if not issued or renewals:
                    raise
                print(json.dumps(dict(at=time.monotonic_ns(), unavailable=type(error).__name__)), file=stream, flush=True)
                time.sleep(.5)
                continue
            sample = {k: v for k, v in current.items() if k != "token"}
            sample.update(at=time.monotonic_ns(), same_token=current["token"] == first["token"])
            print(json.dumps(sample), file=stream, flush=True)
            if issued and current["status"] == "failed" and current["attempt"] == 1:
                # Preserve this failure, but still measure whether the same pool
                # can process a separate request after the leader election.
                failure, = read_sql(f"""SELECT JSON_OBJECT('code',JSON_UNQUOTE(JSON_EXTRACT(error_details,'$.code')),
                    'duration_us',TIMESTAMPDIFF(MICROSECOND,started_at,completed_at),
                    'starts',(SELECT COUNT(*) FROM common.execution_events WHERE execution_id='{execution}'
                              AND kind='started')) FROM common.task_executions WHERE execution_id='{execution}'""")
                report["failed_scan"] = failure
                claim.require(failure["code"] == "meta.execution.lease_expired_recovery_required"
                              and failure["duration_us"] >= previous["lifetime"] and failure["starts"] == 1,
                              "unexpected failed scan during renewal")
                return
            verify_lease(current, first, previous)
            if current["deadline"] > previous["deadline"]:
                renewals.append(sample)
            if not issued and current["age"] >= 27_000_000:
                claim.require(current["age"] < 30_000_000 and not renewals, "missed first renewal window")
                (evidence / "worker-inject").touch()
                issued = True
            if current["age"] > first["lifetime"] + 2_000_000:
                claim.require(len(renewals) >= 3 and source_count(source, waiting=True) == 1,
                              "scan did not retain the source query across the original lease")
                stop = int((evidence / "worker-stop-ns").read_text())
                elected = int((evidence / "worker-elected-ns").read_text())
                claim.require(stop < elected < sample["at"] and stop < renewals[0]["at"],
                              "renewal and election were not observed in the fault window")
                report.update(election_ms=(elected-stop)/1e6, first_renewal_ms=(renewals[0]["at"]-stop)/1e6,
                              held_past_initial_expiry_us=current["age"] - first["lifetime"])
                return
            previous = current
            time.sleep(.5)
    raise claim.ClaimError("renewal observation did not span the initial deadline")


def observe(private, evidence, gateway, observer, source, source_address, sha, report, fault=False):
    settings = dict(line.split("=", 1) for line in (private / "meta.env").read_text().splitlines())

    def read_sql(query):
        result = subprocess.run(
            ["docker", "exec", "-e", "MYSQL_PWD", "-i", observer, "obclient", "--connect-timeout=5",
             "-h", settings["ADDP_MYSQL_HOST"], "-P", settings["ADDP_MYSQL_PORT"],
             "-u", settings["ADDP_DATABASE_RUNTIME_USER"], "-NB", "-D", "meta"],
            input=f"START TRANSACTION READ ONLY;\n{query};\nCOMMIT;\n",
            env=dict(os.environ, MYSQL_PWD=settings["ADDP_DATABASE_RUNTIME_PASSWORD"]),
            text=True, capture_output=True, check=True, timeout=8,
        )
        return [json.loads(line) for line in result.stdout.splitlines()]

    report["phase"] = "runtime"
    for module, name, port in (("system", "http-ready", 8180), ("gateway", "http-gateway-ready", 8000),
                               ("meta", "meta-ready", 8082)):
        ready = json.loads((evidence / f"{name}.json").read_text())
        service = preflight.parse_service(f"{module}=http://127.0.0.1:{port}")
        preflight.validate_health(service, ready, sha, "ready")
    def workers():
        rows = read_sql("""
        SELECT JSON_OBJECT('instance',instance_id,'capacity',capacity,'started_at',started_at)
        FROM common.background_runtime_heartbeats WHERE module='meta' AND role='execution_worker'
          AND runtime_name='scan' AND stopped_at IS NULL AND expires_at>CURRENT_TIMESTAMP(6)
            ORDER BY instance_id
        """)
        return rows if len(rows) == (2 if fault else 1) else None

    pool = claim.wait_for(workers, 30, "Meta Worker heartbeat missing")
    claim.require(all(w["capacity"] == 1 for w in pool), "expected one declared slot per Worker")
    if fault:
        claim.require(settings["ADDP_MYSQL_PORT"] == "2883", "Meta must use ODP")
        report["workers"] = pool
    else:
        report["worker"] = pool[0]

    report["phase"] = "identity"
    system = iam.SystemAPI(gateway, browser_session=True)
    meta = iam.SystemAPI(gateway, "meta")
    username = "oceanbase-meta-operator"
    context, token, password = iam.create_tenant(private, system, "oceanbase-meta", username)
    principal, tenant = int(context["principal"]["id"]), int(context["context"]["tenant_id"])
    membership = context["context"]["tenant_membership_id"]
    role_keys = {"tenant.data_steward", "tenant.engine_lifecycle_operator",
                 "tenant.engine_access_delegation_administrator"}
    roles = system.call("tenant-roles", "GET", "/tenant/roles", 200, token=token)
    role_ids = [row["id"] for row in roles if row["role_key"] in role_keys]
    claim.require(len(role_ids) == len(role_keys), "scan or source-management role is absent")
    token, totp_secret, next_code = system.enroll_totp(token, password)
    system.call("grant-meta-roles", "POST", "/tenant/role_assignments", 201, token=token,
                data={"membership_id": membership, "role_ids": role_ids, "reason": "Disposable Meta acceptance"})
    # The enrollment consumed this user's current TOTP code.
    time.sleep(max(0, next_code - time.time() + 3))
    token = system.login(username, password, totp_secret)
    report.update(tenant_id=tenant, principal_id=principal, phase="source")
    engine = system.call("register-pg-source", "POST", "/engines", 201, token=token, data={
        "name": "OceanBase Meta fixture", "engine_type": "postgresql", "engine_origin": "general",
        "connection_info": {"host": source_address, "port": 5432, "database": "metric_fixture",
                            "user": "meta_scan_reader", "password": (private / "meta-source-password").read_text().strip(),
                            "sslmode": "disable"},
    })
    engine_id = int(engine["id"])
    claim.require(engine_id > 0 and engine["engine_type"] == "postgresql", "unexpected source binding")
    report.update(engine_id=engine_id, phase="submit")
    claim.require(read_sql("SELECT JSON_OBJECT('existing',COUNT(*)) FROM meta.meta_item") == [{"existing": 0}],
                  "Meta produced items before the single scan")
    claim.require(read_sql(f"""SELECT JSON_OBJECT('existing',COUNT(*)) FROM common.task_executions
                               WHERE tenant_id={tenant} AND module='meta' AND task_type='scan'""") == [{"existing": 0}],
                  "Meta queued a scan before the single Gateway submission")

    def scan(report, number, fault):
        with claim.hold_source(source, hold_seconds=210 if fault else 30):
            submitted = meta.call("submit-scan", "POST", "/scan/run/manual", 201, token=token, data={
                "engine_id": engine_id, "catalog_paths": ["public"], "scan_depth": "basic", "trigger_type": "manual",
            })
            execution = str(UUID(submitted["execution_id"]))
            claim.require(execution == submitted["execution_id"], "unexpected execution UUID")
            report.update(execution_id=execution, phase="claim")
            row, = claim.wait_for(lambda: read_sql(f"""
                SELECT JSON_OBJECT('execution_id',e.execution_id,'tenant_id',e.tenant_id,
                    'status',e.status,'attempt',e.attempt,'lease_owner',e.lease_owner,
                    'lease_valid',e.lease_token IS NOT NULL AND e.lease_expires_at>CURRENT_TIMESTAMP(6),
                    'started_at',e.started_at,'event_id',v.id,'event_attempt',v.attempt,'event_at',v.occurred_at)
                FROM common.task_executions e JOIN common.execution_events v
                  ON v.execution_id=e.execution_id AND v.tenant_id=e.tenant_id AND v.kind='started'
                WHERE e.execution_id='{execution}' AND e.module='meta' AND e.task_type='scan'
                  AND e.execution_boundary='bounded' AND e.status='running'
            """), 20, "live claimed execution and started event did not appear")
            claim.require(row["tenant_id"] == tenant and row["attempt"] == row["event_attempt"] == 1
                          and row["lease_owner"] in {w["instance"] + "-1" for w in pool} and row["lease_valid"] == 1
                          and row["event_id"] > 0 and row["started_at"] <= row["event_at"],
                          "claim was not made by the registered slot under a valid lease")
            report["claim"] = row
            if fault:
                report["phase"] = "renew"
                observe_renewals(read_sql, execution, row["lease_owner"], source, evidence, report)
                if "failed_scan" in report:
                    return

        report["phase"] = "terminal"
        def terminal():
            status, body = meta.request("GET", f"/executions/{execution}", token=token)
            claim.require(status == 200, f"execution read returned HTTP {status}")
            run = json.loads(body)
            return run if run["status"] not in {"pending", "running"} else None

        run = claim.wait_for(terminal, 60, "scan did not reach a terminal state")
        report["terminal"] = {key: run.get(key) for key in
                              ("execution_id", "status", "attempt", "tenant_id", "triggered_by",
                               "started_at", "completed_at", "scan_context")}
        report["terminal"]["error_category"] = run.get("error_details", {}).get("category")
        claim.require(run["execution_id"] == execution and run["status"] == "success" and run["attempt"] == 1
                      and run["tenant_id"] == tenant and run["triggered_by"] == principal
                      and run["scan_context"] == {"engine_id": engine_id, "scan_depth": "basic"}
                      and run["completed_at"] >= run["started_at"], "Gateway terminal observation differs")
        events = read_sql(f"""
            SELECT JSON_OBJECT('id',id,'kind',kind,'attempt',attempt)
            FROM common.execution_events WHERE execution_id='{execution}' AND tenant_id={tenant}
              AND kind IN ('started','completed','failed','cancelled','timeout') ORDER BY id
        """)
        claim.require([(event["kind"], event["attempt"]) for event in events] == [("started", 1), ("completed", 1)]
                      and events[0]["id"] == row["event_id"], "durable terminal event differs")
        claim.require(read_sql(f"""SELECT JSON_OBJECT('total',COUNT(*)) FROM common.task_executions
                                   WHERE tenant_id={tenant} AND module='meta' AND task_type='scan'""") == [{"total": number}],
                      "unexpected scan count")
        report.update(events=events, phase="readback")

    scan(report, 1, fault)
    if fault:
        report["phase"] = "recovery-scan"
        report["source_calls"] = [source_count(source)]
        lost = "failed_scan" in report
        first_count = 0 if lost else 1
        claim.require(report["source_calls"] == [first_count], "unexpected completed source enumeration count")
        report["recovery"] = {}
        scan(report["recovery"], 2, False)
        report["source_calls"].append(source_count(source))
        claim.require(report["source_calls"] == [first_count, first_count + 1], "unexpected repeated source enumeration")
        claim.require(workers() == pool, "Worker registration changed")
        rows = read_sql(f"""SELECT JSON_OBJECT('execution',execution_id,'status',status,'attempt',attempt,
                           'released',lease_token IS NULL AND lease_owner IS NULL AND lease_expires_at IS NULL)
            FROM common.task_executions WHERE tenant_id={tenant} AND module='meta' AND task_type='scan'
            ORDER BY execution_id""")
        ids = [report["execution_id"], report["recovery"]["execution_id"]]
        expected = [dict(execution=ids[0], status="failed" if lost else "success", attempt=1, released=True),
                    dict(execution=ids[1], status="success", attempt=1, released=True)]
        claim.require(ids[0] != ids[1] and rows == sorted(expected, key=lambda row: row["execution"]),
                      "terminal attempt or lease release differs")
        report["released"] = rows
    items = read_sql(f"""
        SELECT JSON_OBJECT('id',i.id,'full_name',i.full_name,'type',i.item_type,'fingerprint',i.fingerprint,
                           'schema',n.name,'depth',i.scanned_depth,
                           'fields',JSON_EXTRACT(i.attributes,'$.type_info.table.fields'))
        FROM meta.meta_item i JOIN meta.meta_node n
          ON n.id=i.node_id AND n.tenant_id=i.tenant_id AND n.engine_id=i.engine_id
        WHERE i.tenant_id={tenant} AND i.engine_id={engine_id} AND i.deleted_at IS NULL
          AND n.node_type='schema' AND n.deleted_at IS NULL
    """)
    name = "public.metric_people"
    fingerprint = hashlib.sha256(f"{engine_id}:{name}".encode()).hexdigest()
    item, = items
    claim.require(item["id"] > 0 and item["full_name"] == name and item["type"] == "table"
                  and item["fingerprint"] == fingerprint and item["schema"] == "public"
                  and item["depth"] == "basic" and item["fields"] is None,
                  "persisted table identity or basic-scan depth differs")
    facts = system.call("read-scanned-item-facts", "GET",
                        f"/engines/{engine_id}/data-items/{fingerprint}/authorization-facts", 200, token=token)
    claim.require(facts["engine_id"] == str(engine_id) and facts["item_fingerprint"] == fingerprint
                  and facts["full_name"] == name and facts["item_type"] == "table"
                  and facts["basis_state"] == "complete", "Gateway did not read back the persisted Meta item")
    feed, = read_sql(f"""
        SELECT JSON_OBJECT('total',COUNT(*),'first_seq',MIN(c.feed_seq),'last_seq',MAX(c.feed_seq),
                           'position',MAX(p.last_seq),'matching',SUM(c.source_identity='{fingerprint}'))
        FROM meta.data_item_changes c JOIN meta.catalog_feed_position p ON p.tenant_id=c.tenant_id
        WHERE c.tenant_id={tenant}
    """)
    claim.require(feed["first_seq"] == 1 and feed["last_seq"] == feed["position"] == feed["total"]
                  and feed["matching"] > 0, "scanned item and tenant Catalog sequence differ")
    report.update(item=item, catalog_feed=feed, gateway_readback=200)
    if "failed_scan" in report:
        report["phase"] = "expired-before-recovery-scan"
        raise claim.ClaimError("original scan expired even though the independent recovery scan succeeded")
    report.update(phase="complete", result="passed")


if __name__ == "__main__":
    if sys.argv[1:2] == ["--inventory-layout"]:
        work, layout, phase = sys.argv[2:]
        work = Path(work)
        hosts = inventory_hosts(work, layout)
        if phase == "before":
            print(*hosts)
        else:
            report = inventory_metrics(work, layout, hosts)
            (work / "meta-layout.json").write_text(json.dumps(report, indent=2) + "\n")
        sys.exit(0)
    private, evidence, gateway, observer, source, address, sha, *options = sys.argv[1:]
    claim.require(options in ([], ["--worker-failover"]), "unexpected scan options")
    evidence = Path(evidence)
    report = {"result": "failed", "sha": sha}
    try:
        observe(Path(private), evidence, gateway, observer, source, address, sha, report, fault=bool(options))
    finally:
        (evidence / "meta-scan.json").write_text(json.dumps(report, indent=2) + "\n")
