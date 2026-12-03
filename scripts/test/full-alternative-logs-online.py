"""Verify a Gateway request through System's log API and physical Loki storage in one full release."""
from datetime import datetime, timedelta, timezone
import hashlib
from importlib import import_module
import json
import os
from pathlib import Path
import re
import runpy
import subprocess
import sys
import time
from urllib.parse import urlencode
from urllib.request import Request, urlopen
from uuid import UUID

ROOT = Path(__file__).resolve().parents[2]
CONTEXT = "/api/v1/system/auth/context"
CHUNK = re.compile(r"fake/[0-9a-f]+/([0-9a-f]+):([0-9a-f]+):[0-9a-f]+")


def chunk_interval(key):
    match = CHUNK.fullmatch(key)
    if match:
        start, end = (int(field, 16) for field in match.groups())
        if start <= end:
            return start, end
    return None


def completed_event(entries, instance, request_id, node):
    for entry in entries:
        if entry.get("node_name") != node:
            continue
        if (entry["module_name"], entry["role"], entry["instance_id"], entry.get("request_id")) != (
                "system", "backend", instance, request_id):
            continue
        message = json.loads(entry["message"])
        if (message.get("msg"), message.get("method"), message.get("route"), message.get("status"),
            message.get("request_id")) == ("http.request.completed", "GET", CONTEXT, 200, request_id):
            return {key: entry[key] for key in ("entry_id", "timestamp", "module_name", "instance_id", "role", "node_name", "request_id")}


def system_source_receipt(page, node):
    observation = page.get("observation")
    if observation is None:
        return None
    assert observation["node"] == node, "System returned another observer's receipt"
    if not observation.get("received_at"):
        return None
    received = datetime.fromisoformat(observation["received_at"].replace("Z", "+00:00"))
    if datetime.now(timezone.utc) - received > timedelta(seconds=120):
        return None
    return {key: observation[key] for key in ("node", "sampled_at", "received_at", "complete")}


def log_reader(work, phase, bootstrap):
    admin_file = work / "upgrade-log-reader.json"
    if phase == "upgraded":
        return json.loads(admin_file.read_text())
    admin = bootstrap(work, return_system_admin=True)
    if phase == "source":
        with open(admin_file, "x", opener=lambda path, flags: os.open(path, flags, 0o600)) as stream:
            json.dump(admin, stream)
    return admin


def verify_upgrade(source_runtime, target_runtime, old, new, recovered):
    assert source_runtime["release_commit"] != target_runtime["release_commit"], "source and target releases match"
    assert source_runtime["system_image"] != target_runtime["system_image"], "System image did not change"
    assert source_runtime["central_logs"]["node"] == target_runtime["central_logs"]["node"]
    assert source_runtime["provider_images"] == target_runtime["provider_images"], "provider images changed"
    assert source_runtime["persistent_volumes"] == target_runtime["persistent_volumes"], "provider storage was replaced"
    assert old["reader_principal_id"] == new["reader_principal_id"], "reader changed during upgrade"
    assert old["request"]["request_id"] != new["request"]["request_id"], "upgrade reused the source request"
    assert old["event"]["instance_id"] != new["event"]["instance_id"], "System instance did not change"
    assert recovered == old["event"], "historical entry differs from the source event"


def verify(work, artifacts, origin, endpoint, proxy, phase="install"):
    from minio import Minio

    assert re.fullmatch(r"127\.0\.0\.1:[1-9][0-9]*", endpoint)
    assert origin == "http://127.0.0.1:18080" and re.fullmatch(r"[0-9a-f]{64}", proxy)
    instance = json.loads((artifacts / "system-log-receiver.json").read_text())["instance_id"]
    runtime = json.loads((artifacts / "runtime.json").read_text())["central_logs"]
    bucket = runtime["bucket"]
    assert runtime["s3_endpoint"] == "http://rustfs:9000" and bucket
    assert runtime["s3_principal"] == os.environ["LOKI_S3_ACCESS_KEY"]
    s3 = Minio(endpoint, access_key=os.environ["LOKI_S3_ACCESS_KEY"], secret_key=os.environ["LOKI_S3_SECRET_KEY"],
               region="us-east-1", secure=False)
    bootstrap = runpy.run_path(str(ROOT / "system/backend/cmd/iam-bootstrap/testdata/mysql_cli.py"))
    admin = log_reader(work, phase, bootstrap["main"])
    identity = import_module("scripts.test.platform-node-metrics-online")
    keys = ("LOG_READER_USERNAME", "LOG_READER_PASSWORD", "LOG_READER_TOTP")
    os.environ.update(zip(keys, admin))
    try:
        client = identity.login(origin, "LOG_READER")
    finally:
        for key in keys:
            del os.environ[key]

    def chunks():
        return {item.object_name: item.size for item in s3.list_objects(bucket, prefix="fake/", recursive=True)
                if item.size > 0 and chunk_interval(item.object_name)}

    baseline = chunks()
    start = datetime.now(timezone.utc) - timedelta(seconds=2)
    request = Request(origin + CONTEXT, headers={"Authorization": "Bearer " + client.token})
    with urlopen(request, timeout=10) as response:
        assert response.status == 200
        request_ids = {value.strip() for header in response.headers.get_all("X-Request-ID", [])
                       for value in header.split(",")}
        assert len(request_ids) == 1, "Gateway returned ambiguous request identity"
        request_id, = request_ids
        assert str(UUID(request_id)) == request_id
        actor = json.load(response)
    assert actor["context"] == {"type": "platform"} and actor["principal"]["type"] == "user"
    assert actor["authentication"]["assurance_level"] in {"aal2", "aal3"}
    assert {a["role_key"] for a in actor["authorization"]["role_assignments"]} == {"platform.system_administrator"}
    assert "platform.module_log.read" in identity.permissions(actor)
    def read_event(selected_instance, selected_request, since, until):
        route = f"/api/v1/system/platform/modules/system/instances/{selected_instance}/logs"
        params = urlencode({"from": since.isoformat(), "to": until.isoformat(), "keyword": selected_request})
        result = client.request("GET", route + "?" + params, (200,)).payload
        return completed_event(result["entries"], selected_instance, selected_request, runtime["node"])

    deadline = time.monotonic() + 120
    while True:
        event = read_event(instance, request_id, start, datetime.now(timezone.utc))
        if event:
            break
        assert time.monotonic() < deadline, "System log API did not return the matching completed Gateway request"
        time.sleep(2)
    report = {"request": {"method": "GET", "path": CONTEXT, "status": 200, "request_id": request_id},
              "reader_principal_id": actor["principal"]["id"], "reader_role": "platform.system_administrator", "permission": "platform.module_log.read",
              "event": event, "query_status": 200}
    output = artifacts / "central-logs.json"
    output.write_text(json.dumps(report, indent=2) + "\n")

    if phase == "upgraded":
        source = json.loads((artifacts.parent / "central-logs.json").read_text())
        old = source["event"]
        stamp = datetime.fromisoformat(old["timestamp"].replace("Z", "+00:00"))
        recovered = read_event(old["instance_id"], old["request_id"], stamp - timedelta(seconds=1), stamp + timedelta(seconds=1))
        verify_upgrade(json.loads((artifacts.parent / "runtime.json").read_text()),
                       json.loads((artifacts / "runtime.json").read_text()), source, report, recovered)
        report["historical_event"] = recovered
        report["historical_query_status"] = 200
        output.write_text(json.dumps(report, indent=2) + "\n")

    # Flush only the ingester reached on this runner's private log network.
    subprocess.run(["docker", "exec", proxy, "wget", "-q", "-O", "/dev/null", "--post-data=",
                    "http://loki:3100/flush"], check=True, timeout=60)
    stamp = datetime.fromisoformat(event["timestamp"].replace("Z", "+00:00"))
    stamp_ms = int(stamp.timestamp()) * 1000 + stamp.microsecond // 1000
    deadline = time.monotonic() + 90
    while True:
        current = chunks()
        keys = [key for key in sorted(current.keys() - baseline.keys())
                if chunk_interval(key)[0] <= stamp_ms <= chunk_interval(key)[1]]
        if keys:
            break
        assert time.monotonic() < deadline, "no new nonempty v13 chunk spanning the event timestamp in the Loki bucket"
        time.sleep(2)
    key = keys[0]
    obj = s3.get_object(bucket, key)
    try:
        digest = hashlib.sha256()
        count = 0
        for block in obj.stream(65536):
            digest.update(block)
            count += len(block)
    finally:
        obj.close()
        obj.release_conn()
    assert count == current[key] and count > 0
    report["physical_chunk"] = {"bucket": bucket, "key": key, "bytes": count, "sha256": digest.hexdigest(),
                                "interval_ms": chunk_interval(key), "entry_decoded_from_chunk": False}
    output.write_text(json.dumps(report, indent=2) + "\n")

    # Allow the regular observer's 30-second sampling cycle to reach Monitor.
    deadline = time.monotonic() + 120
    while True:
        summary = client.request("GET", "/api/v1/monitor/platform/log-pipeline", (200,)).payload
        assert summary["configured"] and summary["deployment_state"] == "enabled"
        row = summary.get("node") or {}
        observation = row.get("observation") or {}
        if (row.get("received_at") and row["node"] == runtime["node"]
                and observation["node"] == runtime["node"] and observation["sequence"] > 0):
            break
        assert time.monotonic() < deadline, "Monitor has no accepted observation from this deployment's log observer"
        time.sleep(2)
    report["observer"] = {key: observation[key] for key in ("node", "boot_id", "sequence", "sampled_at")}
    report["observer"]["received_at"] = row["received_at"]
    output.write_text(json.dumps(report, indent=2) + "\n")

    source_query = urlencode({"node_name": runtime["node"], "page_size": 1})
    deadline = time.monotonic() + 120
    while True:
        page = client.request("GET", "/api/v1/system/platform/module-log-sources?" + source_query, (200,)).payload
        receipt = system_source_receipt(page, runtime["node"])
        if receipt:
            break
        assert time.monotonic() < deadline, "System has no fresh source receipt from this deployment's log observer"
        time.sleep(2)
    report["system_source_observation"] = dict(receipt, discovery_state=page["discovery_state"])
    output.write_text(json.dumps(report, indent=2) + "\n")


if __name__ == "__main__":
    verify(Path(sys.argv[1]), Path(sys.argv[2]), *sys.argv[3:])
