"""Verify current Gateway search authorization on an isolated MySQL platform."""
import base64
import json
import os
from pathlib import Path
import runpy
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


def run(work, artifacts):
    directory = Path(__file__).resolve().parent
    client = runpy.run_path(str(directory / "manager-hybrid-search-online.py"))["GatewayClient"]
    registration = runpy.run_path(str(directory / "online-engine-registration.py"))
    exact_target = registration["ExactRecordGrants"].target
    authorization_facts = registration["read_exact_record_authorization_facts"]
    facts = json.loads((work / "tenant.json").read_text())
    search_provider = os.environ["ADDP_INFRA_SEARCH_PROVIDER"]
    search_index = os.environ["MANAGER_SEARCH_CONTENT_INDEX"]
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

    def record(**observations):
        evidence.update(observations)
        (artifacts / "manager-search-cursor.json").write_text(json.dumps(evidence, indent=2) + "\n")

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
        record(grant_cleanup="failed" if failed_cleanup else "passed")
        if failed_cleanup and primary is None:
            raise RuntimeError(f"failed to clean {len(failed_cleanup)} exact search grants")
    print("Manager keyword search: two documents, real next page, stale cursor 409, one visible document after revocation")


if __name__ == "__main__":
    if sys.argv[1] == "--prepare-elasticsearch":
        prepare_elasticsearch(Path(sys.argv[2]), Path(sys.argv[3]), sys.argv[4])
    elif sys.argv[1] == "--verify-full-search-indexes":
        verify_full_search_indexes(Path(sys.argv[2]))
    else:
        run(Path(sys.argv[1]), Path(sys.argv[2]))
