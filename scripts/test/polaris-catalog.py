"""Exercise authenticated, persisted Polaris catalog state on a disposable warehouse."""
import json
import os
import sys
from pathlib import Path
from urllib.parse import quote, unquote, urlencode
from urllib.request import Request, urlopen

uri = os.environ["POLARIS_TEST_URI"]


def access_token(client_id, client_secret, scope):
    credential = urlencode(dict(grant_type="client_credentials", client_id=client_id,
                                client_secret=client_secret, scope=scope)).encode()
    with urlopen(Request(uri + "/api/catalog/v1/oauth/tokens", data=credential), timeout=15) as response:
        return json.load(response)["access_token"]


token = access_token("root", os.environ["POLARIS_BOOTSTRAP_SECRET"], "PRINCIPAL_ROLE:ALL")


def request(method, path, body=None, *, bearer=token):
    headers = {"Authorization": "Bearer " + bearer, "Content-Type": "application/json"}
    data = json.dumps(body).encode() if body is not None else None
    with urlopen(Request(uri + path, data=data, headers=headers, method=method), timeout=20) as response:
        raw = response.read()
        return json.loads(raw) if raw else None


management = "/api/management/v1/catalogs"
if sys.argv[1] == "create":
    storage = {"storageType": "S3", "allowedLocations": ["s3://lake-fixture/warehouse"],
               "endpoint": os.environ.get("POLARIS_TEST_STORAGE_ENDPOINT", "http://minio:9000"),
               "pathStyleAccess": True, "region": "us-east-1"}
    if internal_endpoint := os.environ.get("POLARIS_TEST_STORAGE_INTERNAL_ENDPOINT"):
        storage["endpointInternal"] = internal_endpoint
    request("POST", management, {"catalog": {
        "name": "lake-fixture", "type": "INTERNAL", "readOnly": False,
        "properties": {"default-base-location": "s3://lake-fixture/warehouse",
                       "polaris.config.enable-entity-level-list-filtering": "true"},
        "storageConfigInfo": storage}})
config = request("GET", "/api/catalog/v1/config?warehouse=lake-fixture")
prefix = config["overrides"]["prefix"]
namespaces = "/api/catalog/v1/" + prefix + "/namespaces"
if sys.argv[1] == "create":
    request("POST", namespaces, {"namespace": ["science"]})
tables = namespaces + "/science/tables"
if sys.argv[1] == "create":
    request("POST", tables, {"name": "observations", "schema": {"type": "struct", "schema-id": 0,
            "fields": [{"id": 1, "name": "station", "required": False, "type": "string"}]},
            "properties": {"format-version": "2"}})
table = request("GET", tables + "/observations")
metadata = table["metadata"]
if sys.argv[1] in ("projection-reader", "decimal-reader"):
    tables_to_grant = ("projections", "decimal_stats") if sys.argv[1] == "projection-reader" else ("decimal_stats",)
    for table in tables_to_grant:
        for privilege in ("TABLE_READ_PROPERTIES", "TABLE_READ_DATA"):
            request("PUT", management + "/lake-fixture/catalog-roles/table_reader/grants", {
                "type": "table", "namespace": ["science"], "tableName": table, "privilege": privilege})
    sys.exit(0)
if sys.argv[1] in ("fields-initial", "fields-rename", "fields-recreate", "fields-swap"):
    if sys.argv[1] == "fields-initial":
        for privilege in ("TABLE_READ_PROPERTIES", "TABLE_READ_DATA"):
            request("PUT", management + "/lake-fixture/catalog-roles/table_reader/grants", {
                "type": "table", "namespace": ["science"], "tableName": "contacts", "privilege": privilege})
    current = request("GET", tables + "/contacts")["metadata"]
    schema, = [s for s in current["schemas"] if s["schema-id"] == current["current-schema-id"]]
    Path(sys.argv[2]).write_text(json.dumps({
        "table_uuid": current["table-uuid"], "snapshot_id": str(current["current-snapshot-id"]),
        "schema_id": schema["schema-id"], "fields": {f["name"]: f["id"] for f in schema["fields"]},
    }))
    sys.exit(0)
if sys.argv[1] in ("namespace-future", "root-future"):
    # Polaris source visibility is independent of the ADDP consumer's node Grant.
    grants = management + "/lake-fixture/catalog-roles/table_reader/grants"
    if sys.argv[1] == "namespace-future":
        for parts in (["science", "nested"], ["outside"]):
            request("PUT", grants, {"type": "namespace", "namespace": parts, "privilege": "NAMESPACE_READ_PROPERTIES"})
        names = ["science/later", "science/nested/observations", "outside/observations"]
    else:
        names = ["outside/later"]
    properties = {**config.get("defaults", {}), **config["overrides"]}
    separator = quote(unquote(properties.get("namespace-separator") or "%1F"), safe="")
    identities = {}
    for name in names:
        *parts, leaf = name.split("/")
        for privilege in ("TABLE_READ_PROPERTIES", "TABLE_READ_DATA"):
            request("PUT", grants, {"type": "table", "namespace": parts, "tableName": leaf, "privilege": privilege})
        source = request("GET", namespaces + "/" + separator.join(parts) + "/tables/" + leaf)
        identities[name] = source["metadata"]["table-uuid"]
    Path(sys.argv[2]).write_text(json.dumps(identities))
    sys.exit(0)
if sys.argv[1] == "observe-append":
    current = metadata["current-snapshot-id"]
    snapshots = {s["snapshot-id"]: s for s in metadata["snapshots"]}
    parent = snapshots[current]["parent-snapshot-id"]
    if (parent == current or parent not in snapshots or snapshots[current]["summary"]["operation"] != "append"
            or snapshots[parent]["summary"]["total-records"] != "41" or snapshots[current]["summary"]["total-records"] != "61"):
        raise RuntimeError("expected an append retaining the original 41-row snapshot")
    Path(sys.argv[2]).write_text(json.dumps({"table_uuid": metadata["table-uuid"], "original": str(parent),
                                           "appended": str(current)}))
    sys.exit(0)
if sys.argv[1] in ("stage-lifecycle", "expire-lifecycle", "replace-lifecycle"):
    operation = sys.argv[1]
    receipt = Path(sys.argv[2])
    observed = tables + "/observations"
    table_uuid = metadata["table-uuid"]
    current = metadata["current-snapshot-id"]
    if operation == "replace-lifecycle":
        replacement = request("GET", tables + "/replacement")["metadata"]["table-uuid"]
        if replacement == table_uuid:
            raise RuntimeError("expected a distinct replacement table")
        request("DELETE", observed + "?purgeRequested=false")
        request("POST", "/api/catalog/v1/" + prefix + "/tables/rename", {
            "source": {"namespace": ["science"], "name": "replacement"},
            "destination": {"namespace": ["science"], "name": "observations"},
        })
        for privilege in ("TABLE_READ_PROPERTIES", "TABLE_READ_DATA"):
            request("PUT", management + "/lake-fixture/catalog-roles/table_reader/grants", {
                "type": "table", "namespace": ["science"], "tableName": "observations", "privilege": privilege})
        if request("GET", observed)["metadata"]["table-uuid"] != replacement:
            raise RuntimeError("same-name replacement has the wrong UUID")
        receipt.write_text(json.dumps({"old_uuid": table_uuid, "new_uuid": replacement}))
    else:
        snapshots = {s["snapshot-id"]: s for s in metadata["snapshots"]}
        versions = ({"pinned": snapshots[current]["parent-snapshot-id"], "successor": current,
                     "table_uuid": table_uuid} if operation == "stage-lifecycle" else json.loads(receipt.read_text()))
        staging = operation == "stage-lifecycle"
        previous = int(versions["successor"] if staging else versions["pinned"])
        following = int(versions["pinned"] if staging else versions["successor"])
        if current != previous or table_uuid != versions["table_uuid"]:
            raise RuntimeError("unexpected table generation or current snapshot")
        updates = [{"action": "set-snapshot-ref", "ref-name": "main", "type": "branch", "snapshot-id": following}]
        if not staging:
            updates.append({"action": "remove-snapshots", "snapshot-ids": [previous]})
        request("POST", observed, {"requirements": [{"type": "assert-table-uuid", "uuid": table_uuid},
            {"type": "assert-ref-snapshot-id", "ref": "main", "snapshot-id": current}], "updates": updates})
        committed = request("GET", observed)
        state = committed["metadata"]
        retained = {s["snapshot-id"] for s in state["snapshots"]}
        if (state["table-uuid"] != table_uuid or state["current-snapshot-id"] != following
                or (previous in retained) != staging):
            raise RuntimeError("snapshot transition was not applied")
        if staging:
            versions["pinned_metadata"] = committed["metadata-location"]
            versions["pinned"] = str(versions["pinned"])
            versions["successor"] = str(versions["successor"])
            receipt.write_text(json.dumps(versions))
        elif not any(entry["metadata-file"] == versions["pinned_metadata"] for entry in state["metadata-log"]):
            raise RuntimeError("expected the pinned metadata location to remain in history")
    sys.exit(0)
if (metadata["format-version"] != 2 or not metadata["table-uuid"] or metadata.get("snapshots")
        or not table["metadata-location"].startswith("s3://lake-fixture/warehouse/")):
    raise RuntimeError("expected an empty v2 Iceberg table in the bound warehouse")
identity = {"uuid": metadata["table-uuid"], "metadata": table["metadata-location"]}
receipt = Path(sys.argv[2])
if sys.argv[1] == "create":
    receipt.write_text(json.dumps(identity))
elif sys.argv[1] == "verify" and json.loads(receipt.read_text()) != identity:
    raise RuntimeError("persisted table identity or metadata location changed")
result = request("GET", namespaces)
if ["science"] not in result["namespaces"]:
    raise RuntimeError("persisted namespace missing")
print("Verified authenticated namespace, table UUID and metadata location:", sys.argv[1])


if sys.argv[1] == "reader":
    # Only the disposable fixture administrator creates this source and grants the reader role.
    management_api = "/api/management/v1"
    principal = request("POST", management_api + "/principals", {"principal": {"name": "reader"}})
    credentials = principal["credentials"]
    role = {"principalRole": {"name": "table_reader"}}
    catalog_role = {"catalogRole": {"name": "table_reader"}}
    role_path = management + "/lake-fixture/catalog-roles"
    request("POST", management_api + "/principal-roles", role)
    request("POST", role_path, catalog_role)
    request("PUT", management_api + "/principals/reader/principal-roles", role)
    request("PUT", management_api + "/principal-roles/table_reader/catalog-roles/lake-fixture", catalog_role)
    request("PUT", role_path + "/table_reader/grants", {
        "type": "namespace", "namespace": ["science"], "privilege": "NAMESPACE_READ_PROPERTIES"})
    for privilege in ("TABLE_READ_PROPERTIES", "TABLE_READ_DATA"):
        request("PUT", role_path + "/table_reader/grants", {
            "type": "table", "namespace": ["science"], "tableName": "observations", "privilege": privilege})
    sibling = request("POST", tables, {"name": "sibling", "schema": {
        "type": "struct", "schema-id": 0, "fields": [{"id": 1, "name": "id", "type": "long", "required": True}]},
        "properties": {"format-version": "2"}})
    reader_token = access_token(credentials["clientId"], credentials["clientSecret"], "PRINCIPAL_ROLE:table_reader")
    visible_namespaces = request("GET", namespaces, bearer=reader_token)["namespaces"]
    visible_tables = request("GET", tables, bearer=reader_token)["identifiers"]
    if visible_namespaces != [["science"]] or visible_tables != [{"namespace": ["science"], "name": "observations"}]:
        raise RuntimeError("reader must discover exactly the granted fixture table")
    print("Verified reader can discover science.observations with sibling excluded")
    receipt.write_text(json.dumps({"client_id": credentials["clientId"], "client_secret": credentials["clientSecret"],
                                   "sibling": sibling["metadata-location"], "table_uuid": metadata["table-uuid"]}))
if sys.argv[1] == "decimal-reader":
    role_path = management + "/lake-fixture/catalog-roles"
    for privilege in ("TABLE_READ_PROPERTIES", "TABLE_READ_DATA"):
        request("PUT", role_path + "/table_reader/grants", {
            "type": "table", "namespace": ["science"], "tableName": "decimal_stats", "privilege": privilege})
    print("Verified reader can access the Decimal table after fixture creation")
