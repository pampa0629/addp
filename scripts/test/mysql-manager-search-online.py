"""Verify current Gateway search authorization on an isolated platform."""
import base64
import hashlib
from importlib import import_module
import json
import os
from pathlib import Path
import re
import runpy
import shutil
import socket
import subprocess
import sys
import time
from types import SimpleNamespace
from urllib.error import HTTPError
from urllib.parse import quote, urlencode
from urllib.request import Request, urlopen
from uuid import UUID, uuid4


TABLES = ("hostedcursor_orders", "hostedcursor_shipments")
WITHDRAWN_TABLE = "hostedcursor_shipments"
OPERATOR_ROLES = {
    "tenant.data_steward",
    "tenant.engine_lifecycle_operator",
    "tenant.engine_access_delegation_administrator",
}
ELASTICSEARCH_BASE_INDEX_PRIVILEGES = ("read", "write", "create_index", "view_index_metadata")
ELASTICSEARCH_INDEX_PRIVILEGES = ELASTICSEARCH_BASE_INDEX_PRIVILEGES + ("monitor",)
SEARCH_INDEX_ENV = {"manager": "MANAGER_SEARCH_CONTENT_INDEX", "catalog": "CATALOG_SEARCH_INDEX", "asset": "ASSET_SEARCH_INDEX"}


def elasticsearch_request(method, path, username, password, body=None, expected=200):
    endpoint = os.environ["ADDP_MYSQL_SEARCH_FIXTURE_HTTP"]
    credential = base64.b64encode(f"{username}:{password}".encode()).decode()
    request = Request(endpoint + path, method=method, data=json.dumps(body).encode() if body is not None else None,
                      headers={"Authorization": f"Basic {credential}", "Content-Type": "application/json"})
    try:
        response = urlopen(request, timeout=10)
    except HTTPError as error:
        response = error
    with response:
        assert response.code == expected, f"Elasticsearch fixture {method} {path}: HTTP {response.code}, expected {expected}"
        raw = response.read()
    return json.loads(raw) if raw else None


def prepare_elasticsearch(work, artifacts, owner="manager"):
    index = os.environ[SEARCH_INDEX_ENV[owner]]
    user = os.environ[f"ADDP_ELASTICSEARCH_{owner.upper()}_USER"]
    password = os.environ[f"ADDP_ELASTICSEARCH_{owner.upper()}_PASSWORD"]
    fixture_password = (work / "elasticsearch.env").read_text().strip().removeprefix("ELASTICSEARCH_PASSWORD=")
    role = "addp_hosted_" + owner
    privileges = ELASTICSEARCH_INDEX_PRIVILEGES if owner == "manager" else ELASTICSEARCH_BASE_INDEX_PRIVILEGES
    other_indexes = ["unrelated_hosted_content_documents"]
    if os.environ.get("ADDP_MYSQL_ONLINE_SUITE") in {"full-elasticsearch-release", "full-alternative-infra", "standard-rustfs-restore"}:
        other_indexes.extend(os.environ[variable] for peer, variable in SEARCH_INDEX_ENV.items() if peer != owner)
    elif os.environ.get("ADDP_MYSQL_SEARCH_OWNER") == "asset":
        other_indexes = [os.environ[SEARCH_INDEX_ENV["catalog" if owner == "asset" else "asset"]]]
    assert user != "elastic" and index not in other_indexes
    assert elasticsearch_request("PUT", f"/_security/role/{role}", "elastic", fixture_password, {
        "cluster": [], "indices": [{"names": [index], "privileges": privileges}],
    })["role"]["created"]
    assert elasticsearch_request("PUT", f"/_security/user/{quote(user, safe='')}", "elastic", fixture_password, {
        "password": password, "roles": [role],
    })["created"]
    elasticsearch_request("HEAD", "/" + quote(index, safe=""), "elastic", fixture_password, expected=404)
    identity = elasticsearch_request("GET", "/_security/_authenticate", user, password)
    assert identity["username"] == user and identity["roles"] == [role]
    cluster_privileges = ("manage_security", "manage", "monitor")
    result = elasticsearch_request("POST", "/_security/user/_has_privileges", user, password, {
        "cluster": cluster_privileges,
        "index": [{"names": [index, *other_indexes], "privileges": privileges}],
    })
    assert result["cluster"] == dict.fromkeys(cluster_privileges, False)
    assert result["index"] == {
        index: dict.fromkeys(privileges, True),
        **{other: dict.fromkeys(privileges, False) for other in other_indexes},
    }
    evidence = dict(index=index, role=role, index_privileges=privileges,
                    cluster_privileges_denied=cluster_privileges, other_index_privileges_denied=True,
                    index_absent_before_release=True, denied_indexes=other_indexes)
    (artifacts / f"{owner}-elasticsearch-role.json").write_text(json.dumps(evidence, indent=2) + "\n")


def manager_elasticsearch_index(index):
    result = elasticsearch_request("GET", "/" + quote(index, safe="") + "/_mapping",
                                   os.environ["ADDP_ELASTICSEARCH_MANAGER_USER"],
                                   os.environ["ADDP_ELASTICSEARCH_MANAGER_PASSWORD"])
    assert result.keys() == {index}, "Manager Elasticsearch mapping must resolve to the configured index"
    metadata = result[index]["mappings"]["_meta"]
    assert metadata == {"owner": "manager", "schema": "content-v1"}
    return metadata


def verify_full_search_indexes(destination):
    indexes = {}
    for owner, variable in SEARCH_INDEX_ENV.items():
        index = os.environ[variable]
        prefix = f"ADDP_ELASTICSEARCH_{owner.upper()}"
        user = os.environ[prefix + "_USER"]
        result = elasticsearch_request("GET", f"/{quote(index, safe='')}/_settings/index.uuid?flat_settings=true",
                                       user, os.environ[prefix + "_PASSWORD"])
        assert result.keys() == {index}, f"{owner} did not resolve the configured Elasticsearch index"
        identifier = result[index]["settings"]["index.uuid"]
        assert identifier, f"{owner} index UUID is empty"
        indexes[owner] = {"index": index, "uuid": identifier, "runtime_identity": user}
    for field in ("index", "uuid", "runtime_identity"):
        assert len({row[field] for row in indexes.values()}) == len(indexes), field
    destination.write_text(json.dumps(indexes, indent=2) + "\n")


def keyword_hits(page, documents, engine_id):
    ids = []
    for hit in page["results"]:
        document = hit["document_id"]
        assert document in documents and document not in ids, "unexpected or duplicate search document"
        assert hit["engine_id"] == engine_id and hit["data_item_type"] == "table"
        assert hit["full_name"] == f"public.{documents[document]}" and hit["match_methods"] == ["keyword"]
        ids.append(document)
    return ids


def verify_keyword_cursor(search, documents, engine_id, revoke, record):
    assert sorted(documents.values()) == sorted(TABLES), "search fixtures must expose two distinct exact documents"
    first_page = search(1)
    first = keyword_hits(first_page, documents, engine_id)
    cursor = first_page.get("next_cursor")
    assert first_page["page_size"] == 1 and len(first) == 1 and cursor and not first_page["exhausted"]
    second_page = search(1, cursor)
    second = keyword_hits(second_page, documents, engine_id)
    assert second_page["page_size"] == 1 and len(second) == 1 and set(first + second) == documents.keys()
    record(first_page=first, second_page=second, cursor_verified=True, page_size=1,
           paged_tables=[documents[doc] for doc in first + second])

    # Each provider must withdraw the same logical document even if its ranking differs.
    withdrawn, = (document for document, table in documents.items() if table == WITHDRAWN_TABLE)
    retained, = documents.keys() - {withdrawn}
    revoke(withdrawn)
    record(revoked_document=withdrawn, revoked_table=documents[withdrawn], revoke_http_status=200)
    old = search(1, cursor, expected=409)
    assert old["error_code"] == "search_context_changed" and "data" not in old
    record(old_cursor_http_status=409, old_cursor_error_code=old["error_code"])
    fresh = search(4)
    assert keyword_hits(fresh, documents, engine_id) == [retained] and fresh["exhausted"] and not fresh.get("next_cursor")
    record(fresh_search_http_status=200, fresh_documents=[retained], fresh_tables=[documents[retained]])


def verify_search_cutover(work, reader, operator, search, scan, documents, engine_id, revoke, record):
    from scripts.utils.hosted_mysql_platform import mysql_read, owned_container

    index = os.environ["MANAGER_SEARCH_CONTENT_INDEX"]
    mysql = os.environ["ADDP_MANAGER_MAINTENANCE_MYSQL"]
    cache = os.environ["ADDP_MYSQL_CUTOVER_CACHE"]
    network = os.environ["ADDP_MYSQL_FIXTURE_NETWORK"]
    fixtures = os.environ["ADDP_MYSQL_FIXTURE_PROJECT"]
    project = os.environ["ADDP_DEPLOYMENT_PROJECT"]
    source_http = os.environ["ADDP_MYSQL_SEARCH_FIXTURE_HTTP"]
    assert (os.environ.get("GITHUB_ACTIONS"), os.environ.get("RUNNER_ENVIRONMENT"), os.environ.get("GITHUB_EVENT_NAME")) == (
        "true", "github-hosted", "workflow_dispatch"), "search cutover requires the isolated Hosted workflow"
    assert re.fullmatch(r"addp-mysql-platform-[0-9]+-[0-9]+", project) and fixtures == project + "-infra"
    assert network == project and Path.cwd().resolve() == (Path(os.environ["RUNNER_TEMP"]) / "mysql-search-product").resolve()
    assert re.fullmatch(r"[a-z0-9_-]+", index) and set(documents.values()) == set(TABLES)
    assert all(re.fullmatch(r"[a-f0-9]{64}", document) for document in documents)
    owned_container(mysql, fixtures, "mysql", network)
    checkpoint = owned_container(cache, fixtures, "redis", network)
    source_ready_at = checkpoint["State"]["StartedAt"]
    source_secret = os.environ["MEILISEARCH_MASTER_KEY"]

    def meili(path):
        with urlopen(Request(source_http + path, headers={"Authorization": "Bearer " + source_secret}), timeout=10) as response:
            return json.load(response)

    def ordinals():
        output = mysql_read(mysql, "SELECT document_id,search_ordinal FROM manager.search_document_ordinals "
                            f"WHERE index_name='{index}' ORDER BY document_id")
        return {doc: int(ordinal) for doc, ordinal in (row.split("\t") for row in output.splitlines())}

    def outlet():
        output = mysql_read(mysql, "SELECT JSON_OBJECT('epoch',epoch,'endpoint',endpoint_id,'isolated',isolated,"
                            "'hold',cleanup_hold_id,'high_water',next_search_ordinal) "
                            f"FROM manager.content_index_outlets WHERE index_name='{index}'")
        return json.loads(output)

    def ledger():
        output = mysql_read(mysql, "SELECT JSON_OBJECT('id',id,'endpoint',endpoint_id,'status',status,'kind',kind,"
                            "'documents',document_ids,'uid',task_uid,'at',task_enqueued_at,'correlation',task_correlation) "
                            f"FROM manager.content_index_deliveries WHERE index_name='{index}' ORDER BY id")
        return {row["id"]: row for row in map(json.loads, output.splitlines())}

    def closed_public_origin():
        with socket.socket() as probe:
            probe.settimeout(1)
            assert probe.connect_ex(("127.0.0.1", 18080)) != 0, "the original business ingress is still listening"

    def application_container(service):
        identity = subprocess.check_output(["docker", "ps", "-q", "--no-trunc", "--filter",
                                            f"label=com.docker.compose.project={project}", "--filter",
                                            f"label=com.docker.compose.service={service}"], text=True, timeout=10).strip()
        return owned_container(identity, project, service, network)

    assigned = ordinals()
    assert assigned.keys() == documents.keys() and set(assigned.values()) == {1, 2}
    source_docs = {doc: meili(f"/indexes/{index}/documents/{doc}") for doc in documents}
    assert all(row["document_id"] == doc and row["search_ordinal"] == assigned[doc]
               for doc, row in source_docs.items())
    before = outlet()
    assert before["isolated"] == 0 and before["hold"] == "" and before["high_water"] == 2
    deadline = time.monotonic() + 35
    while True:
        previous_rows = ledger()
        if previous_rows and all(row["status"] in {"succeeded", "failed", "canceled"} for row in previous_rows.values()):
            break
        assert time.monotonic() < deadline, "source still has unresolved delivery operations"
        time.sleep(1)
    assert any(row["kind"] == "write" and row["status"] == "succeeded" for row in previous_rows.values())
    for row in previous_rows.values():
        assert row["status"] in {"succeeded", "failed", "canceled"} and row["endpoint"] == before["endpoint"]
        assert row["uid"] is not None and row["at"]
        assert meili(f'/tasks/{row["uid"]}')["status"] == row["status"]
    source_manager = application_container("manager-backend")
    before_runtime = {value.split("=", 1)[0]: value.split("=", 1)[1] for value in source_manager["Config"]["Env"]}
    assert before_runtime.get("ADDP_INFRA_SEARCH_PROVIDER", "meilisearch") == "meilisearch"
    record(cutover_stage="source_drained", source_epoch=before["epoch"], source_endpoint=before["endpoint"],
           source_ordinals=assigned, original_delivery_ids=sorted(previous_rows))
    first = search(1)
    cursor = first["next_cursor"]
    assert cursor and len(keyword_hits(first, documents, engine_id)) == 1
    assert set(keyword_hits(first, documents, engine_id) + keyword_hits(search(1, cursor), documents, engine_id)) == documents.keys()
    # Take a fresh cursor after the source checks and retain it only in memory.
    started = time.monotonic()
    cursor = search(1)["next_cursor"]
    assert cursor
    subprocess.run(["bash", "scripts/prod/stop.sh"], check=True, timeout=90)
    closed_public_origin()
    record(cutover_stage="source_ingress_closed")
    account = (work / "search-deployment-account").read_text().splitlines()
    assert len(account) == 2 and all(account)
    maintenance_origin = "http://127.0.0.1:18081"
    shutil.copyfile(work / "search-cutover-target.env", ".env")
    env = dict(os.environ, ADDP_INFRA_SEARCH_PROVIDER="elasticsearch",
               ADDP_DATABASE_DEPLOY_USER=account[0], ADDP_DATABASE_DEPLOY_PASSWORD=account[1])
    # Reuse the prebuilt immutable release without rebuilding during the cursor window.
    subprocess.run(["bash", "scripts/prod/deploy.sh", os.environ["ADDP_MYSQL_PRODUCT_COMMIT"]],
                   input="2\n", env=env, text=True, check=True, timeout=200)
    expected_manifest = Path((work / "search-cutover-es-manifest").read_text().strip())
    assert Path("dist/compose-release/manifest.json").resolve() == expected_manifest.resolve()
    manifest = json.loads(expected_manifest.read_text())
    assert manifest["source_commit"] == os.environ["ADDP_MYSQL_PRODUCT_COMMIT"]
    assert manifest["selection"]["ADDP_INFRA_SEARCH_PROVIDER"] == "elasticsearch"
    closed_public_origin()
    manager = application_container("manager-backend")
    assert manager["Id"] != source_manager["Id"] and manager["State"]["Health"]["Status"] == "healthy"
    nginx = application_container("nginx")
    assert nginx["HostConfig"]["PortBindings"] == {"80/tcp": [{"HostIp": "127.0.0.1", "HostPort": "18081"}]}
    settings = dict(value.split("=", 1) for value in manager["Config"]["Env"])
    assert settings["ADDP_INFRA_SEARCH_PROVIDER"] == "elasticsearch" and settings["MANAGER_SEARCH_CONTENT_INDEX"] == index
    assert not settings.get("MEILISEARCH_URL") and not settings.get("MEILISEARCH_MASTER_KEY")
    assert not any(key.startswith("ADDP_DATABASE_DEPLOY_") for key in settings)
    after = outlet()
    assert after["epoch"] != before["epoch"] and after["endpoint"] != before["endpoint"] and after["high_water"] == 2
    rebound_rows = ledger()
    assert all(rebound_rows.get(id_) == row for id_, row in previous_rows.items())

    os.environ["ADDP_MYSQL_SEARCH_FIXTURE_HTTP"] = os.environ["ADDP_MYSQL_CUTOVER_ES_HTTP"]
    user = os.environ["ADDP_ELASTICSEARCH_MANAGER_USER"]
    secret = os.environ["ADDP_ELASTICSEARCH_MANAGER_PASSWORD"]
    path = "/" + quote(index, safe="")
    mapping = manager_elasticsearch_index(index)
    assert mapping == {"owner": "manager", "schema": "content-v1"}

    def native_documents():
        page = elasticsearch_request("POST", path + "/_search?allow_partial_search_results=false", user, secret,
                                     {"track_total_hits": True, "size": 3, "query": {"exists": {"field": "document_id"}}})
        hits = page["hits"]["hits"]
        assert not page["timed_out"] and page["_shards"]["failed"] == 0 and page["hits"]["total"] == {"value": len(hits), "relation": "eq"}
        return {row["_id"]: row["_source"] for row in hits}

    assert native_documents() == {}, "target already held business documents"
    record(cutover_stage="target_empty", target_epoch=after["epoch"], target_endpoint=after["endpoint"], target_initial_documents=0)
    for actor in (reader, operator):
        actor.base_url = maintenance_origin
    assert owned_container(cache, fixtures, "redis", network)["State"]["StartedAt"] == source_ready_at
    assert time.monotonic() - started < 300, "the old cursor could have expired during cutover"
    stale = search(1, cursor, expected=409)
    assert stale["error_code"] == "search_context_changed" and "data" not in stale
    record(old_cursor_status=409, cursor_age_s=round(time.monotonic() - started, 2))
    recovery_execution = scan(False)
    deadline = time.monotonic() + 35
    while True:
        new_rows = ledger()
        target_writes = [row for id_, row in new_rows.items() if id_ not in previous_rows and row["kind"] == "write"]
        assert all(row["status"] not in {"failed", "canceled"} for row in target_writes), "Meta replay delivery failed"
        if (target_writes and all(row["status"] == "succeeded" for row in target_writes)
                and native_documents().keys() == documents.keys()):
            break
        assert time.monotonic() < deadline, "Meta did not complete delivery of both original documents"
        time.sleep(1)
    assert all(new_rows.get(id_) == row for id_, row in previous_rows.items())
    assert {doc for row in target_writes for doc in row["documents"]} == documents.keys()
    assert all(row["endpoint"] == after["endpoint"] and row["uid"] is not None
               and row["at"] and row["correlation"] == row["id"] for row in target_writes)

    def receipt_path(delivery):
        return path + "/_doc/" + quote("addp:delivery:" + delivery, safe="") + "?routing=addp-manager-deliveries"

    for id_ in previous_rows:
        elasticsearch_request("GET", receipt_path(id_), user, secret, expected=404)
    for row in target_writes:
        proof = elasticsearch_request("GET", receipt_path(row["id"]), user, secret)
        native = proof["_source"]["addp_receipt"]
        binding = {"operation": row["id"], "tenant": source_docs[row["documents"][0]]["tenant_id"],
                   "epoch": after["epoch"], "index": index, "kind": "write", "members": sorted(row["documents"])}
        digest = hashlib.sha256(json.dumps(binding, separators=(",", ":")).encode()).hexdigest()
        assert proof["found"] and proof["_seq_no"] == row["uid"] and native["created"] == row["at"] and native["digest"] == digest
    record(cutover_stage="producer_replayed", meta_replay_execution_id=recovery_execution,
           target_delivery_ids=sorted(row["id"] for row in target_writes))

    operation = str(uuid4())
    app = ["docker", "compose", "--env-file", ".env", "-f", "scripts/prod/system-meta-gateway.yml",
           "-f", "scripts/prod/platform-elasticsearch.yml", "-f", "dist/compose-release/platform-images.yml",
           "--profile", "module-manager"]
    result = subprocess.run([*app, "run", "--rm", "--no-deps", "-T", "--pull", "never", "--entrypoint", "/app/server",
                             "-e", "ADDP_DATABASE_DEPLOY_USER", "-e", "ADDP_DATABASE_DEPLOY_PASSWORD",
                             "manager-backend", "maintain-search", "rebuild", operation],
                            env=env, capture_output=True, text=True, timeout=60)
    assert result.returncode == 0, f"Manager Elasticsearch rebuild exited {result.returncode}"
    assert f"Manager index maintenance {operation} completed" in result.stdout + result.stderr
    assert mysql_read(mysql, "SELECT action,phase,document_count FROM manager.search_maintenance "
                      f"WHERE id='{operation}' AND index_name='{index}'") == "rebuild\tdone\t2"
    rebuilt = native_documents()
    assert rebuilt.keys() == documents.keys() and ordinals() == assigned and outlet()["high_water"] == 2
    assert all(row["document_id"] == doc and row["search_ordinal"] == assigned[doc] for doc, row in rebuilt.items())
    assert set(keyword_hits(search(4), documents, engine_id)) == documents.keys()
    withdrawn, = (doc for doc, table in documents.items() if table == WITHDRAWN_TABLE)
    retained, = documents.keys() - {withdrawn}
    revoke(withdrawn)
    assert keyword_hits(search(4), documents, engine_id) == [retained]
    assert {doc: meili(f"/indexes/{index}/documents/{doc}") for doc in documents} == source_docs
    closed_public_origin()
    record(cutover_stage="verified", result="passed", target_ordinals=assigned, rebuild_uuid=operation,
           rebuilt_documents=2,
           post_revoke_visible=[retained], old_native_receipts_preserved=True, original_business_ingress_closed=True)


def verify_search_maintenance(work, search, documents, engine_id, revoke, record):
    from scripts.utils.hosted_mysql_platform import mysql_read, owned_container

    provider = os.environ["ADDP_INFRA_SEARCH_PROVIDER"]
    index = os.environ["MANAGER_SEARCH_CONTENT_INDEX"]
    assert re.fullmatch(r"[a-z0-9_-]+", index)
    mysql = os.environ["ADDP_MANAGER_MAINTENANCE_MYSQL"]
    proxy = os.environ["ADDP_MANAGER_MAINTENANCE_PROXY"]
    network = os.environ["ADDP_MYSQL_FIXTURE_NETWORK"]
    fixture_project = os.environ["ADDP_MYSQL_FIXTURE_PROJECT"]
    owned_container(mysql, fixture_project, "mysql", network)
    fault = owned_container(proxy, fixture_project, "search-maintenance-fault", network)
    ip = fault["NetworkSettings"]["Networks"][network]["IPAddress"]
    assert ip
    override = work / "manager-maintenance-only.json"
    override.write_text(json.dumps({"services": {"manager-backend": {"extra_hosts": {provider: ip}}}}))
    app = ["docker", "compose", "--env-file", ".env", "-f", "scripts/prod/system-meta-gateway.yml"]
    if provider == "elasticsearch":
        app += ["-f", "scripts/prod/platform-elasticsearch.yml"]
    app += ["-f", "dist/compose-release/platform-images.yml", "--profile", "module-manager"]

    account = (work / "search-deployment-account").read_text().splitlines()
    env = dict(os.environ, ADDP_DATABASE_DEPLOY_USER=account[0], ADDP_DATABASE_DEPLOY_PASSWORD=account[1])

    def maintain(action, operation, expect_success, faulted=False):
        files = ["-f", str(override)] if faulted else []
        command = [*app, *files, "run", "--rm", "--no-deps", "-T", "--pull", "never",
                   "--entrypoint", "/app/server", "-e", "ADDP_DATABASE_DEPLOY_USER",
                   "-e", "ADDP_DATABASE_DEPLOY_PASSWORD", "manager-backend", "maintain-search", action, operation]
        result = subprocess.run(command, env=env, text=True, capture_output=True, timeout=120)
        output = result.stdout + result.stderr
        for credential in (account[1], os.environ.get("MEILISEARCH_MASTER_KEY"),
                           os.environ.get("ADDP_ELASTICSEARCH_MANAGER_PASSWORD")):
            if credential:
                output = output.replace(credential, "<credential>")
        if (result.returncode == 0) != expect_success:
            raise RuntimeError(f"Manager {action} {operation} exited {result.returncode}: {output[-1800:]}")
        if expect_success:
            assert f"Manager index maintenance {operation} completed" in output
        return result.returncode

    def control(action, value):
        client = (
            "import sys,urllib.request; "
            "request=urllib.request.Request('http://127.0.0.1:18087/'+sys.argv[1],"
            "data=sys.argv[2].encode(),headers={'Content-Type':'application/json'}); "
            "print(urllib.request.urlopen(request,timeout=5).read().decode())"
        )
        payload = dict(value, run_id=os.environ["ADDP_ONLINE_TEST_RUN_ID"])
        return json.loads(subprocess.check_output(["docker", "exec", proxy, "python", "-c", client,
                                                   action, json.dumps(payload)], text=True, timeout=10))

    def outlet():
        sql = ("SELECT search_revision,next_search_ordinal,isolated,COALESCE(NULLIF(cleanup_hold_id,''),'-') "
               f"FROM manager.content_index_outlets WHERE index_name='{index}'")
        revision, highest, isolated, hold = mysql_read(mysql, sql).split("\t")
        return dict(revision=int(revision), high_water=int(highest), isolated=bool(int(isolated)),
                    hold="" if hold == "-" else hold)

    def receipt(operation, expected_action, phase, count):
        sql = ("SELECT action,phase,document_count,COALESCE(task_uid,-1) "
               f"FROM manager.search_maintenance WHERE id='{operation}' AND index_name='{index}'")
        action, actual, length, uid = mysql_read(mysql, sql).split("\t")
        assert (action, actual, int(length)) == (expected_action, phase, count), (action, actual, length)
        return int(uid)

    endpoint = os.environ["ADDP_MYSQL_SEARCH_FIXTURE_HTTP"]
    sentinel = "unrelated_hosted_content_documents"
    sentinel_doc = {"id": "neighbor-proof", "name": "outside Manager maintenance"}
    if provider == "elasticsearch":
        user = os.environ["ADDP_ELASTICSEARCH_MANAGER_USER"]
        password = os.environ["ADDP_ELASTICSEARCH_MANAGER_PASSWORD"]
        root = (work / "elasticsearch.env").read_text().strip().removeprefix("ELASTICSEARCH_PASSWORD=")

        def native(method, path, body=None, expected=200, admin=False):
            return elasticsearch_request(method, path, "elastic" if admin else user, root if admin else password, body, expected)

        def read_original():
            result = native("POST", f"/{index}/_mget?realtime=false", {"ids": sorted(documents)})
            assert len(result["docs"]) == len(documents)
            assert all(row["found"] and row["_index"] == index for row in result["docs"])
            return {row["_id"]: row["_source"] for row in result["docs"]}

        def sentinel_snapshot():
            result = native("GET", f"/{sentinel}/_doc/neighbor-proof", admin=True)
            return result["_source"]

        def index_uuid():
            result = native("GET", f"/{index}/_settings/index.uuid?flat_settings=true")
            return result[index]["settings"]["index.uuid"]

        native("PUT", f"/{sentinel}", admin=True)
        native("PUT", f"/{sentinel}/_doc/neighbor-proof?refresh=wait_for", sentinel_doc, 201, admin=True)
    else:
        client = runpy.run_path(str(Path(__file__).resolve().parent / "manager-hybrid-search-online.py"))["GatewayClient"]
        meili = client(endpoint, os.environ["MEILISEARCH_MASTER_KEY"], 10)

        def native(method, path, body=None, expected=200):
            return meili.request(method, path, (expected,), body).payload

        def wait_task(uid):
            deadline = time.monotonic() + 30
            while True:
                task = native("GET", f"/tasks/{uid}")
                if task["status"] == "succeeded":
                    return task
                assert task["status"] in {"enqueued", "processing"} and time.monotonic() < deadline, task["status"]
                time.sleep(0.25)

        def read_original():
            page = native("GET", f"/indexes/{index}/documents?limit=32")
            assert page["total"] == len(page["results"])
            return {row["id"]: row for row in page["results"]}

        def sentinel_snapshot():
            return native("GET", f"/indexes/{sentinel}/documents/neighbor-proof")

        wait_task(native("POST", f"/indexes/{sentinel}/documents?primaryKey=id", [sentinel_doc], 202)["taskUid"])

    # The scan has finished. Park the only content producer in this fixture,
    # while the existing Manager / Gateway stay up to observe admission.
    subprocess.run([*app, "stop", "meta-worker"], check=True, timeout=60)
    assert not subprocess.check_output([*app, "ps", "--status", "running", "-q", "meta-worker"],
                                       timeout=10, text=True).strip()
    record(producer_stopped=True)
    before = read_original()
    assert set(before) == documents.keys() and sentinel_snapshot() == sentinel_doc
    ordinals = {doc: fields["search_ordinal"] for doc, fields in before.items()}
    assert len(set(ordinals.values())) == len(documents) and all(value > 0 for value in ordinals.values())
    ordinal_sql = ("SELECT document_id,search_ordinal FROM manager.search_document_ordinals "
                   f"WHERE index_name='{index}' ORDER BY document_id")

    def assert_ordinals():
        db_ordinals = dict(row.split("\t") for row in mysql_read(mysql, ordinal_sql).splitlines())
        assert {doc: int(value) for doc, value in db_ordinals.items()} == ordinals

    assert_ordinals()
    original_state = outlet()
    assert not original_state["isolated"] and original_state["high_water"] >= max(ordinals.values())
    first = search(1)
    first_ids = keyword_hits(first, documents, engine_id)
    cursor = first["next_cursor"]
    assert len(first_ids) == 1 and cursor and not first["exhausted"]
    second = keyword_hits(search(1, cursor), documents, engine_id)
    assert len(second) == 1 and set(first_ids + second) == documents.keys()
    native_index = index_uuid() if provider == "elasticsearch" else index
    record(initial_ordinals=ordinals, initial_high_water=original_state["high_water"],
           native_index=native_index, neighbor_sha256=hashlib.sha256(json.dumps(sentinel_doc, sort_keys=True).encode()).hexdigest())

    rebuild = str(uuid4())
    maintain("rebuild", rebuild, True)
    receipt(rebuild, "rebuild", "done", len(documents))
    rebuilt = read_original()
    if provider == "elasticsearch":
        marker = hashlib.sha256(f"{native_index}/rebuild/{rebuild}".encode()).hexdigest()
        for fields in rebuilt.values():
            assert fields.pop("addp_maintenance") == marker
    assert rebuilt == before and sentinel_snapshot() == sentinel_doc
    after_rebuild = outlet()
    assert after_rebuild["revision"] == original_state["revision"] + 1
    assert after_rebuild["high_water"] == original_state["high_water"] and not after_rebuild["isolated"]
    assert_ordinals()
    assert (stale := search(1, cursor, expected=409))["error_code"] == "search_context_changed" and "data" not in stale
    assert set(keyword_hits(search(4), documents, engine_id)) == documents.keys()
    maintain("rebuild", rebuild, True)
    assert outlet() == after_rebuild, "completed rebuild UUID replay advanced the outlet"
    withdrawn, = (doc for doc, table in documents.items() if table == WITHDRAWN_TABLE)
    retained, = documents.keys() - {withdrawn}
    revoke(withdrawn)
    assert keyword_hits(search(4), documents, engine_id) == [retained]
    assert set(read_original()) == documents.keys()
    record(rebuild_operation=rebuild, old_cursor_status=409, old_cursor_error="search_context_changed",
           rebuilt_ordinals=ordinals, post_revoke_visible=retained)

    clear = str(uuid4())
    start_clear = outlet()
    operation = {"key": clear}
    if provider == "elasticsearch":
        marker = hashlib.sha256(f"{native_index}/clear/{clear}".encode()).hexdigest()
        operation.update(protocol="elastic-maintenance", path=f"/{index}/_bulk?refresh=wait_for", digest=marker)
    else:
        operation.update(protocol="http", method="DELETE", path=f"/indexes/{index}/documents?customMetadata={clear}",
                         body_sha256=hashlib.sha256(b"").hexdigest(), correlated=False)
    control("arm", operation)
    rc = maintain("clear", clear, False, faulted=True)
    transport = control("state", {})
    assert transport["key"] == clear and transport["forwarded"] == 1
    assert transport["upstream_response"] and transport["blocked_replays"] == 0
    assert receipt(clear, "clear", "dispatching", len(documents)) == -1
    held = outlet()
    assert held["isolated"] and held["hold"] == f"maintenance/{clear}"
    assert (isolated := search(4, expected=503))["error_code"] == "manager_search_isolated" and "data" not in isolated
    record(clear_operation=clear, interrupted_clear_exit=rc, clear_pending_phase="dispatching",
           isolated_http_status=503, isolated_error="manager_search_isolated", fault=transport)

    clear_task = None
    if provider == "elasticsearch":
        tombstones = read_original()
        assert set(tombstones) == documents.keys()
        for document, fields in tombstones.items():
            assert fields == {"addp_delivery": {"tenant": before[document]["tenant_id"], "digest": marker},
                              "addp_maintenance": marker}
        business = native("POST", f"/{index}/_search?allow_partial_search_results=false",
                          {"size": 0, "track_total_hits": True, "query": {"exists": {"field": "document_id"}}})
        assert business["hits"]["total"] == {"value": 0, "relation": "eq"}
        assert index_uuid() == native_index
    else:
        def clear_tasks():
            query = urlencode({"indexUids": index, "types": "documentDeletion", "limit": 10})
            return [row for row in native("GET", f"/tasks?{query}")["results"] if row.get("customMetadata") == clear]

        task, = clear_tasks()
        clear_task = task["uid"]
        assert wait_task(clear_task)["customMetadata"] == clear and read_original() == {}
    assert sentinel_snapshot() == sentinel_doc

    maintain("clear", clear, True, faulted=True)
    after_clear = outlet()
    assert after_clear["revision"] == start_clear["revision"] + 1
    assert not after_clear["isolated"] and after_clear["hold"] == ""
    assert after_clear["high_water"] == original_state["high_water"]
    assert_ordinals()
    assert receipt(clear, "clear", "done", len(documents)) == (-1 if clear_task is None else clear_task)
    maintain("clear", clear, True, faulted=True)
    assert outlet() == after_clear and control("state", {}) == transport
    if clear_task is not None:
        assert [task["uid"] for task in clear_tasks()] == [clear_task]
    assert keyword_hits(search(4), documents, engine_id) == [] and sentinel_snapshot() == sentinel_doc
    record(clear_task_uid=clear_task, cleared_business_documents=0, neighbor_unchanged=True,
           recovered_same_uuid=True, completed_uuid_replay_unchanged=True, maintained_ordinals=ordinals,
           final_high_water=after_clear["high_water"], result="passed")


def run(work, artifacts):
    directory = Path(__file__).resolve().parent
    client = runpy.run_path(str(directory / "manager-hybrid-search-online.py"))["GatewayClient"]
    facts = json.loads((work / "tenant.json").read_text())
    search_provider = os.environ["ADDP_INFRA_SEARCH_PROVIDER"]
    search_index = os.environ["MANAGER_SEARCH_CONTENT_INDEX"]
    maintenance = os.environ["ADDP_MYSQL_ONLINE_SUITE"] == "manager-maintenance"
    cutover = os.environ["ADDP_MYSQL_ONLINE_SUITE"] == "manager-search-cutover"
    reader_file = work / "manager-reader.token"
    origin = os.environ["ADDP_PUBLIC_ORIGIN"]
    reader = client(origin, reader_file.read_text(), 15)
    reader_file.unlink()
    login = client(origin, "", 15).request("POST", "/api/v1/system/login", (200,), {
        "username": "search-operator", "password": os.environ["ADDP_TEST_MYSQL_SEARCH_OPERATOR_PASSWORD"],
    }).payload
    assert login["next_action"] == "session_issued"
    operator = client(origin, login["session"]["access_token"], 15)
    run_gateway_search(work, artifacts, reader, operator, facts, {
        "host": "search-source", "port": 5432, "database": "search_fixture", "user": "search_reader",
        "password": os.environ["SEARCH_SOURCE_READER_PASSWORD"], "sslmode": "disable",
    }, search_provider, search_index, "mysql", maintenance, cutover)


def run_gateway_search(work, artifacts, reader, operator, facts, source, search_provider, search_index,
                       platform_provider, maintenance=False, cutover=False, observations=None, inspect_index=None):
    directory = Path(__file__).resolve().parent
    registration = runpy.run_path(str(directory / "online-engine-registration.py"))
    exact_target = registration["ExactRecordGrants"].target
    authorization_facts = registration["read_exact_record_authorization_facts"]
    operator_id = None

    for actor, roles in ((reader, {"tenant.data_steward"}), (operator, OPERATOR_ROLES)):
        identity = actor.request("GET", "/api/v1/system/auth/context", (200,)).payload
        assert identity["principal"]["type"] == "user"
        assert identity["context"]["type"] == "tenant" and int(identity["context"]["tenant_id"]) == facts["tenant_id"]
        assert {role["role_key"] for role in identity["authorization"]["role_assignments"]} == roles
        principal = int(identity["principal"]["id"])
        assert (principal == facts["principal_id"]) == (actor is reader)
        if actor is operator:
            operator_id = principal

    evidence = {"platform_provider": platform_provider, "source_provider": "postgresql",
                "search_provider": search_provider, "search_index": search_index,
                "tenant_id": facts["tenant_id"], "reader_principal_id": facts["principal_id"],
                "operator_principal_id": operator_id,
                "reader_roles": ["tenant.data_steward"], "operator_roles": sorted(OPERATOR_ROLES)}
    if observations:
        evidence.update(observations)
    if maintenance or cutover or inspect_index:
        evidence["result"] = "failed"

    def record(**observations):
        evidence.update(observations)
        filename = ("manager-search-cutover.json" if cutover else
                    "manager-search-maintenance.json" if maintenance else "manager-search-cursor.json")
        (artifacts / filename).write_text(json.dumps(evidence, indent=2) + "\n")

    engine = operator.request("POST", "/api/v1/system/engines", (201,), {
        "name": "Hosted cursor source", "engine_type": "postgresql", "engine_origin": "general",
        "connection_info": source,
    }).payload
    engine_id = int(engine["id"])
    assert engine_id > 0 and engine["engine_type"] == "postgresql"
    record(engine_id=engine_id)
    def scan(force=True):
        execution = operator.request("POST", "/api/v1/meta/scan/run/manual", (201,), {
            "engine_id": engine_id, "catalog_paths": ["public"], "scan_depth": "basic",
            "trigger_type": "manual", "force": force,
        }).payload["execution_id"]
        deadline = time.monotonic() + 90
        while True:
            result = operator.request("GET", f"/api/v1/meta/executions/{execution}", (200,)).payload
            status = result["status"]
            if status == "success":
                if inspect_index:
                    assert str(UUID(execution)) == execution and result["execution_id"] == execution
                    assert result["attempt"] == 1 and result["tenant_id"] == facts["tenant_id"]
                    assert result["triggered_by"] == operator_id
                    assert result["scan_context"] == {"engine_id": engine_id, "scan_depth": "basic"}
                    record(meta_scan_attempt=result["attempt"])
                return execution
            if status not in {"pending", "running"} or time.monotonic() >= deadline:
                raise RuntimeError(f"Meta source scan {execution} ended at {status}")
            time.sleep(1)

    execution = scan()
    record(meta_execution_id=execution)
    record(meta_scan_status="success")

    grants = {}
    endpoint = f"/api/v1/system/engines/{engine_id}/access_grants"
    documents = {}

    def revoke(doc):
        grant_id, confirmed = grants[doc]
        response = operator.request("POST", f"{endpoint}/{grant_id}/revoke", (200,) if confirmed else (200, 404),
                                    {"reason": "Hosted Manager exact search revocation"})
        if response.status == 200:
            receipt = response.payload
            assert receipt["request_id"] == grant_id and receipt["revoked_request_ids"] == [grant_id]
            assert int(receipt["revoked_by_principal_id"]) == operator_id and receipt["revoked_at"]
        del grants[doc]

    def search(page_size, cursor=None, expected=200):
        query = {"q": "hostedcursor", "engine_id": engine_id, "page_size": page_size}
        if cursor is not None:
            query["cursor"] = cursor
        try:
            response = reader.request("GET", "/api/v1/manager/search?" + urlencode(query), (expected,))
        except RuntimeError as error:
            raise RuntimeError(str(error).replace(cursor, "<cursor>") if cursor else str(error)) from None
        return response.payload if expected != 200 else response.payload["data"]

    try:
        source_documents = {}
        for table in TABLES:
            target = exact_target(engine_id, "public", table, "table", namespace_term="schema")
            facts_for_item = authorization_facts(operator, target)
            document = facts_for_item["item_fingerprint"]
            assert document not in documents, "distinct fixture tables resolved to the same document"
            documents[document] = table
            source_documents[table] = {"document_id": document, "catalog_path": target,
                                       "boundary_hash": facts_for_item["boundary_hash"]}
        if inspect_index:
            deadline = time.monotonic() + 30
            initial = inspect_index(documents, engine_id)
            while initial is None and time.monotonic() < deadline:
                time.sleep(1)
                initial = inspect_index(documents, engine_id)
            assert initial is not None, "Meta scan did not populate both physical search documents"
            page = search(4)
            assert not page["results"] and page["exhausted"], "reader saw documents before exact grants"
            record(before_grant_visible=0, physical_index_before_grant=initial)
        for source_document in source_documents.values():
            document = source_document["document_id"]
            target = source_document["catalog_path"]
            boundary_hash = source_document["boundary_hash"]
            grant_id = str(uuid4())
            grants[document] = (grant_id, False)
            payload = {
                "request_id": grant_id, "catalog_path": target, "item_fingerprint": document,
                "expected_boundary_hash": boundary_hash, "recipient_type": "user",
                "recipient_id": str(facts["principal_id"]), "action": "read", "expiry_mode": "until_revoked",
                "reason": "Hosted Manager exact search read",
            }
            receipt = operator.request("POST", endpoint, (201,), payload).payload
            grants[document] = (grant_id, True)
            assert all(receipt[key] == payload[key] for key in (
                "request_id", "catalog_path", "item_fingerprint", "recipient_type", "recipient_id", "action",
            )) and receipt["revocation"] is None and receipt["approval_mode"] == "independent"
            assert receipt["boundary_hash"] == boundary_hash and int(receipt["operator_principal_id"]) == operator_id
            source_document.update(grant_id=grant_id, action=receipt["action"],
                                   recipient_type=receipt["recipient_type"], approval_mode=receipt["approval_mode"])
        record(grant_ids={documents[doc]: grant[0] for doc, grant in grants.items()}, source_documents=source_documents)

        deadline = time.monotonic() + 30
        while True:
            page = search(4)
            found = keyword_hits(page, documents, engine_id)
            assert page["exhausted"] and not page.get("next_cursor")
            if set(found) == documents.keys():
                break
            if time.monotonic() >= deadline:
                raise RuntimeError("Manager index did not return the two scanned source documents")
            time.sleep(1)
        if cutover:
            sys.path.insert(0, str(directory.parents[1]))
            verify_search_cutover(work, reader, operator, search, scan, documents, engine_id, revoke, record)
        elif maintenance:
            sys.path.insert(0, str(directory.parents[1]))
            verify_search_maintenance(work, search, documents, engine_id, revoke, record)
        else:
            if inspect_index:
                assert inspect_index(documents, engine_id) == initial, "grants changed the physical projection"
            verify_keyword_cursor(search, documents, engine_id, revoke, record)
            if inspect_index:
                assert inspect_index(documents, engine_id) == initial, "revocation changed the physical projection"
                record(physical_index_preserved=True)
        if search_provider == "elasticsearch":
            record(elasticsearch_mapping=manager_elasticsearch_index(search_index))
    finally:
        primary = sys.exc_info()[1]
        failed_cleanup = []
        for document in list(grants):
            try:
                revoke(document)
            except Exception as error:
                failed_cleanup.append(type(error).__name__)
        if (maintenance or cutover) and failed_cleanup:
            evidence["result"] = "failed"
        record(grant_cleanup="failed" if failed_cleanup else "passed")
        if inspect_index and primary is None and not failed_cleanup:
            record(result="passed")
        if failed_cleanup and primary is None:
            raise RuntimeError(f"failed to clean {len(failed_cleanup)} exact search grants")
    if cutover:
        print("Manager search cutover: original delivery receipts preserved, two republished ordinals and old cursor 409")
    elif maintenance:
        print("Manager search maintenance: original ordinals, stale cursor 409, isolated clear recovered under one UUID")
    else:
        print("Manager keyword search: two documents, real next page, stale cursor 409, one visible document after revocation")


def run_oceanbase(private, artifacts, gateway, source_address, sha, observer=None, runtime=None, endpoint=None):
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
    iam = import_module("scripts.test.platform-oceanbase-system-http")
    preflight = import_module("scripts.test.online-preflight")
    for module, name, port in (("system", "http-ready", 8180), ("gateway", "http-gateway-ready", 8000),
                               ("meta", "meta-ready", 8082), ("manager", "manager-ready", 8081),
                               ("security", "security-ready", 8194)):
        ready = json.loads((artifacts / f"{name}.json").read_text())
        preflight.validate_health(preflight.parse_service(f"{module}=http://127.0.0.1:{port}"), ready, sha, "ready")

    class Gateway:
        def __init__(self, username, password_file):
            self.token = iam.SystemAPI(gateway).login(username, (private / password_file).read_text().strip())

        def request(self, method, path, expected, data=None, headers=None):
            if headers:
                assert method == "GET" and path.startswith("/api/v1/manager/")
                options = {"Authorization": "Bearer " + self.token, **headers}
                args = "".join(f"header = {json.dumps(k + ': ' + v)}\n" for k, v in options.items())
                reply = subprocess.run(["docker", "exec", "-i", gateway, "curl", "-sS", "-K", "-",
                                        "-w", "\n%{http_code}", "http://127.0.0.1:8000" + path],
                                       input=args.encode(), capture_output=True, check=True, timeout=30)
                raw, status = reply.stdout.rsplit(b"\n", 1)
                assert int(status) in expected, f"GLB download HTTP {status!r}"
                return SimpleNamespace(status=int(status), raw=raw)
            prefix, module, endpoint = path.split("/", 4)[2:]
            assert prefix == "v1"
            api = iam.SystemAPI(gateway, module)
            if len(expected) == 1:
                payload = api.call("manager-search-" + module, method, "/" + endpoint, expected[0],
                                   data=data, token=self.token)
                return SimpleNamespace(status=expected[0], payload=payload)
            status, body = api.request(method, "/" + endpoint, data=data, token=self.token)
            if status not in expected:
                raise RuntimeError(f"Manager search cleanup returned HTTP {status}")
            return SimpleNamespace(status=status, payload=json.loads(body))

    reader = Gateway("scan-member", "manager-reader-password")
    operator = Gateway("search-operator", "manager-operator-password")
    facts = json.loads((private / "manager-facts.json").read_text())
    settings = dict(line.split("=", 1) for line in (private / "manager-search.env").read_text().splitlines())
    index = settings["MANAGER_SEARCH_CONTENT_INDEX"]

    def inspect_index(documents, engine_id):
        url = f"{settings['MEILISEARCH_URL']}/indexes/{index}/documents?limit=10"
        args = f'url = {json.dumps(url)}\nheader = {json.dumps("Authorization: Bearer " + settings["MEILISEARCH_MASTER_KEY"])}\n'
        response = subprocess.run(["docker", "exec", "-i", gateway, "curl", "-fsS", "-K", "-"],
                                  input=args, text=True, capture_output=True, check=True, timeout=10)
        page = json.loads(response.stdout)
        rows = page["results"]
        assert page["total"] == len(rows) <= len(documents)
        entries = {}
        for row in rows:
            document = row["document_id"]
            assert document in documents and document not in entries
            assert row["tenant_id"] == facts["tenant_id"] and row["engine_id"] == engine_id
            assert row["full_name"] == f"public.{documents[document]}" and row["data_item_type"] == "table"
            assert type(row["search_ordinal"]) is int and row["search_ordinal"] > 0
            entries[document] = {"table": row["full_name"], "ordinal": row["search_ordinal"]}
        assert len({entry["ordinal"] for entry in entries.values()}) == len(rows)
        return entries if len(entries) == len(documents) else None

    source = {"host": source_address, "port": 5432, "database": "metric_fixture", "user": "meta_scan_reader",
              "password": (private / "meta-source-password").read_text().strip(), "sslmode": "disable"}
    run_gateway_search(private, artifacts, reader, operator, facts, source, "meilisearch", index, "oceanbase",
                       observations={"via": "odp", "version": sha},
                       inspect_index=inspect_index)
    if runtime:
        import_module("scripts.test.platform-oceanbase-model3d").verify(
            private, artifacts, reader, operator, facts, observer, runtime, endpoint, sha)


if __name__ == "__main__":
    if sys.argv[1] == "--oceanbase":
        run_oceanbase(Path(sys.argv[2]), Path(sys.argv[3]), *sys.argv[4:])
    elif sys.argv[1] == "--prepare-elasticsearch":
        prepare_elasticsearch(Path(sys.argv[2]), Path(sys.argv[3]), sys.argv[4])
    elif sys.argv[1] == "--verify-full-search-indexes":
        verify_full_search_indexes(Path(sys.argv[2]))
    else:
        run(Path(sys.argv[1]), Path(sys.argv[2]))
