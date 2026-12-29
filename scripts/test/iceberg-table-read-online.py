"""One disposable warehouse, a tenant User and the standard Console clients."""
from datetime import datetime, timedelta, timezone
import hashlib
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import re
from importlib import import_module
from pathlib import Path
import subprocess
import struct
import sys
import time
import uuid
from urllib.parse import parse_qsl, quote, urlencode, urlsplit
from xml.etree import ElementTree

from scripts.test import online_browser

REG = import_module("scripts.test.online-engine-registration")
API = import_module("scripts.test.security-transfer-protection-online")
SUITE = "iceberg-table-read"
PERMISSIONS = {"system.engine_catalog.read", "meta.catalog.read", "manager.data_item.read", "manager.content.read",
               "develop.task.read", "develop.task.execute", "develop.data_read.execute", "system.execution_authorization.create"}
FULL_NAME = "science/observations"
DECIMAL_NAME = "science/decimal_stats"
BUCKET = "lake-fixture"
CHECK_PATH = "/api/v1/system/engine-access/read-observations/current-source"
EXPECTED_STATIONS = [f"station-{i:03}" for i in range(1, 42)]
NEIGHBOR = f"{BUCKET}/warehouse-neighbor/sales.parquet"
NEIGHBOR_GRANT = "neighbor-grant.json"
GEOPARQUET = "geo/points.parquet"
GEOPARQUET_GRANT = "geoparquet-grant.json"
GEOPARQUET_METADATA_GRANT = "geoparquet-metadata-grant.json"
DATASET = "parquet-dataset"
DATASET_NEIGHBOR = f"{DATASET}-neighbor.parquet"
SINGLE_FILES = {DATASET_NEIGHBOR, "warehouse-neighbor/sales.parquet"}
PARTS = {f"{DATASET}/day=2026-12-01/part-000.parquet", f"{DATASET}/day=2026-12-02/part-001.parquet"}
APPENDED_PART = f"{DATASET}/day=2026-12-03/part-002.parquet"
DATASET_GRANT = "parquet-dataset-grant.json"
TABLE_METADATA_GRANT = "iceberg-metadata-grant.json"
LIFECYCLE_GRANT = "iceberg-lifecycle-grant.json"
NODE_GRANT = "iceberg-node-grant.json"
REPLACEMENT_GRANT = "iceberg-replacement-grant.json"
DATASET_NEIGHBOR_GRANT = "parquet-dataset-neighbor-grant.json"


def check(condition, message):
    if not condition:
        raise RuntimeError(message)


# Only browser inputs and receipts live here. The identity file, grant cleanup
# records, backing store keys and Polaris bootstrap credentials stay private.
BROWSER_FILES = {
    "cutover.json", "binding-transition.json", "edit-conflict-target.json", "case.json",
    "append-versions.json", "table-revocation.json", "lease-count", "lifecycle-armed",
    "lifecycle-case.json", "lifecycle-versions.json", "lifecycle-first-lease.json", "lifecycle-expired.json",
    "replacement-observed.json", "replacement-granted.json", "parquet-dataset-case.json",
    "parquet-dataset-append.json", "parquet-dataset-neighbor.json", "parquet-dataset-revocation.json",
    "geoparquet-case.json", "geoparquet-revocation.json", "decimal-case.json", "decimal-revocation.json",
    *(f"node-{phase}{suffix}.json" for phase in ("direct", "root", "recursive") for suffix in ("", "-scan", "-end")),
}


def browser_directory():
    directory = Path(os.environ["ADDP_ONLINE_SECRET_DIR"]) / "iceberg-browser"
    directory.mkdir(mode=0o700, exist_ok=True)
    return directory


def private(name):
    if name in BROWSER_FILES:
        return browser_directory() / name
    return Path(os.environ["ADDP_ONLINE_SECRET_DIR"]) / name


def fixture_tokens(keys):
    tokens = {}
    for line in private("identity.env").read_text().splitlines():
        key, _, value = line.removeprefix("export ").partition("=")
        if key in keys and re.fullmatch(r"'[^']+'", value):
            tokens[key] = value[1:-1]
    check(tokens.keys() == keys, "missing Iceberg fixture identity")
    return tokens


def browser_action(action):
    if not (action in {
        "resolve-conflict", "verify-edit-conflict", "stage-lifecycle", "replace-lifecycle", "grant-replacement",
        "prepare-parquet-dataset", "append-parquet-dataset", "grant-dataset-neighbor", "revoke-parquet-dataset",
        "prepare-geoparquet", "revoke-geoparquet", "prepare-decimal", "revoke-decimal", "append-iceberg", "before-filter", "before-conjunction", "before-aggregate-all", "before-aggregate-and", "before-aggregate-empty", "before-group-single", "before-group-multi", "before-group-empty", "revoke", "finish-metadata-only",
    } or re.fullmatch(r"complete-binding [1-9][0-9]*|(?:issue|seed|finish)-node (?:direct|recursive|root)", action)):
        return False
    env = online_browser.select(os.environ, online_browser.RUNTIME | {
        "ADDP_ONLINE_SECRET_DIR", "ADDP_ONLINE_ICEBERG_STORAGE", "ADDP_ONLINE_ICEBERG_COMPOSE_PROJECT",
        "GATEWAY_URL", "ADDP_ONLINE_TEST_TENANT_ID",
    })
    env.update(fixture_tokens({"ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN", "ADDP_ONLINE_TEST_USER_ACCESS_TOKEN"}))
    result = subprocess.run([sys.executable, "-m", "scripts.test.iceberg-table-read-online", *action.split()],
                            env=env, cwd=Path(__file__).resolve().parents[2],
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    return result.returncode == 0


def write(name, value):
    with private(name).open("x", encoding="utf-8") as file:
        json.dump(value, file)


def read(name):
    return json.loads(private(name).read_text())


def polaris_lifecycle(operation, receipt):
    control = read("catalog-control.json")
    subprocess.run([sys.executable, "scripts/test/polaris-catalog.py", operation, str(private(receipt))],
                   env={**online_browser.select(os.environ, online_browser.RUNTIME), "POLARIS_TEST_URI": control["uri"], "POLARIS_BOOTSTRAP_SECRET": control["secret"]},
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True, timeout=25)


def catalog_proxy():
    """Forward real Polaris responses and commit expiration before the second Develop lease."""
    upstream = urlsplit(read("catalog-control.json")["uri"])
    check(upstream.scheme == "http" and upstream.hostname == "127.0.0.1" and upstream.port,
          "fixture Polaris must bind to an isolated loopback port")
    leases = 0

    class CatalogHandler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def forward(self):
            nonlocal leases
            lifecycle_lease = 0
            lease = self.command == "GET" and self.headers.get("X-Iceberg-Access-Delegation") == "vended-credentials"
            if lease:
                # One byte per request across all namespaces. Never retain headers or response bodies.
                with private("lease-count").open("ab") as counter:
                    counter.write(b"1")
            vending = lease and urlsplit(self.path).path.endswith("/science/tables/observations")
            if vending and private("metadata-only-active").is_file():
                private("unexpected-vending").touch()
            if vending and private("lifecycle-armed").is_file() and leases < 2:
                leases += 1
                lifecycle_lease = leases
                if leases == 2:
                    try:
                        polaris_lifecycle("expire-lifecycle", "lifecycle-versions.json")
                        write("lifecycle-expired.json", {"lease_request": leases, "committed": True})
                    except (OSError, subprocess.SubprocessError):
                        self.send_error(502)
                        return
            payload = self.rfile.read(int(self.headers.get("Content-Length", "0")))
            headers = {k: v for k, v in self.headers.items()
                       if k.lower() in {"accept", "authorization", "content-type", "x-iceberg-access-delegation"}}
            connection = HTTPConnection(upstream.hostname, upstream.port, timeout=20)
            try:
                connection.request(self.command, self.path, body=payload, headers=headers)
                response = connection.getresponse()
                content = response.read()
                if lifecycle_lease == 1 and response.status == 200:
                    metadata = json.loads(content)["metadata"]
                    versions = read("lifecycle-versions.json")
                    pinned = str(metadata["current-snapshot-id"])
                    check(metadata["table-uuid"] == versions["table_uuid"] and pinned == versions["pinned"],
                          "the first lease did not select the staged snapshot")
                    write("lifecycle-first-lease.json", {"snapshot": pinned, "http": response.status})
                self.send_response(response.status)
                self.send_header("Content-Type", response.getheader("Content-Type", "application/json"))
                self.send_header("Content-Length", str(len(content)))
                self.end_headers()
                self.wfile.write(content)
            finally:
                connection.close()

        do_GET = do_POST = forward

    # The relevant Catalog loads are sequential in one Develop execution. No
    # product response is fabricated, including for the pinned lease.
    with ThreadingHTTPServer(("127.0.0.1", 0), CatalogHandler) as server:
        write("catalog-proxy.json", {"uri": f"http://127.0.0.1:{server.server_port}/api/catalog"})
        server.serve_forever()


def compose():
    storage = os.environ.get("ADDP_ONLINE_ICEBERG_STORAGE", "minio")
    source = json.load(sys.stdin)["services"]
    services = {k: source[k] for k in ("polaris", "polaris-bootstrap", "polaris-db", storage)}
    for service in services.values():
        for key in ("profiles", "container_name", "ports"):
            service.pop(key, None)
    services["polaris"]["ports"] = ["127.0.0.1::8181"]
    image = source["spark-master"]["image"]
    for name, args in {
        "master": ["org.apache.spark.deploy.master.Master", "--host", "127.0.0.1", "--port", "7077", "--webui-port", "18080"],
        "worker": ["org.apache.spark.deploy.worker.Worker", "--host", "127.0.0.1", "--cores", "2", "--memory", "2g",
                   "--webui-port", "18081", "spark://127.0.0.1:7077"],
    }.items():
        services["spark-" + name] = {"image": image, "network_mode": "host", "environment": {"SPARK_LOCAL_IP": "127.0.0.1", "AWS_REGION": "us-east-1"},
                                     "entrypoint": ["/opt/spark/bin/spark-class"], "command": args}
    write("compose.json", {"services": services, "networks": {"business-network": {}},
                           "volumes": {"polaris_data": {}, f"{storage}_data": {}}})


def client(key):
    return API.GatewayClient(os.environ["GATEWAY_URL"], os.environ[key], 30)


def context(session, tenant):
    data = session.request("GET", "/api/v1/system/auth/context", (200,)).payload
    check(data["principal"]["type"] == "user" and data["context"]["type"] == "tenant"
          and data["context"]["tenant_id"] == str(tenant), "expected tenant user session")
    return data["principal"]["id"], data["authorization"]["role_assignments"]


def seed_geoparquet(directory):
    import pyarrow as arrow
    import pyarrow.parquet as parquet

    points = [(1, 112.5, 28.25), (2, 113.25, 29.5)]
    geometry = [struct.pack("<BIdd", 1, 1, x, y) for _, x, y in points]
    crs = {
        "type": "GeographicCRS", "name": "WGS 84", "id": {"authority": "EPSG", "code": 4326},
        "datum": {"type": "GeodeticReferenceFrame", "name": "World Geodetic System 1984",
                  "ellipsoid": {"name": "WGS 84", "semi_major_axis": 6378137, "inverse_flattening": 298.257223563}},
        "coordinate_system": {"subtype": "ellipsoidal", "axis": [
            {"name": "Geodetic latitude", "abbreviation": "Lat", "direction": "north", "unit": "degree"},
            {"name": "Geodetic longitude", "abbreviation": "Lon", "direction": "east", "unit": "degree"},
        ]},
    }
    metadata = {"version": "1.1.0", "primary_column": "shape",
                "columns": {"shape": {"encoding": "WKB", "geometry_types": ["Point"],
                                      "bbox": [112.5, 28.25, 113.25, 29.5], "crs": crs}}}
    table = arrow.table({"feature_id": [p[0] for p in points], "shape": geometry})
    table = table.replace_schema_metadata({b"geo": json.dumps(metadata).encode()})
    path = Path(directory, GEOPARQUET)
    path.parent.mkdir(parents=True)
    parquet.write_table(table, path)
    check(parquet.read_table(path).equals(table, check_metadata=True), "invalid generated GeoParquet fixture")
    data = path.read_bytes()
    first, last = 32, 95
    check(len(data) > last, "generated GeoParquet must contain the complete acceptance byte range")
    write("geoparquet-source.json", {"sha256": hashlib.sha256(data).hexdigest(), "bytes": len(data),
                                    "points": points, "range": {"first": first, "last": last,
                                    "sha256": hashlib.sha256(data[first:last + 1]).hexdigest()}})


def seed_parquet_append():
    import pyarrow as arrow
    import pyarrow.parquet as parquet

    data = arrow.table({"station": [f"sample-third-{index:02d}" for index in range(1, 21)]})
    parquet.write_table(data, private("dataset-append.parquet"))


def parquet_inventory():
    if os.environ.get("ADDP_ONLINE_ICEBERG_STORAGE", "minio") == "rustfs":
        listing = ElementTree.parse(sys.stdin).getroot()
        check(listing.findtext("{*}IsTruncated") == "false", "RustFS fixture inventory was truncated")
        objects = [{"key": entry.findtext("{*}Key"), "size": int(entry.findtext("{*}Size"))}
                   for entry in listing.findall("{*}Contents")]
        independent = {NEIGHBOR.removeprefix(f"{BUCKET}/")}
        details = {}
        expected = independent
    else:
        objects = [json.loads(line) for line in sys.stdin]
        check(all(entry["status"] == "success" for entry in objects), "MinIO object inventory failed")
        independent = SINGLE_FILES
        details = {"dataset_parts": sorted(PARTS), "geoparquet": GEOPARQUET}
        expected = independent | PARTS | {GEOPARQUET}
    parquet = {entry["key"] for entry in objects if entry["key"].endswith(".parquet") and entry["size"] > 0}
    table = read("table.json")
    data_prefixes = {table["metadata"].removeprefix(f"s3://{BUCKET}/").split("/metadata/")[0] + "/data/"}
    # S3 inventory keys are bucket-relative. Keep the same shape as the
    # metadata-derived observations prefix above, otherwise the Decimal table
    # shards are reported as unrelated Parquet files.
    decimal_prefix = "warehouse/science/decimal_stats/data/"
    observations_files = {key for key in parquet if any(key.startswith(prefix) for prefix in data_prefixes)}
    decimal_files = {key for key in parquet if key.startswith(decimal_prefix)}
    ice_files = observations_files | decimal_files
    check(len(observations_files) >= 1 and parquet == expected | ice_files,
          f"unexpected physical Parquet inventory: {sorted(parquet)}")
    write("parquet-inventory.json", {"independent": sorted(independent),
                                      "iceberg_data_files": sorted(observations_files),
                                      "decimal_data_files": sorted(decimal_files),
                                      **details})


def scan_parquet(admin, store, catalog, catalog_scan):
    # Authorization inventory is engine-wide for the qualified tenant administrator.
    # It includes identities without a consumer DataItem grant.
    scan = API.wait_for_scan(admin, store, time.monotonic() + 180)
    store_path = f"/api/v1/system/engines/{store}/data-items"
    listed = admin.request("GET", store_path, (200,)).payload
    inventory = read("parquet-inventory.json")
    layouts = {f"{BUCKET}/{key}": "single" for key in inventory["independent"]}
    layouts[f"{BUCKET}/{DATASET}"] = "whole"
    layouts[f"{BUCKET}/{inventory['geoparquet']}"] = "single"
    items = {item["full_name"]: item for item in listed["data"]}
    check(listed["total"] == len(listed["data"]) == len(layouts) and items.keys() == layouts.keys(),
          f"unexpected MinIO DataItem identities: {sorted(items)} (total={listed['total']})")

    catalog_items = admin.request("GET", f"/api/v1/system/engines/{catalog}/data-items", (200,)).payload
    catalog_names = [(item["full_name"], item["item_type"]) for item in catalog_items["data"]]
    expected_catalog_names = {(FULL_NAME, "table"), (DECIMAL_NAME, "table")}
    check(1 <= catalog_items["total"] <= 2 and set(catalog_names) <= expected_catalog_names and
          (FULL_NAME, "table") in set(catalog_names),
          "Iceberg Catalog must contain only declared native tables")

    data_items = []
    for name, layout in sorted(layouts.items()):
        item = items[name]
        fingerprint = hashlib.sha256(f"{store}:{name}".encode()).hexdigest()
        check(item["item_type"] == "object" and item["item_fingerprint"] == fingerprint,
              f"invalid MinIO DataItem identity for {name}")
        facts = admin.request("GET", f"{store_path}/{fingerprint}/authorization-facts", (200,)).payload
        boundary = facts["boundary"]
        check(facts["basis_state"] == "complete" and facts["full_name"] == name and boundary["layout"] == layout,
              f"invalid {layout} authorization facts for {name}")
        if layout == "whole":
            metadata = boundary["metadata_target"]
            scope = facts["whole_table_read"]["scope"]
            check(metadata["data_type"] == "table" and metadata["format"] == scope["format"] == "parquet" and
                  scope["root"]["segments"][-1] == {"term": "prefix", "kind": "prefix", "name": DATASET},
                  "Parquet dataset did not get one table scope at the partition root")
        else:
            check(facts["native_object_format"] == "parquet", f"invalid standalone Parquet format for {name}")
        data_items.append({"full_name": name, "layout": layout, "format": "parquet", "fingerprint": fingerprint})
    write("parquet-scan.json", {"minio_engine_id": store, "minio_scan": scan,
                               "iceberg_engine_id": catalog, "iceberg_scan": catalog_scan,
                               "objects": inventory, "minio_data_items": data_items,
                               "iceberg_tables": [FULL_NAME, DECIMAL_NAME], "iceberg_data_items": catalog_items["total"]})
    print("Verified MinIO: two independent Parquet items, one partitioned item, one GeoParquet item, no Iceberg duplicate")


def prepare():
    tenant = int(os.environ["ADDP_ONLINE_TEST_TENANT_ID"])
    check(tenant > 1, "nondefault tenant required")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    recipient, roles = context(user, tenant)
    check({p for role in roles for p in role["permissions"]} == PERMISSIONS, "unexpected consumer permissions")
    issuer, roles = context(admin, tenant)
    check(issuer != recipient and {REG.SOURCE_INITIALIZER_ROLE, "tenant.infrastructure_administrator"} <=
          {role["role_key"] for role in roles}, "separate warehouse administrator required")

    def register(name, kind, info):
        return REG.register_engine(admin.base_url, admin.token, {"name": name, "engine_type": kind,
            "engine_origin": "general", "description": "Disposable Iceberg browser acceptance", "connection_info": info})

    storage = read("storage.json")
    provider = storage["provider"]
    store_name = {"minio": "IcebergMinIO", "rustfs": "IcebergRustFS"}[provider]
    store = register(store_name, provider, storage["connection"])
    cluster = register("IcebergSpark", "spark", {"host": "127.0.0.1", "port": 7077, "web_ui_url": "http://127.0.0.1:18080"})
    reader = read("reader.json")
    draft = {
        "store": store, "store_name": store_name, "storage_provider": provider,
        "cluster": cluster, "recipient": recipient, "tenant": str(tenant), "issuer": issuer,
        "catalog": {"catalog_uri": read("catalog-proxy.json")["uri"], "client_id": reader["client_id"],
                    "client_secret": reader["client_secret"], "oauth_scope": "PRINCIPAL_ROLE:table_reader",
                    "warehouse": BUCKET, "bucket": BUCKET, "prefix": "warehouse"},
    }
    # Scan only the actual data shard before binding, independent of Iceberg manifests.
    inventory = read("parquet-inventory.json")
    shard, = inventory["iceberg_data_files"]
    name = f"{BUCKET}/{shard}"
    locator = f"addp://engine/{store}/path/{quote(name, safe='/')}?type=object"
    neighbors = [f"addp://engine/{store}/path/{BUCKET}/{quote(key, safe='/')}?type=object"
                 for key in inventory["independent"]]
    scan = API.wait_for_scan(admin, store, time.monotonic() + 180, targets=[locator, *neighbors])
    fingerprint = hashlib.sha256(f"{store}:{name}".encode()).hexdigest()
    facts = admin.request("GET", f"/api/v1/system/engines/{store}/data-items/{fingerprint}/authorization-facts", (200,)).payload
    check(facts["full_name"] == name and facts["item_type"] == "object" and facts["basis_state"] == "complete"
          and facts["boundary"]["layout"] == "single" and facts["native_object_format"] == "parquet",
          "pre-existing source must be the scanned Iceberg data shard")
    target = facts["boundary"]["native_target"]
    before_grant = expect_hidden_preview(user, locator)
    grant = grant_read(admin, user, store, recipient, target, facts)
    item = API.find_item(user, store, name, "object")
    check(item["fingerprint"] == fingerprint, "physical source identity differs from the granted shard")
    locator += "&item_id=" + str(item["id"])
    rows = preview_shard(user, locator)
    store_items = admin.request("GET", f"/api/v1/system/engines/{store}/data-items", (200,)).payload["data"]
    neighbor_ids = {item["full_name"]: item["item_fingerprint"] for item in store_items
                    if item["full_name"] in {f"{BUCKET}/{key}" for key in inventory["independent"]}}
    check(len(neighbor_ids) == len(neighbors), "neighboring Parquet items missing before Catalog binding")
    neighbor_facts = admin.request("GET",
        f"/api/v1/system/engines/{store}/data-items/{neighbor_ids[NEIGHBOR]}/authorization-facts", (200,)).payload
    neighbor_grant = grant_read(admin, user, store, recipient, neighbor_facts["boundary"]["native_target"],
                                neighbor_facts, file=NEIGHBOR_GRANT)
    neighbor_locator = f"addp://engine/{store}/path/{NEIGHBOR}?type=object"
    preview_shard(user, neighbor_locator, ["sample-sales"])
    draft["source"] = {
        "name": name, "locator": locator, "scan": scan, "fingerprint": fingerprint, "grant": grant,
        "rows": rows, "preview_before_grant_http": before_grant, "neighbors": neighbor_ids,
        "neighbor_locator": neighbor_locator, "neighbor_grant": neighbor_grant,
        "neighbor_name": NEIGHBOR, "neighbor_prefix": NEIGHBOR.removeprefix(f"{BUCKET}/").rsplit("/", 1)[0],
    }
    write("cutover.json", draft)


def preview_shard(user, locator, expected=EXPECTED_STATIONS):
    columns, rows = API.preview_rows(user, locator)
    check(columns == ["station"] and sorted(row["station"] for row in rows) == expected,
          "ordinary user received unexpected Parquet preview rows")
    return len(rows)


def expect_hidden_preview(user, locator):
    query = urlencode({"locator": locator, "page": 1, "page_size": 100})
    reply = user.request("GET", f"/api/v1/manager/preview?{query}", (404,))
    check(reply.payload.get("data") is None, "hidden physical DataItem returned preview data")
    return reply.status


def issue_item_grant(admin, engine, recipient, target, facts, *, action, file, statuses=(201,)):
    command = str(uuid.uuid4())
    body = {"request_id": command, "catalog_path": target, "item_fingerprint": facts["item_fingerprint"],
            "expected_boundary_hash": facts["boundary_hash"], "recipient_type": "user", "recipient_id": recipient,
            "action": action, "expiry_mode": "until_revoked", "reason": "Disposable Iceberg browser acceptance"}
    write(file, {"engine": engine, "request": command, "target": target})
    reply = admin.request("POST", f"/api/v1/system/engines/{engine}/access_grants", statuses, body)
    if reply.status != 201:
        return reply
    receipt = reply.payload
    check(receipt["request_id"] == command and receipt["recipient_id"] == recipient and
          receipt["action"] == action and receipt["item_fingerprint"] == facts["item_fingerprint"] and
          receipt["boundary_hash"] == facts["boundary_hash"], "grant receipt mismatch")
    return reply


def grant_read(admin, user, engine, recipient, target, facts, *, file="grant.json"):
    user.request("POST", CHECK_PATH, (403,), {"targets": [target]})
    reply = issue_item_grant(admin, engine, recipient, target, facts, action="read", file=file)
    user.request("POST", CHECK_PATH, (200,), {"targets": [target]})
    return reply.payload["request_id"]


def prepare_parquet_dataset():
    draft = read("cutover.json")
    scan = read("parquet-scan.json")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    store, full_name = scan["minio_engine_id"], f"{BUCKET}/{DATASET}"
    dataset, = [item for item in scan["minio_data_items"] if item["layout"] == "whole"]
    check(dataset["full_name"] == full_name and dataset["format"] == "parquet", "expected a single Parquet dataset")
    fingerprint = dataset["fingerprint"]
    facts = admin.request("GET", f"/api/v1/system/engines/{store}/data-items/{fingerprint}/authorization-facts", (200,)).payload
    binding = facts["whole_table_read"]
    scope = binding["scope"]
    check(binding["item_fingerprint"] == fingerprint and scope["format"] == "parquet" and
          scope["root"] == facts["boundary"]["metadata_target"]["target"], "wrong read boundary for the scanned dataset")
    reply = issue_item_grant(admin, store, draft["recipient"], scope["root"], binding, action="read", file=DATASET_GRANT,
                             statuses=(201, 400, 403, 404, 409, 503))
    case = {"scan": scan["minio_scan"], "engine_id": store, "full_name": full_name, "fingerprint": fingerprint,
            "layout": dataset["layout"], "parts": scan["objects"]["dataset_parts"],
            "grant_http": reply.status, "read_boundary_hash": binding["boundary_hash"]}
    if reply.status == 201:
        check(reply.payload["scope"] == scope, "Grant scope differs from the approved dataset")
        user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
        item = API.find_item(user, store, full_name, "object")
        check(item["fingerprint"] == fingerprint and item["scanned_at"], "ordinary user's dataset identity differs from the scan")
        case.update({"grant": reply.payload["request_id"], "item_id": item["id"],
                     "scanned_at": item["scanned_at"],
                     "locator": f"addp://engine/{store}/path/{full_name}?type=object&item_id={item['id']}",
                     "neighbor_locator": f"addp://engine/{store}/path/{BUCKET}/{DATASET_NEIGHBOR}?type=object"})
    else:
        case["grant_error_code"] = reply.payload.get("error_code")
    write("parquet-dataset-case.json", case)


def append_parquet_dataset():
    sample = read("parquet-dataset-case.json")
    compose = ["docker", "compose", "--env-file", "/dev/null", "-p", os.environ["ADDP_ONLINE_ICEBERG_COMPOSE_PROJECT"],
               "-f", str(private("compose.json"))]
    staged = "/tmp/addp-dataset-append.parquet"
    object_ref = f"fixture/{BUCKET}/{APPENDED_PART}"
    subprocess.run([*compose, "cp", str(private("dataset-append.parquet")), "minio:" + staged], check=True, stdout=subprocess.DEVNULL)
    subprocess.run([*compose, "exec", "-T", "minio", "mc", "cp", staged, object_ref],
                   check=True, stdout=subprocess.DEVNULL)
    physical = json.loads(subprocess.check_output([*compose, "exec", "-T", "minio", "mc", "stat", "--json", object_ref], text=True))
    check(physical.get("status") == "success" and physical["size"] > 0, "third Parquet part is missing")

    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    item = API.find_item(user, sample["engine_id"], sample["full_name"], "object")
    check(item["id"] == sample["item_id"] and item["fingerprint"] == sample["fingerprint"] and
          item["scanned_at"] == sample["scanned_at"], "the DataItem changed or was scanned again")
    grant = read(DATASET_GRANT)
    rules = user.request("POST", CHECK_PATH, (200,), {"targets": [grant["target"]]})
    query = urlencode({"recipient_type": "user", "recipient_id": read("cutover.json")["recipient"],
                       "catalog_path": json.dumps(grant["target"])})
    result = admin.request("GET", f"/api/v1/system/engines/{grant['engine']}/access_grants/history?{query}", (200,)).payload
    check(result["total"] == len(result["data"]) == 1, "expected exactly one original dataset Grant")
    granted, = result["data"]
    check(granted["request_id"] == grant["request"] == sample["grant"] and granted["action"] == "read" and
          granted["item_fingerprint"] == item["fingerprint"] and granted["revocation"] is None and
          granted["boundary_hash"] == sample["read_boundary_hash"], "dataset Grant changed after append")
    write("parquet-dataset-append.json", {"part": APPENDED_PART, "object_bytes": physical["size"],
                                         "item_id": item["id"], "fingerprint": item["fingerprint"],
                                         "scanned_at": item["scanned_at"], "grant": granted["request_id"],
                                         "system_read_http": rules.status})


def grant_dataset_neighbor():
    draft = read("cutover.json")
    sample = read("parquet-dataset-case.json")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    store, full_name = sample["engine_id"], f"{BUCKET}/{DATASET_NEIGHBOR}"
    fingerprint = draft["source"]["neighbors"][full_name]
    facts = admin.request("GET", f"/api/v1/system/engines/{store}/data-items/{fingerprint}/authorization-facts", (200,)).payload
    check(facts["full_name"] == full_name and facts["boundary"]["layout"] == "single" and
          facts["native_object_format"] == "parquet" and fingerprint != sample["fingerprint"], "expected a separate adjacent Parquet file")
    grant = grant_read(admin, user, store, draft["recipient"], facts["boundary"]["native_target"], facts, file=DATASET_NEIGHBOR_GRANT)
    write("parquet-dataset-neighbor.json", {"full_name": full_name, "fingerprint": fingerprint, "grant": grant})


def resolve_conflict():
    draft = read("cutover.json")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    engines = admin.request("GET", "/api/v1/system/engines?engine_type=iceberg_rest", (200,)).payload
    check(not engines, "a rejected binding must leave no Iceberg Engine")
    source = draft["source"]
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    rows = preview_shard(user, source["locator"])
    preserved = observe_preserved_grant(admin, user, draft["recipient"], read("grant.json"),
                                        source["grant"], source["fingerprint"])
    revoke()
    hidden = expect_hidden_preview(user, source["locator"])
    neighbor_rows = preview_shard(user, source["neighbor_locator"], ["sample-sales"])
    write("resolved-conflict.json", {"rows_after_conflict": rows, "no_catalog_after_registration_conflict": True,
                                    "physical_grant_after_conflict_http": preserved, "revoked_physical_grant": source["grant"],
                                    "physical_grant_check_http": 403, "physical_preview_after_revoke_http": hidden,
                                    "neighbor_after_revoke_rows": neighbor_rows})


def scanned_table(admin, engine, name, table_uuid):
    fingerprint = hashlib.sha256(f"{engine}:{name}".encode()).hexdigest()
    facts = admin.request("GET", f"/api/v1/system/engines/{engine}/data-items/{fingerprint}/authorization-facts", (200,)).payload
    *namespaces, leaf = name.split("/")
    target = {"engine_id": engine, "version": "catalog.path/v1", "segments": [
        {"term": "server", "kind": "server", "name": ""},
        *({"term": "namespace", "kind": "namespace", "name": part} for part in namespaces),
        {"term": "table", "kind": "table", "name": leaf}]}
    expected = {"table_uuid": table_uuid, "full_name": name, "engine_id": str(engine),
                "item_type": "table", "basis_state": "complete", "item_fingerprint": fingerprint,
                "boundary": {"layout": "single", "native_target": target}}
    check(all(facts.get(k) == v for k, v in expected.items()), f"scanned table differs from Polaris: {name}")
    return facts


def complete_binding(engine):
    draft = read("cutover.json")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    store = draft["store"]
    selected = admin.request("GET", f"/api/v1/system/engines/{engine}", (200,)).payload
    selected = selected.get("data", selected)
    bound_storage = admin.request("GET", f"/api/v1/system/engines/{store}", (200,)).payload
    bound_storage = bound_storage.get("data", bound_storage)
    check(selected["name"] == "IcebergLake" and selected["engine_type"] == "iceberg_rest" and
          selected["connection_info"]["storage_engine_id"] == store and
          selected["connection_info"]["bucket"] == BUCKET and selected["connection_info"]["prefix"] == "warehouse" and
          bound_storage["engine_type"] == draft["storage_provider"] and bound_storage["name"] == draft["store_name"],
          "Catalog did not bind the selected warehouse storage engine")
    reader = read("reader.json")
    scan = API.wait_for_scan(admin, engine, time.monotonic() + 180)
    facts = scanned_table(admin, engine, FULL_NAME, reader["table_uuid"])
    target, fingerprint = facts["boundary"]["native_target"], facts["item_fingerprint"]
    transition = {"catalog_engine": engine, "storage_engine": store, "storage_provider": draft["storage_provider"],
                  "bucket": BUCKET, "prefix": "warehouse"}
    source = draft["source"]
    if draft["storage_provider"] == "minio":
        scan_parquet(admin, store, engine, scan)
        parquet_scan = read("parquet-scan.json")
        rescan = parquet_scan["minio_scan"]
        restored = {item["full_name"]: item["fingerprint"] for item in parquet_scan["minio_data_items"]}
    else:
        rescan = API.wait_for_scan(admin, store, time.monotonic() + 180)
        listed = admin.request("GET", f"/api/v1/system/engines/{store}/data-items", (200,)).payload
        check(listed["total"] == 1 and [(item["full_name"], item["item_type"]) for item in listed["data"]] ==
              [(NEIGHBOR, "object")], "RustFS must retain only the independent Parquet DataItem")
        restored = {item["full_name"]: item["item_fingerprint"] for item in listed["data"]}
    hidden = expect_hidden_preview(user, source["locator"])
    neighbor_rows = preview_shard(user, source["neighbor_locator"], ["sample-sales"])
    check(all(restored.get(name) == fp for name, fp in source["neighbors"].items()),
          "warehouse transition changed the neighboring Parquet identities")
    transition.update({
        "old_scan": source["scan"], "physical_scan_after_binding": rescan,
        "physical_source": source["name"], "physical_fingerprint": source["fingerprint"],
        "rows_before_conflict": source["rows"], "neighbor_fingerprints": source["neighbors"],
        "preview_before_grant_http": source["preview_before_grant_http"], "neighbor_grant": source["neighbor_grant"],
        "physical_preview_after_rescan_http": hidden, "neighbor_after_rescan_rows": neighbor_rows,
        **read("resolved-conflict.json"),
    })
    metadata = issue_item_grant(admin, engine, draft["recipient"], target, facts,
                                action="metadata_read", file=TABLE_METADATA_GRANT)
    command = grant_read(admin, user, engine, draft["recipient"], target, facts)
    write("binding-transition.json", transition)
    item = API.find_item(user, engine, FULL_NAME, "table")
    check(item["fingerprint"] == fingerprint, "visible item identity mismatch")
    engines = user.request("GET", "/api/v1/develop/engines", (200,)).payload
    ducks = [e for e in engines if e["engine_type"] == "duckdb"]
    check(len(ducks) == 1, "expected one built-in DuckDB target")
    write("case.json", {"metadata_grant": metadata.payload["request_id"], "scanned_at": item["scanned_at"],
                        "engine": engine, "cluster": draft["cluster"], "duck": ducks[0]["id"], "duck_name": ducks[0]["name"],
                        "principal": draft["recipient"], "tenant": draft["tenant"], "scan": scan, "uuid": reader["table_uuid"], "grant": command,
                        "item_id": item["id"], "item_fingerprint": fingerprint, "boundary_hash": facts["boundary_hash"],
                        "permissions": sorted(PERMISSIONS), "locator": API.build_item_locator(engine, item)})


def prepare_decimal():
    draft = read("cutover.json")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    engine = read("case.json")["engine"]
    scan = API.wait_for_scan(admin, engine, time.monotonic() + 180,
                             targets=[f"addp://engine/{engine}/path/science/decimal_stats?type=table"])
    fingerprint = hashlib.sha256(f"{engine}:{DECIMAL_NAME}".encode()).hexdigest()
    facts = admin.request("GET", f"/api/v1/system/engines/{engine}/data-items/{fingerprint}/authorization-facts", (200,)).payload
    check(facts["full_name"] == DECIMAL_NAME and facts["item_type"] == "table" and
          facts["basis_state"] == "complete", "missing Decimal DataItem")
    target = facts["boundary"]["native_target"]
    observed = facts.get("boundary", {}).get("native_target", {})
    grant = grant_read(admin, user, engine, draft["recipient"], target, facts, file="decimal-grant.json")
    item = API.find_item(user, engine, DECIMAL_NAME, "table")
    write("decimal-case.json", {"engine": engine, "table": DECIMAL_NAME, "item_id": item["id"],
                                "item_fingerprint": fingerprint, "table_uuid": facts.get("table_uuid"),
                                "boundary_hash": facts["boundary_hash"], "grant": grant,
                                "target": target, "scan": scan, "native_target": observed})


def revoke_decimal():
    sample = read("decimal-case.json")
    status = revoke(file="decimal-grant.json")
    write("decimal-revocation.json", {"grant": sample["grant"], "system_after_revoke_http": status})


def observe_preserved_grant(admin, user, recipient, grant, request_id, fingerprint):
    query = urlencode({"recipient_type": "user", "recipient_id": recipient,
                       "catalog_path": json.dumps(grant["target"])})
    history = admin.request("GET", f"/api/v1/system/engines/{grant['engine']}/access_grants/history?{query}", (200,)).payload
    check(history["total"] == len(history["data"]) == 1, "expected exactly one original Grant")
    current, = history["data"]
    check(current["request_id"] == grant["request"] == request_id and current["action"] == "read" and
          current["item_fingerprint"] == fingerprint and current["revocation"] is None,
          "original read Grant changed")
    return user.request("POST", CHECK_PATH, (200,), {"targets": [grant["target"]]}).status


def verify_edit_conflict():
    draft = read("cutover.json")
    source = draft["source"]
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    decision = observe_preserved_grant(admin, user, draft["recipient"], read(NEIGHBOR_GRANT),
                                       source["neighbor_grant"], source["neighbors"][NEIGHBOR])
    rows = preview_shard(user, source["neighbor_locator"], ["sample-sales"])
    write("edit-conflict-target.json", {"target_grant": source["neighbor_grant"], "target_grant_revoked": False,
                                        "target_system_read_http": decision, "target_preview_rows": rows})


def write_iceberg_fixture(operation):
    storage = read("storage.json")["connection"]
    control = read("catalog-control.json")
    env = {**online_browser.select(os.environ, online_browser.RUNTIME), "AWS_ACCESS_KEY_ID": storage["access_key"], "AWS_SECRET_ACCESS_KEY": storage["secret_key"],
           "POLARIS_TEST_URI": control["uri"], "POLARIS_BOOTSTRAP_SECRET": control["secret"],
           "POLARIS_TEST_STORAGE_ENDPOINT": "http://" + storage["endpoint"]}
    with private(f"{operation}-seed.log").open("x") as log:
        result = subprocess.run(["docker", "compose", "-p", control["project"],
            "-f", str(private("compose.json")), "exec", "-T",
            *[flag for key in ("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "POLARIS_TEST_URI",
                              "POLARIS_BOOTSTRAP_SECRET", "POLARIS_TEST_STORAGE_ENDPOINT") for flag in ("-e", key)],
            "spark-master", "sh", "-ec", 'jars=$(find /tmp/iceberg-jars -name "*.jar" | paste -sd, -); '
            'exec /opt/spark/bin/spark-submit --jars "$jars" /tmp/iceberg-table-seed.py "$1"', '_', operation],
            env=env, stdout=log, stderr=subprocess.STDOUT, timeout=120)
    if result.returncode != 0:
        import re
        types = sorted(set(re.findall(r"\b[\w.]+(?:Exception|Error)\b",
                                      private(f"{operation}-seed.log").read_text(errors="replace"))))
        raise RuntimeError(f"isolated {operation} Spark writer failed: {types[:20]}")


def append_iceberg():
    spark = import_module("scripts.test.spark-online-evidence")
    master = spark.application_snapshot("http://127.0.0.1:18080")
    app = spark.completed_application(master, read("spark-before.json"), "ADDP Iceberg table read")
    write("spark-baseline.json", {"id": app["id"], "apps": sorted(spark.application_ids(master))})
    write_iceberg_fixture("append")
    polaris_lifecycle("observe-append", "append-versions.json")
    sample, versions = read("case.json"), read("append-versions.json")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    item = API.find_item(user, sample["engine"], FULL_NAME, "table")
    check(versions["table_uuid"] == sample["uuid"] and item["id"] == sample["item_id"] and
          item["fingerprint"] == sample["item_fingerprint"] and item["scanned_at"] == sample["scanned_at"] and
          item["scanned_at"], "append changed the Iceberg identity or rescanned the table")
    target = read("grant.json")
    check(target["request"] == sample["grant"], "append replaced the original read Grant")
    user.request("POST", CHECK_PATH, (200,), {"targets": [target["target"]]})


def stage_lifecycle():
    write_iceberg_fixture("lifecycle")
    polaris_lifecycle("stage-lifecycle", "lifecycle-versions.json")
    sample = read("case.json")
    scan, facts = lifecycle_scan()
    check(facts["table_uuid"] == sample["uuid"], "staging changed the logical table UUID")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    grant = grant_read(admin, user, sample["engine"], sample["principal"], facts["boundary"]["native_target"],
                       facts, file=LIFECYCLE_GRANT)
    item = API.find_item(user, sample["engine"], FULL_NAME, "table")
    check(item["fingerprint"] == facts["item_fingerprint"], "authorized DataItem differs from the staged table")
    write("lifecycle-case.json", {"grant": grant, "scan": scan, "locator": API.build_item_locator(sample["engine"], item)})


def lifecycle_scan():
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    engine = read("case.json")["engine"]
    scan = API.wait_for_scan(admin, engine, time.monotonic() + 180)
    fingerprint = hashlib.sha256(f"{engine}:{FULL_NAME}".encode()).hexdigest()
    facts = admin.request("GET", f"/api/v1/system/engines/{engine}/data-items/{fingerprint}/authorization-facts", (200,)).payload
    check(facts["basis_state"] == "complete" and facts["item_fingerprint"] == fingerprint, "missing exact scanned table")
    return scan, facts


def replace_lifecycle():
    polaris_lifecycle("replace-lifecycle", "replacement.json")
    scan, facts = lifecycle_scan()
    original = read(LIFECYCLE_GRANT)
    state = read("replacement.json")
    check(facts["table_uuid"] == state["new_uuid"] and state["old_uuid"] == read("case.json")["uuid"],
          "Meta did not observe the replacement UUID")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    boundary = facts["boundary"]["native_target"]
    check(boundary == original["target"], "replacement changed the logical path")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    filters = urlencode({"recipient_type": "user", "recipient_id": read("case.json")["principal"],
                         "catalog_path": json.dumps(boundary)})
    history = admin.request("GET", f"/api/v1/system/engines/{original['engine']}/access_grants/history?{filters}", (200,)).payload
    old, = [row for row in history["data"] if row["request_id"] == original["request"]]
    check(old["revocation"] is None and old["boundary_hash"] != facts["boundary_hash"], "original Grant must remain on the old boundary")
    denied = user.request("POST", CHECK_PATH, (403,), {"targets": [boundary]}).status
    locator = urlsplit(read("lifecycle-case.json")["locator"])
    query = urlencode([(key, value) for key, value in parse_qsl(locator.query) if key != "item_id"])
    write("replacement-observed.json", {**state, "scan": scan, "old_grant": original["request"],
          "old_grant_revoked": False, "system_http": denied, "locator": locator._replace(query=query).geturl()})


def grant_replacement():
    observed = read("replacement-observed.json")
    sample = read("case.json")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    fingerprint = hashlib.sha256(f"{sample['engine']}:{FULL_NAME}".encode()).hexdigest()
    facts = admin.request("GET", f"/api/v1/system/engines/{sample['engine']}/data-items/{fingerprint}/authorization-facts", (200,)).payload
    check(facts["table_uuid"] == observed["new_uuid"], "replacement generation changed before control grant")
    # The denial assertions completed while the old Grant was still present.
    # Retire it explicitly before creating a new Grant for the same relation.
    after_revoke = revoke(file=LIFECYCLE_GRANT)
    grant = grant_read(admin, client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN"), sample["engine"], sample["principal"],
                       facts["boundary"]["native_target"], facts, file=REPLACEMENT_GRANT)
    write("replacement-granted.json", {"new_grant": grant, "system_after_old_grant_revoked_http": after_revoke})


def issue_node(phase):
    sample, draft = read("case.json"), read("cutover.json")
    engine = sample["engine"]
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    if phase == "direct":
        # Finish the exact-table control before any node can confer access.
        revoke(file=REPLACEMENT_GRANT)
        spark = import_module("scripts.test.spark-online-evidence")
        master = spark.application_snapshot("http://127.0.0.1:18080")
        app = spark.completed_application(master, read("spark-before-filter.json")["apps"], "ADDP Iceberg table read")
        write("spark-before-node.json", {"id": app["id"], "apps": sorted(spark.application_ids(master))})
        name, generation = FULL_NAME, read("replacement.json")["new_uuid"]
    else:
        name = {"recursive": "science/nested/observations", "root": "outside/observations"}[phase]
        generation = read("namespace-future.json")[name]
    target = scanned_table(admin, engine, name, generation)["boundary"]["native_target"]
    scope = dict(target, segments=target["segments"][:1 if phase == "root" else 2])
    user.request("POST", CHECK_PATH, (403,), {"targets": [target]})
    command = str(uuid.uuid4())
    body = dict(request_id=command, catalog_path=scope, node_recursive=phase != "direct", action="read",
                recipient_type="user", recipient_id=sample["principal"], expiry_mode="until_revoked",
                reason=f"Disposable Iceberg {phase} scope")
    if phase == "root":
        expires = datetime.now(timezone.utc).replace(microsecond=0) + timedelta(seconds=120)
        body.update(expiry_mode="at_time", expires_at=expires.isoformat())
    # Exclusive journal before dispatch also covers a lost creation response.
    write(NODE_GRANT, dict(engine=engine, request=command, phase=phase, target=target, expires_at=body.get("expires_at")))
    receipt = admin.request("POST", f"/api/v1/system/engines/{engine}/access_grants", (201,), body).payload
    check(all(receipt.get(k) == body[k] for k in ("request_id", "catalog_path", "action", "recipient_type",
                                                 "recipient_id", "expiry_mode"))
          and receipt.get("node_recursive") is body["node_recursive"] and receipt.get("engine_id") == str(engine)
          and receipt.get("operator_principal_id") == draft["issuer"] and receipt.get("approval_mode") == "independent"
          and not receipt.get("item_fingerprint") and not receipt.get("boundary_hash") and not receipt.get("revocation"),
          f"unexpected Iceberg {phase} scope or participants")
    if phase == "root":
        check(datetime.fromisoformat(receipt["expires_at"]) == expires, "unexpected Iceberg root expiry")
    user.request("POST", CHECK_PATH, (200,), {"targets": [target]})
    write(f"node-{phase}.json", dict(request_id=command, scope=scope, recursive=body["node_recursive"],
                                    expires_at=body.get("expires_at"), table_uuid=generation))


def seed_node(phase):
    pending = read(NODE_GRANT)
    check(pending["phase"] == phase, "new Iceberg tables must follow the intended Grant")
    operation = {"direct": "namespace-future", "root": "root-future"}[phase]
    write_iceberg_fixture(operation)
    polaris_lifecycle(operation, operation + ".json")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    engine = pending["engine"]
    scan = API.wait_for_scan(admin, engine, time.monotonic() + 180)
    tables = {FULL_NAME: read("replacement.json")["new_uuid"],
              DECIMAL_NAME: read("decimal-case.json")["table_uuid"],
              **read("namespace-future.json")}
    if phase == "root":
        tables.update(read("root-future.json"))
    check(len(set(tables.values())) == len(tables), "expected distinct Iceberg table UUIDs")
    for name, generation in tables.items():
        scanned_table(admin, engine, name, generation)
    listed = admin.request("GET", f"/api/v1/system/engines/{engine}/data-items", (200,)).payload
    check(listed["total"] == len(tables) and {row["full_name"] for row in listed["data"]} == set(tables),
          "unexpected table inventory under the Polaris reader role")
    evidence = dict(scan=scan, tables=tables, request_id=pending["request"])
    if phase == "root":
        source = read("cutover.json")["source"]
        user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
        evidence.update(physical_http=expect_hidden_preview(user, source["locator"]),
                        neighbor_rows=preview_shard(user, source["neighbor_locator"], ["sample-sales"]))
    write(f"node-{phase}-scan.json", evidence)


def finish_node(phase, *, cleanup=False):
    grant = read(NODE_GRANT)
    check(grant["phase"] == phase, "unexpected pending Iceberg Grant")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    targets = {"targets": [grant["target"]]}
    expires = datetime.fromisoformat(grant["expires_at"]) if grant["expires_at"] else None
    if expires and not cleanup:
        time.sleep(max(0, (expires - datetime.now(timezone.utc)).total_seconds() + 1))
        # Prove loss of access before sending any revocation request.
        user.request("POST", CHECK_PATH, (403,), targets)
    statuses = (409,) if expires else (200,)
    if cleanup:
        statuses = (200, 404, 409) if expires else (200, 404)
    reply = admin.request("POST", f"/api/v1/system/engines/{grant['engine']}/access_grants/{grant['request']}/revoke",
                          statuses, {"reason": "Disposable Iceberg node acceptance finished"})
    observed = user.request("POST", "/api/v1/system/engine-access/metadata-checks/meta-query", (200,), targets).payload
    check(observed["targets"] == [dict(target=grant["target"], visible=False)], "Iceberg table still visible")
    if reply.status == 409:
        check(expires and reply.payload.get("error_code") == "engine_access_grant_expired"
              and datetime.fromisoformat(observed["observed_at"]) >= expires, "missing System expiry proof")
    elif reply.status == 200:
        check(reply.payload["request_id"] == grant["request"] and reply.payload["revoked_request_ids"] == [grant["request"]],
              "unexpected Iceberg node revocation")
    denied = user.request("POST", CHECK_PATH, (403,), targets)
    if not cleanup:
        write(f"node-{phase}-end.json", dict(request_id=grant["request"], revoke_http=reply.status,
                                             observed_at=observed["observed_at"], system_http=denied.status,
                                             expired=reply.status == 409, metadata_hidden=True))
    private(NODE_GRANT).unlink()


FIELD_GRANT = "iceberg-field-grant.json"
FIELD_TABLE = "science/contacts"
SECURITY = "/api/v1/security"
FIELD_PERMISSIONS = {"manager.data_item.read", "meta.catalog.read", "security.protection_access_request.create",
                     "develop.task.read", "develop.task.execute", "develop.data_read.execute", "system.execution_authorization.create"}
FIELD_SCOPES = (("manager", "preview"), ("develop", "query"))
FIELD_VALUES = {"phone": "13812345678", "telephone": "13987654321", "reading": "9007199254740993"}
FIELD_EXECUTIONS = "/api/v1/develop/executions"
REVIEW_PERMISSIONS = {"security.enrollment.create", "security.enrollment.read", "security.enrollment.update",
                      "security.finding.read", "security.finding.update", "security.assessment.update",
                      "security.protection_access_request.update", "security.protection_exemption.read"}


def catalog_fields(phase, prior):
    operation = "fields-" + phase
    write_iceberg_fixture(operation)
    polaris_lifecycle(operation, operation + ".json")
    live = read(operation + ".json")
    fields = live["fields"]
    if phase == "initial":
        check(set(fields) == set(FIELD_VALUES) and len(set(fields.values())) == 3, "invalid contact schema")
        return live
    old = prior["fields"]
    check(fields["reading"] == old["reading"], "aggregate input changed identity")
    check(live["table_uuid"] == prior["table_uuid"] and live["schema_id"] != prior["schema_id"],
          "expected a new schema on the same table")
    if phase == "recreate":
        check(set(fields) == set(old) and fields["telephone"] == old["telephone"] and
              fields["mobile"] > max(old.values()) and live["snapshot_id"] != prior["snapshot_id"],
              "replacement must allocate a new ID and contain fresh data")
    else:
        expected = ({"mobile": old["phone"], "telephone": old["telephone"]} if phase == "rename"
                    else {"telephone": old["mobile"], "mobile": old["telephone"]})
        check(fields == dict(expected, reading=old["reading"]) and live["snapshot_id"] == prior["snapshot_id"],
              "rename or swap changed the row snapshot or lost field identity")
    return live


def verify_meta_fields(user, item, expected):
    detail = user.request("GET", f"/api/v1/meta/items/{item['id']}", (200,)).payload
    native = detail["attributes"]["type_info"]["table"]["native"]
    check(detail["id"] == item["id"] and detail["fingerprint"] == item["fingerprint"] and
          detail["full_name"] == FIELD_TABLE and
          {key: native[key] for key in ("table_uuid", "schema_id", "snapshot_id")} ==
          {key: expected[key] for key in ("table_uuid", "schema_id", "snapshot_id")} and
          {f["name"]: f["id"] for f in native["schema"]["fields"]} == expected["fields"],
          "Meta identity differs from expected scan")


def protected_preview(user, locator, expected=None):
    before = private("lease-count").stat().st_size
    path = "/api/v1/manager/preview?" + urlencode(dict(locator=locator, page=1, page_size=20))
    reply = user.request("GET", path, (403,) if expected is None else (200,))
    leases = private("lease-count").stat().st_size - before
    body = reply.payload
    if expected is None:
        check(set(body) == {"error", "error_code"} and body["error_code"] == "security_protection_required"
              and isinstance(body["error"], str) and body["error"], "expected a content-free Security denial")
        return dict(http=reply.status, error_code=body["error_code"], leases=leases, no_data=True)
    data = body["data"]
    check(body["preview_type"] == "table" and sorted(data["columns"]) == sorted(expected)
          and data["rows"] == [expected] and data["has_more"] is False and leases > 0,
          "unexpected protected Manager page")
    return dict(http=reply.status, rows=1, leases=leases, columns=sorted(expected))


def review_fields(security, reviewer, enrollment, names, previous):
    findings = security.list_pages(reviewer, SECURITY + "/findings?" +
                                   urlencode(dict(enrollment_id=enrollment["id"], snapshot_scope="current")))
    check(sorted(f["component"]["key"] for f in findings) == sorted(set(names) - {"reading"}), "expected both detected fields")
    current = {}
    for finding in findings:
        key = finding["component"]["key"]
        check(finding["discovery_execution_id"] == enrollment["latest_discovery_execution_id"] and
              finding["source_snapshot_hash"] == enrollment["latest_source_snapshot_hash"] and not finding.get("review"),
              "finding is not from the latest discovery")
        reviewed = reviewer.request("POST", SECURITY + f"/findings/{finding['id']}/reviews", (201,),
                                    {"decision": "confirm", "rationale": "Confirm current Iceberg field identity"}).payload
        assessment = reviewed["assessment"]
        check(assessment["current"]["component"] == finding["component"] and
              assessment["current"]["conclusion"] == "sensitive", "review did not bind the current component")
        if key in previous:
            prior = previous[key]
            check(assessment["id"] == prior["id"] and assessment["current_revision"] == prior["current_revision"] + 1,
                  "assessment revision did not advance")
        current[key] = assessment
    # Assessment keys are field paths. Protect the new name before retiring the absent path.
    for key in previous.keys() - current.keys():
        old = previous[key]
        retired = reviewer.request("DELETE", SECURITY + "/assessments/" + old["id"], (200,), {
            "version": old["version"], "rationale": "Retire the absent field path after confirming its new name",
        }).payload
        check(retired["current_revision"] == old["current_revision"] + 1, "old path still active")
    return current


def verify_exception(reviewer, subject, assessment, request_id, exemption_id, expires, state, scope):
    grant = reviewer.request("GET", SECURITY + "/protection-exemptions/" + exemption_id, (200,)).payload
    check(grant["effective_state"] == state and grant["assessment_id"] == assessment["id"] and
          grant["current"]["assessment_revision"] == assessment["current_revision"] and
          grant["current"]["source_request_id"] == request_id and grant["subject_id"] == subject and
          (grant["consumer_owner"], grant["action"]) == scope and
          min(expires, datetime.fromisoformat(grant["current"]["expires_at"].replace("Z", "+00:00"))) > datetime.now(timezone.utc),
          f"expected the unexpired {scope[0]} exception for this user and assessment revision")


def field_queries(sample):
    for name, engine, delimiter in (("duckdb", sample["duck"], '"'), ("spark", sample["cluster"], "`")):
        relation = ".".join(delimiter + part + delimiter for part in ("IcebergLake", *FIELD_TABLE.split("/")))
        yield name, engine, relation


def verify_protected_execution(payload, execution):
    diagnostic = payload.get("error_details", {}).get("diagnostic", {})
    check(payload.get("execution_id") == execution and payload.get("status") == "failed" and
          diagnostic.get("stage") == "preparation" and diagnostic.get("reason") == "protection_operation_unsupported",
          "expected a managed Iceberg refusal at Develop preparation")
    encoded = json.dumps(payload)
    check("result" not in (payload.get("metadata") or {}) and "protected_query_history" not in encoded and
          all(value not in encoded for value in (*FIELD_VALUES.values(), "13711112222")),
          "protected execution exposed result data")


def verify_direct_result(result, execution, live, empty, filtered=False):
    source = ["telephone", "phone"] if empty and not filtered else ["phone"]
    labels = ["other", "contact"] if empty and not filtered else ["contact"]
    expected = [] if empty else [{"contact": FIELD_VALUES["phone"]}]
    data = result["metadata"]["result"]
    identities = [{"table_uuid": live["table_uuid"], "field_id": live["fields"][name]} for name in source]
    check(result["execution_id"] == execution and result["status"] == "success" and
          data["columns"] == labels and [f["name"] for f in data["fields"]] == labels and
          [f["iceberg"] for f in data["fields"]] == identities and
          data["rows_count"] == len(expected) and data["summary"]["preview_rows"] == expected and
          FIELD_VALUES["telephone"] not in json.dumps(result) and
          (not empty or FIELD_VALUES["phone"] not in json.dumps(result)),
          "unexpected direct Iceberg selection, native identity or result")
    return dict(columns=labels, identities=identities, rows=len(expected))


def probe_develop(security, applicant, sample, *, baseline=False, direct=None, empty=False, filtered=False, exception_filter=False, conjunction=False, aggregate=False, grouped=False):
    # Iceberg supports a fixed single-table reader. A managed target must be
    # refused before vending, even with an active Develop plaintext exemption.
    evidence = {}
    for name, engine, relation in field_queries(sample):
        if baseline and name == "spark":
            spark = import_module("scripts.test.spark-online-evidence")
            master = "http://127.0.0.1:18080"
            apps = spark.application_ids(spark.application_snapshot(master))
        before = private("lease-count").stat().st_size
        selection = "*"
        if direct is not None:
            quote = relation[0]
            selection = ('"telephone" AS "other", ' if empty else '') + '"phone" AS "contact"'
            selection = selection.replace('"', quote)
        condition = ""
        if filtered:
            check(direct is not None, "filter requires an explicit output")
            condition = f" WHERE {quote}telephone{quote} IS {'NULL' if empty else 'NOT NULL'}"
            selection = f"{quote}phone{quote} AS {quote}contact{quote}"
        if exception_filter:
            check(not baseline, "the exception must not authorize filtering")
            selection = f"{quote}telephone{quote} AS {quote}contact{quote}"
            condition = f" WHERE {quote}mobile{quote} IS NOT NULL"
        if conjunction:
            check(filtered or exception_filter, "expected a hidden filter dependency")
            first = "telephone" if exception_filter else "phone"
            condition = f" WHERE {quote}{first}{quote} IS NOT NULL AND " + condition.removeprefix(" WHERE ")
        sql = f"SELECT {selection} FROM {relation}{condition} LIMIT {0 if empty and not filtered else 1}"
        if aggregate:
            quote = relation[0]
            measures = 'COUNT(*) AS "total", SUM("reading") AS "s", AVG("reading") AS "a"'.replace('"', quote)
            sql = f"SELECT {measures} FROM {relation}{condition}"
        if grouped:
            quote = relation[0]
            key = f"{quote}{'telephone' if exception_filter else 'phone'}{quote}"
            sql = f"SELECT {key}, COUNT(*) AS {quote}total{quote} FROM {relation}{condition} GROUP BY {key}"
        history = security.DEVELOP.develop_execution(applicant, engine, "", time.monotonic() + 120, sql, "sql")
        execution = history["execution_id"]
        current = applicant.request("GET", f"{FIELD_EXECUTIONS}/{execution}/result", (200,)).payload
        leases = private("lease-count").stat().st_size - before
        record = evidence[name] = dict(execution=execution, engine=engine, leases=leases)
        if baseline:
            check(leases > 0, "no lease for an unmanaged Iceberg query")
            for view, result in (("history", history), ("current", current)):
                if grouped:
                    data = result["metadata"]["result"]
                    check(result["execution_id"] == execution and result["status"] == "success" and
                          data["columns"] == ["phone", "total"] and not data["truncated"] and
                          data["summary"]["preview_rows"] == [{"phone": FIELD_VALUES["phone"], "total": "1"}],
                          "unexpected unmanaged grouped result")
                    record[view] = {"groups": 1, "total": "1"}
                elif aggregate:
                    data = result["metadata"]["result"]
                    check(result["execution_id"] == execution and result["status"] == "success" and
                          data["columns"] == ["total", "s", "a"] and not data["truncated"] and
                          data["summary"]["preview_rows"] == [{"total": "1", "s": "9007199254740993",
                                                              "a": "9007199254740993.000000000000000000"}],
                          "unexpected unmanaged exact aggregates")
                    record[view] = data["summary"]["preview_rows"][0]
                elif direct is not None:
                    record[view] = verify_direct_result(result, execution, direct, empty, filtered)
                else:
                    check(result["execution_id"] == execution and result["status"] == "success" and
                          result["metadata"]["result"]["summary"]["preview_rows"] == [FIELD_VALUES],
                          "expected one contact from the unmanaged Iceberg table")
                    record[view + "_rows"] = 1
            if name == "spark":
                record["application_id"] = spark.completed_application(
                    spark.application_snapshot(master), apps, "ADDP Iceberg table read")["id"]
        else:
            for result in (history, current):
                verify_protected_execution(result, execution)
            check(leases == 0, "protected execution requested a storage lease")
            record.update(current_rows=0, history_rows=0, reason="protection_operation_unsupported")
    return evidence


def observe_prior_results(applicant, baseline):
    # Preserve the original execution as audit evidence, never its old rows.
    evidence = {}
    for name, record in baseline.items():
        execution = record["execution"]
        views = evidence[name] = {}
        for view, suffix, status in (("history", "", 200), ("current", "/result", 403)):
            reply = applicant.request("GET", f"{FIELD_EXECUTIONS}/{execution}{suffix}", (status,))
            body = reply.payload
            if view == "history":
                check(body.get("execution_id") == execution and body.get("status") == "success",
                      "prior execution identity changed")
            else:
                check(body.get("error_code") == "data_protection_required",
                      "expected a blocked prior Iceberg result")
            encoded = json.dumps(body)
            check("result" not in (body.get("metadata") or {}) and "preview_rows" not in encoded and
                  all(value not in encoded for value in FIELD_VALUES.values()),
                  "prior Iceberg execution still exposes result data")
            views[view] = dict(http=reply.status, original_visible=False)
    return evidence


def observe_field_projections(applicant, sample):
    # Record submission behavior separately from the protection decision.
    evidence = {}
    for name, engine, relation in field_queries(sample):
        before = private("lease-count").stat().st_size
        evidence[name] = {}
        for kind, projection, suffix in (("alias", "phone AS contact", ""), ("expression", "length(phone) AS digits", ""),
                                         ("filter", "*", " WHERE 1=1")):
            reply = applicant.request("POST", FIELD_EXECUTIONS, (422,), {
                "dev_type": "query", "trigger_type": "manual", "execution_config": {"engine_id": engine},
                "content": {"query_type": "sql", "query": f"SELECT {projection} FROM {relation}{suffix}"},
            })
            check(set(reply.payload) == {"error", "error_code"} and
                  reply.payload.get("error_code") == "iceberg_query_unsupported" and
                  "Iceberg" in reply.payload.get("error", "") and
                  private("lease-count").stat().st_size == before, "unexpected Iceberg projection response")
            evidence[name][kind] = dict(http=reply.status, unresolved=True, leases=0)
    return evidence


def exercise_field_security(report):
    API.require_hosted_initialization(os.environ)
    security = import_module("scripts.test.security-plaintext-access-online")
    sample = read("case.json")
    tenant, engine = int(sample["tenant"]), sample["engine"]
    keys = fixture_tokens({"ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN", "ADDP_ONLINE_ICEBERG_APPLICANT_TOKEN",
                           "ADDP_ONLINE_ICEBERG_REVIEWER_TOKEN", "ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN"})

    def actor(key):
        return API.GatewayClient(os.environ["GATEWAY_URL"], keys[key], 30)

    admin = actor("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    applicant = actor("ADDP_ONLINE_ICEBERG_APPLICANT_TOKEN")
    reviewer = actor("ADDP_ONLINE_ICEBERG_REVIEWER_TOKEN")
    reader = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    subject = security.validate_user_identity(applicant, tenant, FIELD_PERMISSIONS, "applicant")["principal_id"]
    reviewer_id = security.validate_user_identity(reviewer, tenant, REVIEW_PERMISSIONS, "reviewer")["principal_id"]
    check(len({subject, reviewer_id, sample["principal"], context(admin, tenant)[0]}) == 4,
          "independent applicant, reviewer, reader and warehouse administrator required")
    API.initialize_fresh_governance(actor("ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN"), tenant, [{
        "code": "phone", "detector": "addp.detector.phone_metadata/v2", "protection": {
            "effect": "mask", "algorithm": "addp.mask.keep_prefix_suffix/v2",
            "parameters": {"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"},
            "allowed_algorithms": ["addp.mask.keep_prefix_suffix/v2"], "invalid_value_effect": "suppress",
        },
    }])
    live = catalog_fields("initial", None)
    scan = API.wait_for_scan(admin, engine, time.monotonic() + 120)
    facts = scanned_table(admin, engine, FIELD_TABLE, live["table_uuid"])
    target = facts["boundary"]["native_target"]
    grant = grant_read(admin, applicant, engine, subject, target, facts, file=FIELD_GRANT)
    item = API.find_item(applicant, engine, FIELD_TABLE, "table")
    check(item["fingerprint"] == facts["item_fingerprint"], "wrong field protection DataItem")
    locator = API.build_item_locator(engine, item)
    verify_meta_fields(applicant, item, live)
    develop = report["develop"] = {}
    develop["unmanaged"] = probe_develop(security, applicant, sample, baseline=True)
    develop["direct"] = probe_develop(security, applicant, sample, baseline=True, direct=live)
    develop["empty"] = probe_develop(security, applicant, sample, baseline=True, direct=live, empty=True)
    develop["filter"] = probe_develop(security, applicant, sample, baseline=True, direct=live, filtered=True)
    develop["grouped"] = probe_develop(security, applicant, sample, baseline=True, grouped=True)
    develop["aggregate"] = probe_develop(security, applicant, sample, baseline=True, aggregate=True)
    develop["and"] = probe_develop(security, applicant, sample, baseline=True, direct=live, filtered=True, conjunction=True)
    develop["and_empty"] = probe_develop(security, applicant, sample, baseline=True, direct=live, filtered=True, conjunction=True, empty=True)
    develop["filter_empty"] = probe_develop(security, applicant, sample, baseline=True, direct=live, filtered=True, empty=True)
    base = SECURITY + "/protection-enrollments"
    created = reviewer.request("POST", base, (201,), {"locator": locator}).payload
    check(created["target"]["resource_identity"] == item["fingerprint"], "wrong enrollment target")
    route = base + "/" + created["id"]

    def acknowledged(execution=None):
        deadline = time.monotonic() + 90
        while time.monotonic() < deadline:
            status = reviewer.request("GET", route, (200,)).payload
            if status["state"] == "active" and status.get("latest_discovery_execution_id") and (
                    not execution or status["latest_discovery_execution_id"] == execution):
                progress = status["owner_progress"]
                check({p["consumer_owner"] for p in progress} == {"manager", "develop", "graph", "service", "transfer"},
                      "missing protection owner")
                if all(p["acknowledged"] for p in progress if p["consumer_owner"] in {"manager", "develop"}):
                    return status
            time.sleep(1)
        raise RuntimeError("Security discovery or Manager/Develop acknowledgement did not converge")

    enrollment = acknowledged()
    assessments = review_fields(security, reviewer, enrollment, live["fields"], {})
    acknowledged()
    masked = {"phone": "138****5678", "telephone": "139****4321", "reading": FIELD_VALUES["reading"]}
    report.update(applicant=subject, reviewer=reviewer_id, item_id=item["id"], fingerprint=item["fingerprint"],
                  grant=grant, enrollment=created["id"], initial=dict(scan=scan, **live,
                  masked=protected_preview(applicant, locator, masked)))
    develop["managed"] = probe_develop(security, applicant, sample)
    develop["prior_after_enrollment"] = observe_prior_results(applicant, develop["unmanaged"])
    develop["direct_after_enrollment"] = observe_prior_results(applicant, develop["direct"])
    develop["direct_managed"] = probe_develop(security, applicant, sample, direct=live)
    develop["grouped_managed"] = probe_develop(security, applicant, sample, grouped=True)
    develop["grouped_after_enrollment"] = observe_prior_results(applicant, develop["grouped"])
    develop["aggregate_managed"] = probe_develop(security, applicant, sample, aggregate=True)
    develop["aggregate_after_enrollment"] = observe_prior_results(applicant, develop["aggregate"])
    develop["and_managed"] = probe_develop(security, applicant, sample, direct=live, filtered=True, conjunction=True)
    develop["and_after_enrollment"] = observe_prior_results(applicant, develop["and"])
    develop["filter_managed"] = probe_develop(security, applicant, sample, direct=live, filtered=True)
    develop["filter_after_enrollment"] = observe_prior_results(applicant, develop["filter"])
    develop["projections"] = observe_field_projections(applicant, sample)
    for phase, column, raw, expected in (
        ("rename", "phone", "13812345678", {"mobile": "138****5678", "telephone": "139****4321"}),
        ("recreate", "mobile", "13812345678", {"mobile": "137****2222", "telephone": "139****4321"}),
        ("swap", "mobile", "13711112222", {"telephone": "137****2222", "mobile": "139****4321"}),
    ):
        stage = report[phase] = dict(column=column)
        assessment = assessments[column]
        request_id, manager_id, expires = security.approve_access_request(
            applicant, reviewer, assessment["id"], 600, FIELD_SCOPES)
        acknowledged()
        detail = reviewer.request("GET", SECURITY + "/protection-access-requests/" + request_id, (200,)).payload
        grants = {(g["consumer_owner"], g["action"]): g["exemption_id"] for g in detail["authorizations"]}
        check(grants.keys() == set(FIELD_SCOPES) and grants[FIELD_SCOPES[0]] == manager_id and
              len(set(grants.values())) == 2, "expected separate Manager and Develop approvals")

        def verify_both(state):
            for scope, exemption in grants.items():
                verify_exception(reviewer, subject, assessment, request_id, exemption, expires, state, scope)

        verify_both("active")
        stage.update(request=request_id, exception=manager_id, assessment_revision=assessment["current_revision"],
                     plaintext=protected_preview(applicant, locator, {**masked, column: raw}))
        query = stage["develop"] = dict(exception=grants[FIELD_SCOPES[1]])
        query["active"] = probe_develop(security, applicant, sample)
        if phase == "rename":
            query["direct_active"] = probe_develop(security, applicant, sample, direct=live)
        if phase == "swap":
            # The active exception is for mobile, used only as a predicate.
            query["filter_active"] = probe_develop(security, applicant, sample, direct=live, exception_filter=True)
            query["grouped_active"] = probe_develop(security, applicant, sample, direct=live, exception_filter=True, grouped=True)
            query["aggregate_active"] = probe_develop(security, applicant, sample, direct=live, exception_filter=True, conjunction=True, aggregate=True)
            query["and_active"] = probe_develop(security, applicant, sample, direct=live, exception_filter=True, conjunction=True)
        previous = live
        live = catalog_fields(phase, previous)
        stage.update(live)
        verify_meta_fields(applicant, item, previous)
        observe_preserved_grant(admin, applicant, subject, read(FIELD_GRANT), grant, item["fingerprint"])
        stage["stale_meta"] = protected_preview(applicant, locator)
        check(stage["stale_meta"]["leases"] > 0, "denial must cover the live page, not just Meta admission")
        query["stale_meta"] = probe_develop(security, applicant, sample)
        verify_meta_fields(applicant, item, previous)
        verify_both("active")
        stage["stale_meta"]["schema_id"] = previous["schema_id"]
        stage["scan"] = API.wait_for_scan(admin, engine, time.monotonic() + 120)
        verify_meta_fields(applicant, item, live)
        stage["rescanned"] = protected_preview(applicant, locator)
        execution = reviewer.request("POST", route + "/discovery-executions", (201,),
                                     {"version": acknowledged()["version"]}).payload["execution_id"]
        current = acknowledged(execution)
        check(current["latest_source_snapshot_hash"] != enrollment["latest_source_snapshot_hash"],
              "discovery retained the previous schema fingerprint")
        stage["discovery"] = execution
        stage["pending_review"] = protected_preview(applicant, locator)
        assessments = review_fields(security, reviewer, current, live["fields"], assessments)
        enrollment = acknowledged(execution)
        verify_both("superseded")
        query["reviewed"] = probe_develop(security, applicant, sample)
        query.update(old_exception="superseded", unexpired=True)
        expected["reading"] = FIELD_VALUES["reading"]
        stage.update(old_exception="superseded", unexpired=True, masked=protected_preview(applicant, locator, expected),
                     revisions={k: v["current_revision"] for k, v in assessments.items()})
        masked = expected
    reader.request("POST", CHECK_PATH, (403,), {"targets": [target]})
    report["system_after_revoke_http"] = revoke(file=FIELD_GRANT, admin=admin, consumer=applicant)
    develop["direct_after_revoke"] = observe_prior_results(applicant, develop["direct"])
    develop["grouped_after_revoke"] = observe_prior_results(applicant, develop["grouped"])
    develop["aggregate_after_revoke"] = observe_prior_results(applicant, develop["aggregate"])
    develop["and_after_revoke"] = observe_prior_results(applicant, develop["and"])
    develop["filter_after_revoke"] = observe_prior_results(applicant, develop["filter"])
    develop["prior_after_revoke"] = observe_prior_results(applicant, develop["unmanaged"])
    report["result"] = "passed"


def configure_lifecycle_policy():
    platform = client("ADDP_ONLINE_ICEBERG_POLICY_TOKEN")
    route = "/api/v1/develop/settings/execution-policy"
    policy = platform.request("GET", route, (200,)).payload
    check(policy["scope_type"] == "platform", "expected isolated platform execution-policy authority")
    updated = platform.request("PUT", route, (200,), {**policy, "query_result_limit": 2002,
                                                     "default_query_timeout": 90}).payload
    check(updated["query_result_limit"] == 2002, "Develop did not accept the multi-page fixture limit")


def prepare_geoparquet():
    draft = read("cutover.json")
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    user = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
    store = draft["store"]
    full_name = f"{BUCKET}/{GEOPARQUET}"
    fp = hashlib.sha256(f"{store}:{full_name}".encode()).hexdigest()
    facts = admin.request("GET", f"/api/v1/system/engines/{store}/data-items/{fp}/authorization-facts", (200,)).payload
    check(facts["full_name"] == full_name and facts["basis_state"] == "complete" and
          facts["native_object_format"] == "parquet" and facts["boundary"]["layout"] == "single",
          "expected the scanned single GeoParquet DataItem")
    target = facts["boundary"]["native_target"]
    metadata_grant = issue_item_grant(admin, store, draft["recipient"], target, facts,
                                     action="metadata_read", file=GEOPARQUET_METADATA_GRANT).payload["request_id"]
    grant = grant_read(admin, user, store, draft["recipient"], target, facts, file=GEOPARQUET_GRANT)
    item = API.find_item(user, store, full_name, "object")
    check(item["fingerprint"] == fp, "GeoParquet DataItem identity mismatch")
    locator = f"addp://engine/{store}/path/{full_name}?type=object&item_id={item['id']}"
    query = urlencode({"locator": locator})
    capability = user.request("GET", f"/api/v1/manager/quick-view/capability?{query}", (200,)).payload
    map_url = (capability.get("quick_view") or {}).get("flatgeobuf_url")
    check(capability["item_fingerprint"] == fp and capability["render_source"] == "direct_flatgeobuf",
          f"GeoParquet direct FlatGeobuf unavailable: {capability.get('unavailable_reason') or capability.get('status')}")
    check(isinstance(map_url, str) and map_url, "the direct FlatGeobuf capability must include a resource URL")
    neighbor = API.find_item(user, store, NEIGHBOR, "object")
    check(neighbor["fingerprint"] == draft["source"]["neighbors"][NEIGHBOR], "download control DataItem identity changed")
    neighbor_locator = f"addp://engine/{store}/path/{NEIGHBOR}?type=object&item_id={neighbor['id']}"
    write("geoparquet-case.json", {**read("geoparquet-source.json"), "engine_id": store, "locator": locator, "item_id": item["id"],
                                  "storage_ref": full_name, "neighbor_storage_ref": NEIGHBOR,
                                  "fingerprint": fp, "grant": grant, "map_url": map_url, "scan": read("parquet-scan.json")["minio_scan"],
                                  "metadata_grant": metadata_grant, "neighbor_locator": neighbor_locator})


def revoke(*, cleanup=False, file="grant.json", admin=None, consumer=None):
    grant = read(file)
    admin = admin or client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    result = admin.request("POST", f"/api/v1/system/engines/{grant['engine']}/access_grants/{grant['request']}/revoke",
                           (200, 404) if cleanup else (200,), {"reason": "Iceberg table acceptance finished"})
    if not cleanup:
        check(result.payload["request_id"] == grant["request"] and result.payload.get("revoked_request_ids") == [grant["request"]],
              "missing revocation receipt")
        observed = (consumer or client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")).request(
            "POST", CHECK_PATH, (403,), {"targets": [grant["target"]]}).status
    private(file).unlink()
    if not cleanup:
        return observed


def revoke_read_only(read_file, metadata_file, fingerprint):
    read_grant = read(read_file)
    metadata_grant = read(metadata_file)
    check(read_grant["engine"] == metadata_grant["engine"] and read_grant["target"] == metadata_grant["target"],
          "both Grants must address the same scanned DataItem")
    system_status = revoke(file=read_file)
    admin = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
    query = urlencode({"recipient_type": "user", "recipient_id": read("cutover.json")["recipient"],
                       "catalog_path": json.dumps(metadata_grant["target"])})
    result = admin.request("GET", f"/api/v1/system/engines/{metadata_grant['engine']}/access_grants/history?{query}", (200,)).payload
    grants = {row["request_id"]: row for row in result["data"]}
    expected = {"metadata_read": metadata_grant["request"], "read": read_grant["request"]}
    check(set(grants) == set(expected.values()), "expected two exact Grants in history")
    for action, request in expected.items():
        row = grants[request]
        check(row["action"] == action and row["item_fingerprint"] == fingerprint and
              (row["revocation"] is None) == (action == "metadata_read"), "unexpected Grant status after revoke")
    return {"metadata_grant": metadata_grant["request"], "revoked_grant": read_grant["request"],
            "system_after_revoke_http": system_status}


def main():
    os.umask(0o077)
    mode = sys.argv[1]
    if mode == "compose":
        compose()
    elif mode == "seed-geoparquet":
        seed_geoparquet(sys.argv[2])
    elif mode == "seed-parquet-append":
        seed_parquet_append()
    elif mode == "inventory":
        parquet_inventory()
    elif mode == "storage":
        write("catalog-control.json", {"uri": os.environ["POLARIS_TEST_URI"], "secret": os.environ["POLARIS_BOOTSTRAP_SECRET"],
                                      "project": sys.argv[2]})
        write("storage.json", {"connection": {
            "endpoint": os.environ["POLARIS_TEST_STORAGE_ENDPOINT"].removeprefix("http://"),
            "access_key": os.environ["POLARIS_STORAGE_ACCESS_KEY"], "secret_key": os.environ["POLARIS_STORAGE_SECRET_KEY"],
            "bucket": "lake-fixture", "use_ssl": False},
            "provider": os.environ["ADDP_ONLINE_ICEBERG_STORAGE"]})
    elif mode == "prepare":
        prepare()
    elif mode == "prepare-decimal":
        prepare_decimal()
    elif mode == "resolve-conflict":
        resolve_conflict()
    elif mode == "complete-binding":
        complete_binding(int(sys.argv[2]))
    elif mode == "verify-edit-conflict":
        verify_edit_conflict()
    elif mode == "cleanup":
        failures = []
        for file in (FIELD_GRANT, NODE_GRANT, "grant.json", "decimal-grant.json", NEIGHBOR_GRANT, GEOPARQUET_GRANT, GEOPARQUET_METADATA_GRANT,
                     DATASET_GRANT, DATASET_NEIGHBOR_GRANT, TABLE_METADATA_GRANT, LIFECYCLE_GRANT, REPLACEMENT_GRANT):
            if not private(file).is_file():
                continue
            try:
                if file == NODE_GRANT:
                    finish_node(read(file)["phase"], cleanup=True)
                else:
                    revoke(cleanup=True, file=file)
            except (RuntimeError, OSError, ValueError, KeyError, TypeError) as error:
                failures.append((file, type(error).__name__))
        check(not failures, f"Iceberg Grant cleanup incomplete: {failures}")
    elif mode == "append-iceberg":
        append_iceberg()
    elif mode in {"before-filter", "before-conjunction", "before-aggregate-all", "before-aggregate-and", "before-aggregate-empty", "before-group-single", "before-group-multi", "before-group-empty"}:
        spark = import_module("scripts.test.spark-online-evidence")
        master = spark.application_snapshot("http://127.0.0.1:18080")
        if mode == "before-filter":
            # Decimal SUM/AVG runs execute several Spark applications before the
            # first filter. Capture the complete current set as the filter
            # baseline instead of treating all those applications as one query.
            # Keep the append writer id for the final receipt.
            baseline = read("spark-baseline.json")
            write("spark-before-filter.json", {"id": baseline["id"], "apps": sorted(spark.application_ids(master))})
        else:
            previous = {"before-conjunction": "spark-before-node.json",
                        "before-aggregate-all": "spark-before-conjunction.json",
                        "before-aggregate-and": "spark-before-aggregate-all.json",
                        "before-aggregate-empty": "spark-before-aggregate-and.json",
                        "before-group-single": "spark-before-aggregate-empty.json",
                        "before-group-multi": "spark-before-group-single.json",
                        "before-group-empty": "spark-before-group-multi.json"}[mode]
            app = spark.completed_application(master, read(previous)["apps"], "ADDP Iceberg table read")
            write(f"spark-{mode}.json", {"id": app["id"], "apps": sorted(spark.application_ids(master))})
    elif mode == "revoke":
        write("table-revocation.json", revoke_read_only("grant.json", TABLE_METADATA_GRANT, read("case.json")["item_fingerprint"]))
        private("metadata-only-active").touch()
    elif mode == "finish-metadata-only":
        check(not private("unexpected-vending").exists(), "Catalog storage credentials requested with metadata-only Grant")
        private("metadata-only-active").unlink()
        revoke(file=TABLE_METADATA_GRANT)
    elif mode == "prepare-geoparquet":
        prepare_geoparquet()
    elif mode == "revoke-geoparquet":
        write("geoparquet-revocation.json", revoke_read_only(GEOPARQUET_GRANT, GEOPARQUET_METADATA_GRANT,
                                                              read("geoparquet-case.json")["fingerprint"]))
    elif mode == "prepare-parquet-dataset":
        prepare_parquet_dataset()
    elif mode == "append-parquet-dataset":
        append_parquet_dataset()
    elif mode == "grant-dataset-neighbor":
        grant_dataset_neighbor()
    elif mode == "revoke-parquet-dataset":
        status = revoke(file=DATASET_GRANT)
        write("parquet-dataset-revocation.json", {"system_after_revoke_http": status})
    elif mode == "revoke-decimal":
        revoke_decimal()
    elif mode == "catalog-proxy":
        catalog_proxy()
    elif mode == "stage-lifecycle":
        stage_lifecycle()
    elif mode == "replace-lifecycle":
        replace_lifecycle()
    elif mode == "grant-replacement":
        grant_replacement()
    elif mode == "issue-node":
        issue_node(sys.argv[2])
    elif mode == "seed-node":
        seed_node(sys.argv[2])
    elif mode == "finish-node":
        finish_node(sys.argv[2])
    elif mode == "configure-lifecycle-policy":
        configure_lifecycle_policy()
    elif mode == "browser":
        spark = import_module("scripts.test.spark-online-evidence")
        master = "http://127.0.0.1:18080"
        write("spark-before.json", sorted(spark.application_ids(spark.application_snapshot(master))))
        env = online_browser.browser_env(os.environ, *online_browser.USER_LOGIN, "GITHUB_SHA",
                                         "ADDP_ONLINE_ICEBERG_AUTHORIZER_USERNAME", "ADDP_ONLINE_ICEBERG_AUTHORIZER_PASSWORD")
        env["ADDP_ONLINE_ICEBERG_BROWSER_DIR"] = str(browser_directory())
        with online_browser.action_channel(browser_action) as control:
            env["ADDP_ONLINE_FIXTURE_CONTROL"] = control
            subprocess.run(["npm", "exec", "--", "playwright", "test", "e2e/online/iceberg-table-read.spec.js",
                            "--config=playwright.online.config.js"], cwd="console/frontend", check=True, env=env)
        baseline = read("spark-baseline.json")
        provider = os.environ["ADDP_ONLINE_ICEBERG_STORAGE"]
        before = read("spark-before-group-empty.json") if provider == "minio" else baseline
        app = spark.completed_application(spark.application_snapshot(master), before["apps"], "ADDP Iceberg table read")
        evidence = Path(os.environ["ADDP_ONLINE_ARTIFACT_DIR"]) / "iceberg-browser.json"
        receipt = json.loads(evidence.read_text())
        check(receipt.get("metadata_only", {}).get("result") == "passed" and
              receipt.get("append", {}).get("result") == "passed", "missing Iceberg metadata-only or append proof")
        receipt["spark"]["application_id"] = baseline["id"]
        receipt["append"]["spark"]["application_id"] = read("spark-before-filter.json")["id"] if provider == "minio" else app["id"]
        if provider == "minio":
            check(receipt.get("node_grants", {}).get("result") == "passed", "missing Iceberg node proof")
            check(receipt["filter"]["result"] == "passed", "missing browser filter proof")
            receipt["filter"]["spark"]["application_id"] = read("spark-before-node.json")["id"]
            recursive = receipt["node_grants"]["recursive"]
            recursive["nested"]["spark"]["application_id"] = read("spark-before-conjunction.json")["id"]
            check(recursive["conjunction"]["result"] == "passed", "missing multi-field AND evidence")
            recursive["conjunction"]["spark"]["application_id"] = read("spark-before-aggregate-all.json")["id"]
            aggregate = recursive["aggregate"]
            check(aggregate["result"] == "passed" and aggregate["item_id"] == recursive["directory"]["item_id"]
                  and aggregate["table_uuid"] == recursive["table_uuid"], "missing native aggregate evidence")
            aggregate["all"]["spark"]["application_id"] = read("spark-before-aggregate-and.json")["id"]
            aggregate["and"]["spark"]["application_id"] = read("spark-before-aggregate-empty.json")["id"]
            aggregate["empty"]["spark"]["application_id"] = read("spark-before-group-single.json")["id"]
            grouping = recursive["grouping"]
            check(grouping["result"] == "passed" and grouping["item_id"] == aggregate["item_id"]
                  and grouping["table_uuid"] == aggregate["table_uuid"], "missing grouped aggregate evidence")
            grouping["single"]["spark"]["application_id"] = read("spark-before-group-multi.json")["id"]
            grouping["multi"]["spark"]["application_id"] = before["id"]
            grouping["empty"]["spark"]["application_id"] = app["id"]
            receipt["parquet_scan"] = read("parquet-scan.json")
            check(receipt.get("result") == "passed", "incomplete Iceberg browser proof")
            fields = receipt["field_security"] = {"result": "incomplete", "via": "gateway"}
            # Preserve verified Spark IDs if the dispatcher ends the process
            # before the separate Security lifecycle finishes.
            receipt["result"] = "incomplete"
            evidence.write_text(json.dumps(receipt, indent=2))
            try:
                exercise_field_security(fields)
                check(fields["result"] == "passed", "missing Iceberg field protection proof")
                receipt["result"] = "passed"
            except Exception:
                receipt["result"] = "failed"
                evidence.write_text(json.dumps(receipt, indent=2))
                raise
        evidence.write_text(json.dumps(receipt, indent=2))
        print(json.dumps(receipt))
        check(receipt["warehouse_binding"]["conflict_http"] == 409 and
              receipt["warehouse_binding"]["edit_conflict"]["result"] == "passed",
              "Iceberg warehouse registration and edit conflict assertions failed")
        check(receipt.get("snapshot_lifecycle", {}).get("result") == "passed",
              "Iceberg pinned read and table generation assertion failed")
        if provider == "rustfs":
            check(receipt["warehouse_binding"]["storage_provider"] == "rustfs" and receipt["result"] == "passed",
                  "expected successful reads and revocation with the RustFS warehouse")
            return
        check(receipt["geoparquet_ticket"]["result"] == "passed",
              "GeoParquet resource ticket withdrawal assertion failed; see sanitized browser receipt")
        check(receipt["geoparquet_ticket"]["storage_stream"]["result"] == "passed",
              "GeoParquet storage stream withdrawal assertion failed; see sanitized browser receipt")
        check(receipt["geoparquet_ticket"]["geojson"]["result"] == "passed",
              "GeoParquet GeoJSON withdrawal assertion failed; see sanitized browser receipt")
        check(receipt["geoparquet_ticket"]["metadata_only"]["result"] == "passed",
              "GeoParquet metadata-only assertion failed; see sanitized browser receipt")
        check(receipt["parquet_dataset"]["result"] == "passed",
              "Parquet dataset Grant and pagination assertion failed; see sanitized browser receipt")
    else:
        raise ValueError("unknown Iceberg fixture operation")


if __name__ == "__main__":
    main()
