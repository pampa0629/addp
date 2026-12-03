"""Exercise authenticated, persisted Polaris catalog state on the disposable MinIO warehouse."""
import json
import os
import sys
from pathlib import Path
from urllib.parse import urlencode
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
    request("POST", management, {"catalog": {
        "name": "lake-fixture", "type": "INTERNAL", "readOnly": False,
        "properties": {"default-base-location": "s3://lake-fixture/warehouse",
                       "polaris.config.enable-entity-level-list-filtering": "true"},
        "storageConfigInfo": {"storageType": "S3", "allowedLocations": ["s3://lake-fixture/warehouse"],
                              "endpoint": os.environ.get("POLARIS_TEST_STORAGE_ENDPOINT", "http://minio:9000"), "pathStyleAccess": True, "region": "us-east-1"}}})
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
