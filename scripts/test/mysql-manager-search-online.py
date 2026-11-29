"""Verify current Gateway search authorization on an isolated MySQL platform."""
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import subprocess
import sys
import time
from urllib.error import HTTPError
from urllib.parse import quote, urlencode
from urllib.request import Request, urlopen
from uuid import uuid4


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
    if os.environ.get("ADDP_MYSQL_ONLINE_SUITE") == "full-elasticsearch-release":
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
    registration = runpy.run_path(str(directory / "online-engine-registration.py"))
    exact_target = registration["ExactRecordGrants"].target
    authorization_facts = registration["read_exact_record_authorization_facts"]
    facts = json.loads((work / "tenant.json").read_text())
    search_provider = os.environ["ADDP_INFRA_SEARCH_PROVIDER"]
    search_index = os.environ["MANAGER_SEARCH_CONTENT_INDEX"]
    maintenance = os.environ["ADDP_MYSQL_ONLINE_SUITE"] == "manager-maintenance"
    reader_file = work / "manager-reader.token"
    origin = os.environ["ADDP_PUBLIC_ORIGIN"]
    reader = client(origin, reader_file.read_text(), 15)
    reader_file.unlink()
    login = client(origin, "", 15).request("POST", "/api/v1/system/login", (200,), {
        "username": "search-operator", "password": os.environ["ADDP_TEST_MYSQL_SEARCH_OPERATOR_PASSWORD"],
    }).payload
    assert login["next_action"] == "session_issued"
    operator = client(origin, login["session"]["access_token"], 15)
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

    evidence = {"platform_provider": "mysql", "source_provider": "postgresql",
                "search_provider": search_provider, "search_index": search_index,
                "tenant_id": facts["tenant_id"], "reader_principal_id": facts["principal_id"],
                "operator_principal_id": operator_id,
                "reader_roles": ["tenant.data_steward"], "operator_roles": sorted(OPERATOR_ROLES)}
    if maintenance:
        evidence["result"] = "failed"

    def record(**observations):
        evidence.update(observations)
        filename = "manager-search-maintenance.json" if maintenance else "manager-search-cursor.json"
        (artifacts / filename).write_text(json.dumps(evidence, indent=2) + "\n")

    engine = operator.request("POST", "/api/v1/system/engines", (201,), {
        "name": "Hosted cursor source", "engine_type": "postgresql", "engine_origin": "general",
        "connection_info": {"host": "search-source", "port": 5432, "database": "search_fixture",
                            "user": "search_reader", "password": os.environ["SEARCH_SOURCE_READER_PASSWORD"],
                            "sslmode": "disable"},
    }).payload
    engine_id = int(engine["id"])
    assert engine_id > 0 and engine["engine_type"] == "postgresql"
    record(engine_id=engine_id)
    execution = operator.request("POST", "/api/v1/meta/scan/run/manual", (201,), {
        "engine_id": engine_id, "catalog_paths": ["public"], "scan_depth": "basic",
        "trigger_type": "manual", "force": True,
    }).payload["execution_id"]
    record(meta_execution_id=execution)
    deadline = time.monotonic() + 90
    while True:
        status = operator.request("GET", f"/api/v1/meta/executions/{execution}", (200,)).payload["status"]
        if status == "success":
            break
        if status not in {"pending", "running"} or time.monotonic() >= deadline:
            raise RuntimeError(f"Meta source scan {execution} ended at {status}")
        time.sleep(1)
    record(meta_scan_status=status)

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
            source = authorization_facts(operator, target)
            document = source["item_fingerprint"]
            assert document not in documents, "distinct fixture tables resolved to the same document"
            documents[document] = table
            grant_id = str(uuid4())
            grants[document] = (grant_id, False)
            payload = {
                "request_id": grant_id, "catalog_path": target, "item_fingerprint": document,
                "expected_boundary_hash": source["boundary_hash"], "recipient_type": "user",
                "recipient_id": str(facts["principal_id"]), "action": "read", "expiry_mode": "until_revoked",
                "reason": "Hosted Manager exact search read",
            }
            receipt = operator.request("POST", endpoint, (201,), payload).payload
            grants[document] = (grant_id, True)
            assert all(receipt[key] == payload[key] for key in (
                "request_id", "catalog_path", "item_fingerprint", "recipient_type", "recipient_id", "action",
            )) and receipt["revocation"] is None and receipt["approval_mode"] == "independent"
            assert receipt["boundary_hash"] == source["boundary_hash"] and int(receipt["operator_principal_id"]) == operator_id
            source_documents[table] = {
                "document_id": document, "catalog_path": target, "boundary_hash": source["boundary_hash"],
                "grant_id": grant_id, "action": receipt["action"], "recipient_type": receipt["recipient_type"],
                "approval_mode": receipt["approval_mode"],
            }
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
        if maintenance:
            sys.path.insert(0, str(directory.parents[1]))
            verify_search_maintenance(work, search, documents, engine_id, revoke, record)
        else:
            verify_keyword_cursor(search, documents, engine_id, revoke, record)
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
        if maintenance and failed_cleanup:
            evidence["result"] = "failed"
        record(grant_cleanup="failed" if failed_cleanup else "passed")
        if failed_cleanup and primary is None:
            raise RuntimeError(f"failed to clean {len(failed_cleanup)} exact search grants")
    if maintenance:
        print("Manager search maintenance: original ordinals, stale cursor 409, isolated clear recovered under one UUID")
    else:
        print("Manager keyword search: two documents, real next page, stale cursor 409, one visible document after revocation")


if __name__ == "__main__":
    if sys.argv[1] == "--prepare-elasticsearch":
        prepare_elasticsearch(Path(sys.argv[2]), Path(sys.argv[3]), sys.argv[4])
    elif sys.argv[1] == "--verify-full-search-indexes":
        verify_full_search_indexes(Path(sys.argv[2]))
    else:
        run(Path(sys.argv[1]), Path(sys.argv[2]))
