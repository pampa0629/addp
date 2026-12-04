"""Verify pinned Standard HTTP storage and cross-tenant denial through Gateway."""
import hashlib
import json
import os
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import time
from functools import cache
from io import BytesIO
from pathlib import Path
from importlib import import_module

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
api = import_module("scripts.utils.online-api")
DOCUMENT_ROOT = "/api/v1/standard/documents"
OWNER_PERMISSIONS = {"standard.document.create", "standard.document.read", "standard.document.update", "standard.document.delete"}


def require(condition, message):
    if not condition:
        raise api.SuiteError(message)


@cache
def object_store():
    from minio import Minio
    from urllib3 import PoolManager, Timeout

    return Minio(os.environ["ADDP_ONLINE_OBJECTSTORE_ENDPOINT"],
                 access_key=os.environ["MINIO_ROOT_USER"], secret_key=os.environ["MINIO_ROOT_PASSWORD"],
                 secure=False, http_client=PoolManager(timeout=Timeout(connect=5, read=20), retries=False))


def object_bytes(bucket, key):
    response = object_store().get_object(bucket, key)
    try:
        return response.read()
    finally:
        response.close()
        response.release_conn()


def put_object(bucket, key, content):
    object_store().put_object(bucket, key, BytesIO(content), len(content))


def absent(bucket, key):
    from minio.error import S3Error

    try:
        object_store().stat_object(bucket, key)
    except S3Error as error:
        require(error.code in {"NoSuchKey", "NoSuchBucket"}, "S3 must report a missing object or bucket")
        return
    raise api.SuiteError("expected physical object to be missing")


def upload_document(client, path, version, content):
    boundary = "addp-standard-http-boundary"
    body = (
        f'--{boundary}\r\nContent-Disposition: form-data; name="version"\r\n\r\n{version}\r\n'
        f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="document.bin"\r\n'
        'Content-Type: application/octet-stream\r\n\r\n'
    ).encode() + content + f"\r\n--{boundary}--\r\n".encode()
    return client.request("POST", path, (200,), encoded_body=body,
                          content_type=f"multipart/form-data; boundary={boundary}").payload


def mysql_document_snapshot(client, mysql, container, tenant, document, revision, bucket, content):
    path = f"{DOCUMENT_ROOT}/{document}"
    revision_path = f"{path}/revisions/{revision}"
    aggregate = client.request("GET", path, (200,)).payload
    actual = client.request("GET", revision_path, (200,)).payload
    row = json.loads(mysql(container, f"""
SELECT JSON_OBJECT('tenant_id', d.tenant_id, 'document_id', d.id, 'revision_id', r.id,
    'code', d.code, 'version', d.version, 'revision_no', r.revision_no, 'status', r.status,
    'file_key', r.file_key, 'file_name', r.file_name, 'file_size', r.file_size,
    'content_sha256', r.content_sha256, 'revision_count',
    (SELECT COUNT(*) FROM standard.document_revisions WHERE document_id = d.id))
FROM standard.documents d JOIN standard.document_revisions r ON r.document_id = d.id
WHERE d.tenant_id = {tenant} AND d.id = {document} AND r.id = {revision}
  AND d.draft_revision_id = r.id;
""") or "null")
    expected = {key: actual[key] for key in ("revision_no", "status", "file_key", "file_name", "file_size", "content_sha256")}
    expected.update(tenant_id=tenant, document_id=document, revision_id=revision, code=aggregate["code"],
                    version=aggregate["version"], revision_count=1)
    require(row == expected and actual["id"] == revision and actual["document_id"] == document,
            "Gateway and MySQL do not identify the same Standard draft revision")
    key = row["file_key"]
    require(row["status"] == "draft" and row["file_name"] == "document.bin"
            and re.fullmatch(rf"tenant_{tenant}/documents/{document}/revisions/{revision}/[a-f0-9-]+\.bin", key),
            "MySQL logical reference escaped its draft revision")
    digest = hashlib.sha256(content).hexdigest()
    require(row["content_sha256"] == digest and row["file_size"] == len(content), "MySQL file facts differ from the upload")
    downloaded = client.request("GET", revision_path + "/file", (200,), raw_response=True).payload
    require(downloaded == object_bytes(bucket, key) == content, "Gateway and physical S3 bytes differ from the upload")
    stat = object_store().stat_object(bucket, key)
    require(stat.size == len(content) and stat.etag and stat.last_modified, "S3 object metadata is incomplete")
    absent("standard", key)
    return {"mysql_reference": row | {"logical_area": "standard"},
            "s3_object": {"bucket": bucket, "key": key, "bytes": stat.size, "sha256": digest,
                          "etag": stat.etag, "last_modified": stat.last_modified.isoformat()},
            "gateway_download": {"status": 200, "bytes": len(downloaded), "sha256": digest}}


def verified_standard_backup(backup, source):
    manifest = json.loads((backup / "manifest.json").read_text())
    expected = source["before"]["s3_object"]
    require(manifest["format"] == "addp-infra-mysql-rustfs-backup/v2"
            and manifest["schemas"] == ["system", "standard"] and manifest["buckets"] == [expected["bucket"]]
            and manifest["source"]["mysql"]["container"] == source["mysql_container"],
            "formal backup source or scope differs from the business snapshot")
    require(len(manifest["objects"]) == 1, "formal backup must contain only the one source document object")
    obj, = manifest["objects"]
    require(obj["file"] == "objects/0" and obj["bucket"] == expected["bucket"] and obj["key"] == expected["key"]
            and obj["size"] == expected["bytes"] and obj["sha256"] == expected["sha256"]
            and manifest["files"][obj["file"]] == {"size": obj["size"], "sha256": obj["sha256"]},
            "formal backup object differs from the source reference")
    content = (backup / obj["file"]).read_bytes()
    require(len(content) == expected["bytes"] and hashlib.sha256(content).hexdigest() == expected["sha256"],
            "backup bytes do not match the source object")
    return content, manifest


def mysql_restart(phase, facts_path, container, report_path):
    suite = os.environ["ADDP_MYSQL_ONLINE_SUITE"]
    restoring = suite == "standard-rustfs-restore"
    hosted = os.environ.get("GITHUB_ACTIONS") == "true" and os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted"
    disposable = (restoring and sys.platform == "linux" and os.getuid() != 0 and os.environ.get("DOCKER_CONTEXT") == "default"
                  and os.environ.get("ADDP_TEST_STANDARD_RESTORE_DISPOSABLE") == "1")
    require((hosted or disposable) and suite in {"standard-rustfs-restart", "full-alternative-infra", "standard-rustfs-restore"}
            and os.environ.get("ADDP_INFRA_DATABASE_PROVIDER") == "mysql"
            and os.environ.get("ADDP_INFRA_OBJECTSTORE_PROVIDER") == "rustfs"
            and re.fullmatch("[0-9a-f]{64}", container), "fixed isolated MySQL and RustFS required")
    from scripts.utils.hosted_mysql_platform import login, mysql_read

    binding = os.environ["ADDP_INFRA_OBJECTSTORE_BINDINGS"]
    require(binding.startswith("standard="), "Standard requires its explicit nondefault bucket binding")
    bucket = binding.removeprefix("standard=")
    require(bucket != "standard" and re.fullmatch(r"[a-z0-9-]+", bucket), "invalid Standard fixture bucket")
    if phase == "backup":
        require(restoring, "backup requires the recovery suite")
        report = json.loads(report_path.read_text())
        require(report["phase"] == "uploaded" and report["successful_uploads"] == 1
                and report["mysql_container"] == container, "expected one verified source upload")
        backup = Path(os.environ["ADDP_TEST_STANDARD_BACKUP_DIR"])
        _, manifest = verified_standard_backup(backup, report)
        storage = json.loads((report_path.parent / "source-storage.json").read_text())
        for name in ("mysql", "rustfs"):
            require(all(manifest["source"][name][k] == storage[name][k] for k in ("container", "image")),
                    "formal backup selected another source " + name)
        original = report["before"]["s3_object"]
        report.update(phase="backed_up", object_backup={key: original[key] for key in ("bucket", "key", "bytes", "sha256")},
                      mysql_backup=manifest["files"]["mysql.sql"], backup_format=manifest["format"],
                      source_release_members={name: {k: info[k] for k in ("index", "member", "platform")}
                                              for name, info in manifest["source"].items()})
        report_path.write_text(json.dumps(report) + "\n")
        return
    facts = json.loads(facts_path.read_text())
    tenant, principal = facts["tenant_id"], facts["standard-restart-actor"]
    require(type(tenant) is int and tenant > 1 and type(principal) is int and principal > 0, "invalid disposable actor")
    session = login("standard-restart-actor", os.environ["ADDP_TEST_MYSQL_STANDARD_PASSWORD"], principal, tenant)
    client = api.GatewayClient(os.environ["ADDP_PUBLIC_ORIGIN"], session.token, 30)
    identity = api.validate_user_identity(client, tenant, OWNER_PERMISSIONS)
    run = os.environ["ADDP_STANDARD_RUN_ID"]
    require(re.fullmatch(r"[0-9]+", run), "invalid Hosted run ID")
    content = b"MySQL RustFS Standard restart\x00\xff\n" + run.encode()
    source = {"schema_version": "addp.online-suite/v1", "suite": "standard-rustfs-restore" if restoring else "standard-rustfs-restart", "run": run,
              "product_sha": os.environ["ADDP_MYSQL_PRODUCT_COMMIT"], "harness_sha": os.environ["ADDP_STANDARD_HARNESS_SHA"],
              "owner_identity": identity, "principal_id": principal, "tenant_id": tenant, "mysql_container": container,
              "objectstore_provider": "rustfs", "bucket_binding": binding}
    if restoring:
        source["deployment_scope"] = os.environ["ADDP_DEPLOYMENT_SCOPE"]
    if phase == "seed":
        require(not report_path.exists(), "the one upload phase was already entered")
        report = source | {"phase": "create_document", "successful_uploads": 0}
        if package_sha := os.environ.get("ADDP_STANDARD_PACKAGE_MANIFEST_SHA256"):
            report["source_package_manifest_sha256"] = package_sha
    else:
        report = json.loads(report_path.read_text())
        expected_phase = "backed_up" if restoring else "uploaded"
        source_mysql = report["mysql_container"]
        require(phase == "verify" and report.get("phase") == expected_phase and report.get("successful_uploads") == 1
                and (source_mysql != container if restoring else source_mysql == container)
                and all(report.get(key) == value for key, value in source.items() if key != "mysql_container"),
                "source tenant, principal or document evidence differs")
        if restoring:
            report["target_mysql_container"] = container
            content, _ = verified_standard_backup(Path(os.environ["ADDP_TEST_STANDARD_BACKUP_DIR"]), report)
    try:
        if phase == "seed":
            doc = client.request("POST", DOCUMENT_ROOT, (201,), {
                "scope_type": "tenant_common", "code": "rustfs_restart_" + run,
                "name": "RustFS restart acceptance " + run, "doc_type": "reference",
                "effective_from": "2026-01-01T00:00:00Z",
            }).payload
            document, revision = doc["id"], doc["draft_revision"]["id"]
            require(type(document) is int and document > 0 and type(revision) is int and revision > 0, "invalid document identity")
            report.update(phase="upload", document_id=document, revision_id=revision)
            file_path = f"{DOCUMENT_ROOT}/{document}/revisions/{revision}/file"
            uploaded = upload_document(client, file_path, doc["version"], content)
            report.update(phase="observe_original", successful_uploads=1)
            before = mysql_document_snapshot(client, mysql_read, container, tenant, document, revision, bucket, content)
            require(before["mysql_reference"]["version"] == uploaded["version"], "upload version differs from MySQL")
            report.update(phase="uploaded", before=before)
        else:
            document, revision = report["document_id"], report["revision_id"]
            report["phase"] = "verify_restarted"
            after = mysql_document_snapshot(client, mysql_read, container, tenant, document, revision, bucket, content)
            report["after"] = after
            if restoring:
                before = report["before"]
                require(after["mysql_reference"] == before["mysql_reference"]
                        and after["gateway_download"] == before["gateway_download"]
                        and all(after["s3_object"][key] == before["s3_object"][key]
                                for key in ("bucket", "key", "bytes", "sha256")),
                        "restore changed the MySQL reference, object identity or downloaded bytes")
            else:
                require(after == report["before"], "restart changed the revision, MySQL reference or original S3 object")
            if started := os.environ.get("ADDP_STANDARD_RESTORE_STARTED_NS"):
                report["restore_to_verified_download_ms"] = (time.monotonic_ns() - int(started)) // 1_000_000
            report["phase"] = "delete_draft"
            path = f"{DOCUMENT_ROOT}/{document}"
            client.request("DELETE", path, (200,))
            client.request("GET", path, (404,))
            client.request("GET", f"{path}/revisions/{revision}/file", (404,))
            absent(bucket, after["s3_object"]["key"])
            remaining = mysql_read(container, f"""
SELECT (SELECT COUNT(*) FROM standard.documents WHERE tenant_id = {tenant} AND id = {document})
     + (SELECT COUNT(*) FROM standard.document_revisions WHERE document_id = {document});
""")
            require(remaining == "0", "deleted draft still has MySQL document or revision rows")
            report.update(phase="complete", cleanup={"document_http": 404, "file_http": 404,
                                                      "mysql_rows_remaining": 0, "s3_object_absent": True})
    finally:
        report_path.write_text(json.dumps(report) + "\n")


# This handoff carries one document and its original User plus a verified site backup.
TRANSFER_FILES = {"backup/manifest.json", "backup/mysql.sql", "backup/source.env", "backup/objects/0",
                  "standard-tenant.json", "password", "standard-document-restart.json", "source-storage.json",
                  "mysql-versions.txt"}


def seal_transfer(bundle, recipient_file, output):
    recipient = recipient_file.read_text().strip()
    require(re.fullmatch(r"age1[0-9a-z]+", recipient), "one native age recipient is required")
    require(not output.exists(), "handoff output exists")
    process = subprocess.Popen(["age", "--encrypt", "-r", recipient, "-o", str(output)], stdin=subprocess.PIPE)
    try:
        with tarfile.open(fileobj=process.stdin, mode="w|") as archive:
            for name in sorted(TRANSFER_FILES):
                item = bundle / name
                require(not item.is_symlink() and item.is_file(), "handoff file is missing or unsafe")
                archive.add(item, arcname=name, recursive=False)
        process.stdin.close()
        require(process.wait(timeout=120) == 0, "age encryption failed")
        output.chmod(0o600)
    finally:
        if process.poll() is None:
            process.kill()
            process.wait()
        if process.returncode:
            output.unlink(missing_ok=True)


def extract_transfer(archive, bundle):
    seen = set()
    with tarfile.open(fileobj=archive, mode="r|") as source:
        for member in source:
            require(member.name in TRANSFER_FILES and member.name not in seen and member.isfile(),
                    "unexpected archive member")
            item = bundle / member.name
            item.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
            with source.extractfile(member) as file, item.open("xb") as output:
                shutil.copyfileobj(file, output)
            seen.add(member.name)
    require(seen == TRANSFER_FILES, "handoff archive is incomplete")


def open_transfer(ciphertext, identity, expected_sha, bundle):
    require(re.fullmatch(r"[a-f0-9]{64}", expected_sha), "invalid expected ciphertext SHA-256")
    identity_stat = identity.lstat()
    require(stat.S_ISREG(identity_stat.st_mode) and identity_stat.st_uid == os.getuid()
            and not identity_stat.st_mode & 0o077, "age identity must be a private file owned by the operator")
    with ciphertext.open("rb") as stream:
        require(hashlib.file_digest(stream, "sha256").hexdigest() == expected_sha, "ciphertext SHA-256 differs")
        stream.seek(0)
        process = subprocess.Popen(["age", "--decrypt", "-i", str(identity)], stdin=stream, stdout=subprocess.PIPE)
        try:
            bundle.mkdir(mode=0o700)
            extract_transfer(process.stdout, bundle)
            require(process.wait(timeout=120) == 0, "age decryption failed")
        finally:
            if process.poll() is None:
                process.kill()
                process.wait()


def main():
    tenant = int(os.environ["ADDP_ONLINE_TEST_TENANT_ID"])
    foreign_tenant = int(os.environ["ADDP_ONLINE_STANDARD_FOREIGN_TENANT_ID"])
    require(tenant != foreign_tenant and min(tenant, foreign_tenant) > 1, "distinct nondefault tenants required")
    client = api.GatewayClient(os.environ["GATEWAY_URL"], os.environ["ADDP_ONLINE_TEST_USER_ACCESS_TOKEN"], 30)
    foreign = api.GatewayClient(os.environ["GATEWAY_URL"], os.environ["ADDP_ONLINE_STANDARD_FOREIGN_TOKEN"], 30)
    owner_identity = api.validate_user_identity(client, tenant, OWNER_PERMISSIONS)
    foreign_identity = api.validate_user_identity(foreign, foreign_tenant, {"standard.document.read"})
    # The foreign reader must reach the same route with its own read permission.
    foreign.request("GET", "/api/v1/standard/documents", (200,))
    root = DOCUMENT_ROOT
    doc = client.request("POST", root, (201,), {
        "scope_type": "tenant_common", "code": "http_storage_acceptance",
        "name": "HTTP storage acceptance", "doc_type": "reference",
        "effective_from": "2026-01-01T00:00:00Z",
    }).payload
    document_id, revision_id = doc["id"], doc["draft_revision"]["id"]
    path = f"{root}/{document_id}"
    file_path = f"{path}/revisions/{revision_id}/file"
    bucket = "standard-http-documents"
    report = {"suite": "standard-document-storage", "product_sha": os.environ["STANDARD_HTTP_SOURCE_COMMIT"],
              "harness_sha": os.environ["GITHUB_SHA"], "document_id": document_id, "revision_id": revision_id,
              "objectstore_provider": os.environ["ADDP_INFRA_OBJECTSTORE_PROVIDER"],
              "physical_bucket": bucket, "owner_identity": owner_identity, "foreign_identity": foreign_identity,
              "observations": []}
    try:
        version = doc["version"]
        prior_key = None
        for content in (b"first\x00document\xff", b"replacement\x00document\xfe"):
            uploaded = upload_document(client, file_path, version, content)
            version = uploaded["version"]
            revision = client.request("GET", f"{path}/revisions/{revision_id}", (200,)).payload
            key = revision["file_key"]
            digest = hashlib.sha256(content).hexdigest()
            require(revision["content_sha256"] == digest and int(revision["file_size"]) == len(content),
                    "revision metadata does not match uploaded bytes")
            require(client.request("GET", file_path, (200,), raw_response=True).payload == content,
                    "Gateway download bytes differ")
            require(object_bytes(bucket, key) == content, "physical bucket bytes differ")
            absent("standard", key)
            if prior_key:
                require(key != prior_key, "replacement reused key")
                absent(bucket, prior_key)
            report["observations"].append({"key": key, "sha256": digest, "bytes": len(content), "version": version})
            prior_key = key
        denied = foreign.request("GET", file_path, (404,))
        foreign.request("GET", f"{path}/revisions/{revision_id}", (404,))
        require(denied.status == 404, "cross-tenant file read was not refused")
        report["cross_tenant_http_status"] = denied.status
    finally:
        client.request("DELETE", path, (200,))
        client.request("GET", path, (404,))
    absent(bucket, prior_key)
    report["cleanup"] = "passed"
    report["schema_version"] = "addp.online-suite/v1"
    print(json.dumps(report))


if __name__ == "__main__":
    if len(sys.argv) == 5 and sys.argv[1] in {"seed", "verify", "backup"}:
        mysql_restart(sys.argv[1], Path(sys.argv[2]), sys.argv[3], Path(sys.argv[4]))
    elif len(sys.argv) == 5 and sys.argv[1] == "seal-transfer":
        os.umask(0o077)
        seal_transfer(*map(Path, sys.argv[2:]))
    elif len(sys.argv) == 6 and sys.argv[1] == "open-transfer":
        os.umask(0o077)
        open_transfer(Path(sys.argv[2]), Path(sys.argv[3]), sys.argv[4], Path(sys.argv[5]))
    elif len(sys.argv) == 1:
        main()
    else:
        raise SystemExit("usage: standard-document-storage-online.py [seed|verify|backup TENANT_FACTS MYSQL_CONTAINER REPORT]")
