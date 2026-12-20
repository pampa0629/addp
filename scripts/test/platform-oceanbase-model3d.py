"""Verify Manager OSGB processing through Gateway, ODP and independent S3 reads."""
import base64
import hashlib
from importlib import import_module
import json
import os
from pathlib import Path
import subprocess
import time
from uuid import UUID, uuid4

manager = import_module("scripts.test.manager-internal-artifact-lineage-online")
BUCKET = "ob-model-source"
KEY = "model3d/osgb/model.osgb"
SOURCE_SHA = "c5673a506f2c3d32de16a1c5bdb600d8944b9bc66e61264990282ad83df212ef"

# Use the pinned image's SDK in a separate process. Credentials stay on stdin.
S3 = """
from minio import Minio
from minio.error import S3Error
import base64, io, json, sys
cfg = json.load(sys.stdin)
client = Minio(cfg['endpoint'], access_key=cfg['access_key'], secret_key=cfg['secret_key'], secure=False)
bucket, key = cfg['bucket'], cfg['key']
if cfg['action'] == 'seed':
    client.make_bucket(bucket)
    data = base64.b64decode(cfg['source'])
    client.put_object(bucket, key, io.BytesIO(data), len(data))
elif cfg['action'] == 'clean':
    client.remove_object(bucket, key)
    client.remove_bucket(bucket)
    sys.exit(0)
try:
    result = client.get_object(bucket, key)
except S3Error as exc:
    if cfg['action'] == 'absent' and exc.code == 'NoSuchKey':
        sys.exit(0)
    raise
assert cfg['action'] != 'absent'
sys.stdout.buffer.write(result.read())
"""


def check_events(events):
    if [(event["kind"], event["attempt"]) for event in events] != [("started", 1), ("completed", 1)]:
        raise RuntimeError("expected one Worker start and completion at attempt 1")


def check_glb(raw, physical, size, digest):
    if not raw or len(raw) != size or raw != physical or hashlib.sha256(raw).hexdigest() != digest:
        raise RuntimeError("Gateway GLB, stored bytes, DB size and converter digest must agree")


def verify(private, artifacts, reader, operator, facts, observer, runtime, endpoint, sha):
    def settings(name):
        return dict(line.split("=", 1) for line in (private / name).read_text().splitlines())

    db = settings("manager.env")
    creds = settings("model-source.env")
    source = dict(endpoint=endpoint, access_key=creds["RUSTFS_ACCESS_KEY"],
                  secret_key=creds["RUSTFS_SECRET_KEY"], use_ssl=False)
    infra = dict(endpoint=db["MINIO_ENDPOINT"], access_key=db["MINIO_ROOT_USER"], secret_key=db["MINIO_ROOT_PASSWORD"])
    assert infra["endpoint"] != endpoint
    tenant = int(facts["tenant_id"])
    report = dict(version=sha, tenant=tenant, result="failed")

    def record(phase, **values):
        report.update(phase=phase, **values)
        (artifacts / "manager-model3d.json").write_text(json.dumps(report, indent=2) + "\n")

    def storage(connection, action, bucket, key, **kwargs):
        cfg = dict(connection, action=action, bucket=bucket, key=key, **kwargs)
        return subprocess.run(["docker", "exec", "-i", runtime, "python", "-c", S3],
                              input=json.dumps(cfg).encode(), capture_output=True, check=True, timeout=30).stdout

    def query(statement):
        result = subprocess.run(
            ["docker", "exec", "-e", "MYSQL_PWD", "-i", observer, "obclient", "--connect-timeout=5",
             "-h", db["ADDP_MYSQL_HOST"], "-P", db["ADDP_MYSQL_PORT"],
             "-u", db["ADDP_DATABASE_RUNTIME_USER"], "-rNB", "-D", "manager"],
            input=f"START TRANSACTION READ ONLY;\n{statement};\nCOMMIT;\n",
            env=dict(os.environ, MYSQL_PWD=db["ADDP_DATABASE_RUNTIME_PASSWORD"]),
            text=True, capture_output=True, check=True, timeout=10)
        return [json.loads(line) for line in result.stdout.splitlines()]

    def events(execution, module, task):
        assert str(UUID(execution)) == execution
        rows = query(f"""SELECT JSON_OBJECT('id',v.id,'kind',v.kind,'attempt',v.attempt)
            FROM common.task_executions e JOIN common.execution_events v
              ON v.tenant_id=e.tenant_id AND v.execution_id=e.execution_id
            WHERE e.tenant_id={tenant} AND e.execution_id='{execution}' AND e.status='success'
              AND e.module='{module}' AND e.task_type='{task}' AND e.attempt=1
              AND v.kind IN ('started','completed','failed','cancelled','timeout') ORDER BY v.id""")
        check_events(rows)
        return rows

    record("source")
    sample = (Path(__file__).resolve().parents[2] / "business/fixtures/manager/addp_online_model_fixture.osgb").read_bytes()
    assert hashlib.sha256(sample).hexdigest() == SOURCE_SHA
    assert storage(source, "seed", BUCKET, KEY, source=base64.b64encode(sample).decode()) == sample
    model = grant = None
    try:
        record("register", source_sha256=SOURCE_SHA)
        engine = operator.request("POST", "/api/v1/system/engines", (201,), {
            "name": "OceanBase OSGB fixture", "engine_type": "minio", "engine_origin": "general",
            "connection_info": source}).payload
        engine_id = int(engine["id"])
        record("scan", engine_id=engine_id)
        deadline = time.monotonic() + 120
        while True:
            status = operator.request("GET", f"/api/v1/system/engines/{engine_id}", (200,)).payload
            assert status["lifecycle_state"] == "active"
            if status["connection_status"] == "online":
                break
            if status["connection_status"] != "unknown" or time.monotonic() >= deadline:
                raise RuntimeError("OSGB source failed System connectivity admission")
            time.sleep(2)
        scan = manager.wait_for_meta_scan(operator, engine_id, time.monotonic() + 120)
        record("source-identity", scan=scan, scan_events=events(scan, "meta", "scan"))
        full_name = f"{BUCKET}/{KEY}"
        fingerprint = hashlib.sha256(f"{engine_id}:{full_name}".encode()).hexdigest()
        base = f"/api/v1/system/engines/{engine_id}"
        proof = operator.request("GET", f"{base}/data-items/{fingerprint}/authorization-facts", (200,)).payload
        assert proof["basis_state"] == "complete" and proof["full_name"] == full_name
        boundary = proof["boundary"]["metadata_target"]
        assert boundary["format"] == "osgb" and boundary["data_type"] == "model_3d" and boundary["layout"] == "single"
        items = f"/api/v1/meta/engines/{engine_id}/items"
        assert reader.request("GET", items, (200,)).payload == []
        grant_id = str(uuid4())
        grant = f"{base}/access_grants/{grant_id}/revoke"
        receipt = operator.request("POST", base + "/access_grants", (201,), {
            "request_id": grant_id, "catalog_path": boundary["target"], "item_fingerprint": fingerprint,
            "expected_boundary_hash": proof["boundary_hash"], "recipient_type": "user",
            "recipient_id": str(facts["principal_id"]), "action": "metadata_read", "expiry_mode": "until_revoked",
            "reason": "Isolated OSGB metadata visibility"}).payload
        assert receipt["request_id"] == grant_id and receipt["metadata_target"] == boundary
        record("generation", fingerprint=fingerprint, metadata_grant=grant_id)
        model = manager.prepare_model_fixture(reader, engine_id, BUCKET, "osgb")
        assert model.item["fingerprint"] == fingerprint
        lineage, raw = manager.generate_manager_glb(reader, model, tenant, 120)
        record("writeback", task=model.task_id, execution=model.execution_id, result_id=model.result_id,
               events=events(model.execution_id, "manager", manager.MODEL_TASK_TYPE))
        row, = query(f"""SELECT JSON_OBJECT('size',size_bytes,'ref',storage_ref,
             'operator',JSON_UNQUOTE(JSON_EXTRACT(metadata,'$.workflow_runtime.operator')),
             'runtime',JSON_UNQUOTE(JSON_EXTRACT(metadata,'$.workflow_runtime.execution_id')))
             FROM manager.model_3d_glb WHERE tenant_id={tenant} AND id={model.result_id}
             AND task_id={model.task_id} AND last_execution_id='{model.execution_id}'
             AND source_engine_id={engine_id} AND item_fingerprint='{fingerprint}'
             AND source_format='osgb' AND status='ready' AND deleted_at IS NULL""")
        assert row["operator"] == "osgb_to_glb" and row["runtime"]
        assert str(UUID(row["runtime"])) == row["runtime"]
        status = subprocess.run(["docker", "exec", runtime, "python", "-c",
                                 "import sys, urllib.request; sys.stdout.buffer.write(urllib.request.urlopen(sys.argv[1]).read())",
                                 "http://127.0.0.1:8101/api/executions/" + row["runtime"]],
                                capture_output=True, check=True, timeout=10)
        snapshot = json.loads(status.stdout)
        assert snapshot["execution_id"] == row["runtime"] and snapshot["status"] == "success"
        ref = json.loads(row["ref"])
        key = ref["object"]
        assert ref["bucket"] == "manager" and key.startswith(f"tenant_{tenant}/model3d-quick-view/{fingerprint}/")
        assert lineage["outputs"][0]["locator"] == f"addp-infra://object/manager/{key}?type=object"
        digest = (artifacts / "converter.sha256").read_text().split()[0]
        check_glb(raw, storage(infra, "get", "manager", key), row["size"], digest)
        record("cleanup", runtime=row["runtime"], operator=row["operator"], object=key, glb_bytes=len(raw),
               sha256=digest, glb=model.artifact)
    finally:
        try:
            if model:
                manager.cleanup_managed_artifact(reader, model, 60)
        finally:
            try:
                if grant:
                    revoked = operator.request("POST", grant, (200, 404), {"reason": "Model3D cleanup"})
                    assert revoked.status == 200 and revoked.payload["revoked_request_ids"] == [grant_id]
                    assert reader.request("GET", items, (200,)).payload == []
            finally:
                storage(source, "clean", BUCKET, KEY)
    storage(infra, "absent", "manager", key)
    record("complete", result="passed", cleanup=model.cleanup, object_absent=True, metadata_grant_revoked=True)
