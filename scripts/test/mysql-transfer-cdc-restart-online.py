"""Observe a PostgreSQL CDC task across the production MySQL/Kafka release lifecycle."""

import argparse
import hashlib
from importlib import import_module
import json
import os
from pathlib import Path
import re
import subprocess

from scripts.utils.hosted_mysql_platform import SuiteError, command, login, mysql_read, require

cdc = import_module("scripts.test.transfer-continuous-events-online")
registration = import_module("scripts.test.online-engine-registration")
OWNER = "/api/v1/transfer"
TARGET = "public.continuous_cdc_target"
SEED = [[1, "full-kafka-cdc-initial"]]
FINAL = SEED + [[2, "full-kafka-cdc-offline-marker"]]


def inspect_container(identifier, project, service):
    values = json.loads(command(["docker", "inspect", identifier]))
    item, = values
    labels = item["Config"]["Labels"]
    require(item["State"]["Running"] and labels.get("com.docker.compose.project") == project
            and labels.get("com.docker.compose.service") == service
            and "addp-network" in item["NetworkSettings"]["Networks"], f"{service}: unexpected container ownership")
    return item


class RestartProbe:
    def __init__(self, args):
        require(os.uname().sysname == "Linux" and os.environ.get("ADDP_TEST_FULL_KAFKA_DISPOSABLE") == "1",
                "an explicitly owned isolated Linux Docker host is required")
        self.root = Path(args.product_dir).resolve()
        self.report = Path(args.report)
        self.state = Path(args.state)
        self.mysql = args.mysql
        self.pg = args.source
        self.fixture_project = args.fixture_project
        require(all(re.fullmatch("[0-9a-f]{64}", identity) for identity in (self.mysql, self.pg))
                and self.mysql != self.pg, "exact distinct fixture container IDs are required")
        manifest_path = self.root / "dist/compose-release/manifest.json"
        self.manifest = json.loads(manifest_path.read_text())
        require(self.manifest["source_commit"] == args.product_commit ==
                command(["git", "-C", str(self.root), "rev-parse", "HEAD"]), "product SHA differs from fixed release")
        settings = self.manifest["selection"]
        require((settings["ADDP_DEPLOYMENT_SCOPE"], settings["ADDP_INFRA_DATABASE_PROVIDER"],
                 settings["ADDP_INFRA_MESSAGE_PROVIDER"]) == ("full", "mysql", "kafka"),
                "formal full MySQL/Apache Kafka release is required")
        require("postgres" not in self.manifest["projects"]["infra"], "release included a platform PostgreSQL")
        require(not re.search(r"(?m)^\s*(?:export\s+)?(?:ADDP_DATABASE_DEPLOY_\w+|MYSQL_ROOT_PASSWORD)\s*=",
                              (self.root / ".env").read_text()), "release configuration contains database deployment credentials")
        inspect_container(self.mysql, self.fixture_project, "mysql")
        source = inspect_container(self.pg, self.fixture_project, "cdc-source")
        require(not source["HostConfig"]["PortBindings"],
                "business PostgreSQL must be isolated from host ports")
        require(not self.state.resolve().is_relative_to(self.report.resolve().parent),
                "private state must stay outside the evidence directory")
        self.facts = json.loads(Path(args.facts).read_text())
        self.tenant = int(self.facts["tenant_id"])
        require(self.tenant > 1, "the tenant must be disposable")

    def actor(self, role):
        user = "kafka-cdc-" + role
        return login(user, os.environ[f"ADDP_TEST_MYSQL_CDC_{role.upper()}_PASSWORD"], self.facts[user], self.tenant)

    def record(self, stage, **facts):
        report = json.loads(self.report.read_text()) if self.report.exists() else {
            "product_commit": self.manifest["source_commit"], "platform_db": "mysql", "business_db": "postgresql",
            "release_scope": "full", "provider": "kafka", "checks": [], "result": "incomplete"}
        report["stage"] = stage
        report["checks"].append({"stage": stage, **facts})
        if stage == "complete":
            report["result"] = "passed"
        self.report.write_text(json.dumps(report, sort_keys=True, indent=2) + "\n")
        print(f"Full Kafka CDC: {stage}", flush=True)

    def pg_sql(self, query):
        return command(["docker", "exec", "-i", self.pg, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1",
                        "-U", "postgres", "-d", "continuous_fixture"], input=query)

    def rows(self):
        return json.loads(self.pg_sql(f"SELECT json_agg(json_build_array(id,label) ORDER BY id) "
                                      f"FROM (SELECT id,label FROM {TARGET} ORDER BY id LIMIT 3) AS bounded;"))

    def checkpoint(self, task, engine):
        raw = mysql_read(self.mysql, f"""
SELECT JSON_OBJECT('generation',r.generation,'topic',r.topic_name,'group',r.consumer_group,
 'connector',r.connector_name,'source',r.source_identity,'apply',t.apply_identity,'desired',t.desired_state,
 'slot',p.slot_name,'publication',p.publication_name,'partition',s.partition,'type',s.position_type,
 'version',s.position_version,'position',s.position,'state_version',s.state_version,
 'position_execution',s.updated_execution_id,'active_execution',l.execution_id,
 'owner',l.owner_instance_id,'fencing',l.fencing_token)
FROM transfer.transfer_tasks t
JOIN transfer.capture_resources r ON r.task_id=t.id AND r.tenant_id=t.tenant_id
JOIN transfer.postgresql_capture_resources p ON p.capture_resource_id=r.id
JOIN transfer.sync_states s ON s.task_id=t.id AND s.source_identity=r.source_identity AND s.partition='0'
LEFT JOIN transfer.runtime_leases l ON l.task_id=t.id AND l.lease_until>UTC_TIMESTAMP(6)
WHERE t.id={int(task)} AND t.tenant_id={self.tenant} AND t.deleted_at IS NULL AND r.status='running'
  AND r.source_engine_id={int(engine)} AND r.source_type='postgresql'
  AND r.source_database='continuous_fixture' AND r.source_schema='public' AND r.source_table='continuous_source'
  AND p.slot_owned AND p.publication_owned;
""")
        return json.loads(raw) if raw else None

    def target_offset(self, point):
        apply = cdc.canonical_uuid(point["apply"])
        row = json.loads(self.pg_sql(f"""
SELECT json_build_object('next_offset', next_offset, 'source', source_identity, 'target', target_identity,
                         'partition', partition, 'type', position_type, 'version', position_version)
FROM addp_transfer.apply_positions WHERE apply_identity='{apply}'::uuid AND partition='0';
"""))
        require((row["partition"], row["type"], row["version"], row["source"], row["target"])
                == ("0", "kafka_offset", "v1", point["source"], TARGET), "target ledger identity differs")
        return row["next_offset"]

    def broker_command(self, *args):
        user = os.environ["INFRA_KAFKA_ADMIN_USERNAME"]
        password = os.environ["INFRA_KAFKA_ADMIN_PASSWORD"]
        argv = ["docker", "run", "--rm", "--network", "addp-network",
                "--entrypoint", "/usr/bin/rpk", os.environ["REDPANDA_IMAGE"], *args,
                "-X", "brokers=platform-broker:29092", "-X", "user=" + user,
                "-X", "pass=" + password, "-X", "sasl.mechanism=SCRAM-SHA-256"]
        try:
            result = subprocess.run(argv, capture_output=True, text=True, timeout=25)
        except subprocess.TimeoutExpired as error:
            raise SuiteError(f"broker read timed out after {error.timeout:g}s: {args[0]}/{args[1]}") from None
        require(result.returncode == 0, f"broker read failed: {args[0]}/{args[1]}")
        return result.stdout

    def resources(self, point):
        broker = inspect_container("addp-kafka", "addp-infra", "kafka")
        connect = inspect_container("addp-kafka-connect", "addp-infra", "kafka-connect")
        require(all(item["Config"]["Labels"]["com.docker.compose.project.working_dir"] == str(self.root)
                    for item in (broker, connect)), "Infra belongs to a different release root")
        images = self.manifest["image_ids"]
        release_images = self.manifest["projects"]["infra"]
        require(all(item["Image"] == images[release_images[service]] and item["State"]["Health"]["Status"] == "healthy"
                    for service, item in (("kafka", broker), ("kafka-connect", connect))),
                "broker or Connect differs from the healthy immutable release")
        infra = command(["docker", "ps", "-a", "--filter", "label=com.docker.compose.project=addp-infra",
                         "--format", '{{.Label "com.docker.compose.service"}}']).splitlines()
        require({"kafka", "kafka-init", "kafka-connect"} <= set(infra) and not {"redpanda", "redpanda-init"} & set(infra),
                "Infra does not own exactly the Apache Kafka selection")
        volume, = [mount["Name"] for mount in broker["Mounts"]
                   if mount["Type"] == "volume" and mount["Destination"] == "/var/lib/kafka/data"]
        require(re.fullmatch(r"[A-Za-z0-9_.-]{1,255}", point["connector"]), "invalid connector identity")
        config = subprocess.run(["docker", "exec", connect["Id"], "curl", "-fsS", "--max-time", "7",
                                 f"http://127.0.0.1:8083/connectors/{point['connector']}/config"],
                                check=True, capture_output=True, text=True, timeout=12)
        rendered = json.loads(config.stdout)
        require(rendered["connector.class"] == "io.debezium.connector.postgresql.PostgresConnector"
                and rendered["slot.name"] == point["slot"] and rendered["publication.name"] == point["publication"],
                "Connect does not identify the original PostgreSQL capture resources")
        return {"kafka_container": broker["Id"], "connect_container": connect["Id"], "kafka_volume": volume,
                "config_sha256": hashlib.sha256(json.dumps(rendered, sort_keys=True).encode()).hexdigest()}

    def tail(self, topic):
        descriptions = json.loads(self.broker_command("topic", "describe", topic, "--print-partitions", "--format", "json"))
        partitions, = descriptions
        partition, = partitions["partitions"]
        require(partition["partition"] == 0, "unexpected CDC partition")
        return partition["high_watermark"]

    def seed(self):
        self.record("source_prepare")
        require(self.pg_sql("SHOW wal_level;") == "logical", "business PostgreSQL lacks logical WAL")
        self.pg_sql((self.root / "common/engine/plugins/postgresql/cdc_target_init.sql").read_text())
        self.pg_sql("CREATE TABLE public.continuous_source (id bigint PRIMARY KEY, label text NOT NULL);"
                    "INSERT INTO public.continuous_source VALUES (1,'full-kafka-cdc-initial');")
        actor, preparer, registrar = (self.actor(role) for role in ("actor", "preparer", "registrar"))
        engine = registration.register_engine(registrar.base_url, registrar.token, {
            "name": "Full release CDC PostgreSQL", "engine_type": "postgresql", "engine_origin": "general",
            "connection_info": {"host": "cdc-source", "port": 5432, "database": "continuous_fixture", "user": "postgres",
                                "password": os.environ["ADDP_TEST_CDC_SOURCE_PASSWORD"], "sslmode": "disable"},
        })
        self.record("source_scan", engine=engine)
        scan = cdc.canonical_uuid(preparer.request("POST", "/api/v1/meta/scan/run/manual", (201,), {
            "engine_id": engine, "scan_depth": "deep", "trigger_type": "manual", "force": True,
        }).payload["execution_id"])

        def scanned():
            status = preparer.request("GET", f"/api/v1/meta/executions/{scan}", (200,)).payload["status"]
            require(status not in {"failed", "cancelled", "timeout"}, "Meta source scan reached a failed terminal state")
            return status == "success"

        cdc.until(scanned)
        cdc.until(lambda: mysql_read(self.mysql, "SELECT initialized FROM transfer.protection_projection_checkpoints "
                                    f"WHERE tenant_id={self.tenant};") == "1")
        self.record("task_create", engine=engine, scan_execution=scan)
        name = "full-kafka-cdc-restart"
        task = actor.request("POST", f"{OWNER}/task-definitions", (201,), {
            "name": name, "task_type": "sync", "enabled": False, "auto_scan_metadata": False,
            "batch_size": 1000, "config": cdc.task_config("cdc", engine, None),
        }).payload["id"]
        cdc.approve_cdc_target(preparer, self.tenant, task, engine, "continuous_cdc_target")
        self.record("task_start", task_id=task)
        actor.timeout = 60
        initial = cdc.canonical_uuid(actor.request("POST", f"{OWNER}/task-definitions/{task}/start", (200,)).payload["execution_id"])

        def ready():
            point = self.checkpoint(task, engine)
            if not point or point["active_execution"] != initial or point["position_execution"] != initial:
                return None
            if point["position"]["values"].get("initial_snapshot_completed") != "true":
                return None
            offset = cdc.kafka_checkpoint_offset(point)
            return (point, offset) if self.target_offset(point) == offset and self.rows() == SEED else None

        self.record("initial_checkpoint", task_id=task, execution=initial)
        point, offset = cdc.until(ready)
        require(point["generation"] == 1 and point["desired"] == "running" and self.tail(point["topic"]) == offset,
                "the initial broker and checkpoints did not converge")
        resources = self.resources(point)
        fd = os.open(self.state, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w") as output:
            json.dump({"task": task, "engine": engine, "initial": initial, "point": point,
                       "offset": offset, "resources": resources}, output, sort_keys=True)
        self.record("initial", task_id=task, execution=initial, generation=point["generation"],
                    transfer_next_offset=offset, target_next_offset=offset, topic_sha256=hashlib.sha256(point["topic"].encode()).hexdigest(),
                    first_row_count=1, **resources)

    def lifecycle(self, script):
        env = {key: value for key, value in os.environ.items()
               if not key.startswith(("ADDP_DATABASE_DEPLOY_", "ADDP_TEST_")) and key != "MYSQL_ROOT_PASSWORD"}
        subprocess.run(["bash", "scripts/prod/" + script], cwd=self.root, env=env, check=True, timeout=900)

    def cycle(self):
        state = json.loads(self.state.read_text())
        task, engine, initial = (state[key] for key in ("task", "engine", "initial"))
        point, offset, resources = (state[key] for key in ("point", "offset", "resources"))
        self.record("production_stop")
        self.lifecycle("stop.sh")
        for project in ("addp-platform", "addp-runtimes"):
            require(not command(["docker", "ps", "-aq", "--filter", f"label=com.docker.compose.project={project}"]),
                    f"production stop left containers in {project}")
        closed = json.loads(mysql_read(self.mysql, f"""
SELECT JSON_OBJECT('status',e.status,'reason',JSON_UNQUOTE(JSON_EXTRACT(e.metadata,'$.stop_reason')),
 'confirmed',s.stopped_at IS NOT NULL)
FROM common.task_executions e JOIN transfer.runtime_sessions s ON s.execution_id=e.execution_id AND s.tenant_id=e.tenant_id
WHERE e.execution_id='{cdc.canonical_uuid(initial)}' AND e.tenant_id={self.tenant} AND s.task_id={int(task)};
"""))
        require(closed == {"status": "cancelled", "reason": "worker_shutdown", "confirmed": 1},
                "old production Worker exit was not acknowledged with worker_shutdown")
        stopped = self.checkpoint(task, engine)
        require(stopped == {**point, "active_execution": None, "owner": None, "fencing": None}
                and self.target_offset(stopped) == offset and self.rows() == SEED and self.resources(stopped) == resources,
                "production stop changed the sealed capture, checkpoints or target")
        self.record("offline_marker", worker_exit=closed, task_id=task, desired="running", original_offsets=[offset, offset])
        self.pg_sql("INSERT INTO public.continuous_source VALUES (2,'full-kafka-cdc-offline-marker');")
        cdc.until(lambda: self.tail(point["topic"]) >= offset + 1)
        require(self.tail(point["topic"]) == offset + 1, "offline source commit did not add exactly one CDC record")
        raw = self.broker_command("topic", "consume", point["topic"], "--partitions", "0", "--offset", str(offset),
                                  "--num", "1", "--format", "json", "--pretty-print=false")
        marker = json.loads(raw)
        value = json.loads(marker["value"])
        require((marker["topic"], marker["partition"], marker["offset"], value["op"]) == (point["topic"], 0, offset, "c")
                and [value["after"]["id"], value["after"]["label"]] == FINAL[1], "offline Kafka record differs")
        require(self.checkpoint(task, engine) == stopped and self.target_offset(stopped) == offset and self.rows() == SEED,
                "Transfer or the target advanced while application containers were absent")
        self.record("production_start", offline_source_record_offset=offset, offline_target_marker_count=0,
                    transfer_checkpoint_unchanged=True, target_ledger_unchanged=True)
        self.lifecycle("start.sh")
        self.lifecycle("health-check.sh")
        actor = self.actor("actor")

        def resumed():
            new = self.checkpoint(task, engine)
            if not new or not new["active_execution"] or new["active_execution"] == initial:
                return None
            return new if (new["active_execution"] == new["position_execution"]
                           and cdc.kafka_checkpoint_offset(new) == self.target_offset(new) == offset + 1
                           and self.rows() == FINAL) else None

        self.record("resumed_checkpoint", task_id=task)
        resumed_point = cdc.until(resumed)
        replacement = cdc.canonical_uuid(resumed_point["active_execution"])
        executions = actor.request("GET", f"{OWNER}/executions/{replacement}", (200,)).payload
        metadata = executions["metadata"]
        require(executions["status"] == "running" and metadata["recovery_reason"] == "worker_shutdown"
                and metadata["recovered_from_execution_id"] == initial, "replacement lost the original execution linkage")
        binding = ("generation", "topic", "group", "connector", "source", "apply", "slot", "publication", "desired")
        require(all(resumed_point[key] == point[key] for key in binding) and resumed_point["owner"] != point["owner"]
                and resumed_point["fencing"] > point["fencing"] and self.resources(resumed_point) == resources
                and self.tail(point["topic"]) == offset + 1, "restart changed the original capture or did not replace the Worker")
        self.record("complete", task_id=task, original_execution=initial, resumed_execution=replacement,
                    recovery_reason="worker_shutdown", capture_generation=point["generation"], capture_unchanged=True,
                    transfer_next_offset=offset + 1, target_next_offset=offset + 1, unique_target_marker_count=1,
                    **resources)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("phase", choices=("seed", "cycle"))
    for field in ("product-dir", "product-commit", "fixture-project", "mysql", "source", "facts", "state", "report"):
        parser.add_argument("--" + field, required=True)
    args = parser.parse_args()
    probe = RestartProbe(args)
    getattr(probe, args.phase)()


if __name__ == "__main__":
    main()
