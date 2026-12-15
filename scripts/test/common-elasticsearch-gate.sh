#!/usr/bin/env bash
# ADDP_T2_OWNED_SERVICES=elasticsearch,meilisearch,spark-master,spark-worker
# ADDP_T2_COMPOSE_FILE=scripts/test/docker-compose.elasticsearch-t2.yml
# ADDP_T2_INPUT_FILES=business/elasticsearch/ business/docker-compose.yml engines/spark-workflow/ develop/backend/internal/service/workflow_engine_service.go develop/backend/internal/service/workflow_operator_adapter.go scripts/infra/meilisearch-owner-keys.py scripts/test/elasticsearch-spark-contract.py common/go.mod common/go.sum common/dataprotection/ common/datatype/ common/engine/plugin/ common/engine/plugins/elasticsearch/ common/infra/search/ common/models/ common/query/ common/resourcetree/ asset/backend/go.mod asset/backend/go.sum asset/backend/internal/search/ manager/backend/go.mod manager/backend/go.sum manager/backend/internal/models/ manager/backend/internal/preview/ manager/backend/internal/repository/ meta/backend/go.mod meta/backend/go.sum meta/backend/internal/metatest/ meta/backend/internal/models/ meta/backend/internal/repository/ meta/backend/internal/scanruntime/
# ADDP_T2_CASE_INPUT_FILES[platform-catalog]=catalog/backend/go.mod catalog/backend/go.sum catalog/backend/internal/models/ catalog/backend/internal/repository/ catalog/backend/internal/service/
# ADDP_T2_CASE_INPUT_FILES[platform-manager]=manager/backend/internal/service/
# Run consumer contracts against an owned disposable Elasticsearch deployment.
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
test_group=all
if [ "$#" -ne 0 ]; then
    if [ "$#" -ne 2 ] || [ "$1" != --test ]; then
        echo "usage: $0 [--test platform-catalog|platform-asset|platform-manager]" >&2
        exit 2
    fi
    case "$2" in
        platform-catalog|platform-asset|platform-manager) test_group=$2 ;;
        *) echo "unknown Elasticsearch test group" >&2; exit 2 ;;
    esac
fi
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-elasticsearch.XXXXXX")
export ELASTICSEARCH_T2_WORK_DIR="$WORK_DIR"
COMPOSE_PROJECT="addp-elasticsearch-t2-${PPID}-$$"
export ELASTICSEARCH_PASSWORD="$(python3 -c 'import secrets;print(secrets.token_urlsafe(24))')"
export ELASTICSEARCH_READER_PASSWORD="$(python3 -c 'import secrets;print(secrets.token_urlsafe(24))')"
export ELASTICSEARCH_READER_USER=addp_business_reader
export MEILISEARCH_TEST_KEY="$(python3 -c 'import secrets;print(secrets.token_urlsafe(24))')"
compose() { docker compose -p "$COMPOSE_PROJECT" -f "$ROOT_DIR/scripts/test/docker-compose.elasticsearch-t2.yml" "$@"; }
cleanup() {
    local status=$? remaining
    trap - EXIT INT TERM
    set +e
    if compose down --volumes --remove-orphans >/dev/null &&
        remaining=$(docker ps -aq --filter "label=com.docker.compose.project=$COMPOSE_PROJECT" &&
            docker volume ls -q --filter "label=com.docker.compose.project=$COMPOSE_PROJECT" &&
            docker network ls -q --filter "label=com.docker.compose.project=$COMPOSE_PROJECT") &&
        [ -z "$remaining" ]; then
        echo "ELASTICSEARCH_T2_CLEANUP_PASS project=$COMPOSE_PROJECT containers=0 volumes=0 networks=0"
    else
        echo "Could not verify Elasticsearch T2 cleanup for $COMPOSE_PROJECT" >&2
        status=1
    fi
    rm -rf "$WORK_DIR"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
compose up -d --wait --wait-timeout 120 elasticsearch meilisearch
export ELASTICSEARCH_ENDPOINT="http://$(compose port elasticsearch 9200)"
export MEILISEARCH_ENDPOINT="http://$(compose port meilisearch 7700)"
if [ "$test_group" != platform-manager ]; then
    python3 - "$ROOT_DIR" "$WORK_DIR" <<'PY'
import base64
import json
import os
from pathlib import Path
import runpy
import secrets
import shlex
import sys
from urllib.error import HTTPError
from urllib.request import Request, urlopen
from uuid import uuid4


def request(endpoint, method, path, authorization, expected, body=None):
    data = json.dumps(body).encode() if body is not None else None
    query = Request(endpoint + path, method=method, data=data,
                    headers={"Authorization": authorization, "Content-Type": "application/json"})
    try:
        response = urlopen(query, timeout=10)
    except HTTPError as error:
        response = error
    with response:
        assert response.code == expected, f"{method} {path}: HTTP {response.code}, expected {expected}"
        payload = response.read()
    return json.loads(payload) if payload else {}


def basic(username, password):
    return "Basic " + base64.b64encode(f"{username}:{password}".encode()).decode()


es = os.environ["ELASTICSEARCH_ENDPOINT"]
meili = os.environ["MEILISEARCH_ENDPOINT"]
es_admin = basic("elastic", os.environ["ELASTICSEARCH_PASSWORD"])
prepare_meili_key = runpy.run_path(str(Path(sys.argv[1], "scripts/infra/meilisearch-owner-keys.py")))["prepare"]
es_privileges = ("read", "write", "create_index", "view_index_metadata")
cluster_privileges = ("manage_security", "manage", "monitor")
indexes = {"catalog": "catalog_entries_t2", "asset": "asset_published_t2"}
credentials = {}
for owner, index in indexes.items():
    role = f"addp_t2_{owner}"
    password = secrets.token_urlsafe(24)
    assert request(es, "PUT", f"/_security/role/{role}", es_admin, 200, {
        "cluster": [], "indices": [{"names": [index], "privileges": es_privileges}],
    })["role"]["created"]
    assert request(es, "PUT", f"/_security/user/{role}", es_admin, 200, {"password": password, "roles": [role]})["created"]
    key = prepare_meili_key(meili, os.environ["MEILISEARCH_TEST_KEY"], owner, index, str(uuid4()))
    credentials[owner] = (role, password, key)

for owner, own_index in indexes.items():
    other_index, = set(indexes.values()) - {own_index}
    user, password, key = credentials[owner]
    privilege = request(es, "POST", "/_security/user/_has_privileges", basic(user, password), 200, {
        "cluster": cluster_privileges, "index": [{"names": [own_index, other_index], "privileges": es_privileges}],
    })
    assert privilege["username"] == user and privilege["cluster"] == dict.fromkeys(cluster_privileges, False)
    assert privilege["index"] == {own_index: dict.fromkeys(es_privileges, True), other_index: dict.fromkeys(es_privileges, False)}
    assert request(meili, "GET", f"/indexes/{own_index}", "Bearer " + key, 404)["code"] == "index_not_found"
    assert request(meili, "POST", f"/indexes/{other_index}/search", "Bearer " + key, 403, {"q": ""})["code"] == "invalid_api_key"
    assert request(meili, "POST", f"/indexes/{other_index}/documents", "Bearer " + key, 403, [{"id": "scope-probe"}])["code"] == "invalid_api_key"
    assert request(meili, "GET", "/keys", "Bearer " + key, 403)["code"] == "invalid_api_key"

for owner, (user, password, key) in credentials.items():
    name = owner.upper()
    variables = {f"{name}_SEARCH_INDEX": indexes[owner], "ADDP_ELASTICSEARCH_URL": es, "MEILISEARCH_URL": meili,
                 f"ADDP_ELASTICSEARCH_{name}_USER": user, f"ADDP_ELASTICSEARCH_{name}_PASSWORD": password,
                 f"ADDP_MEILISEARCH_{name}_KEY": key}
    Path(sys.argv[2], f"{owner}-search.env").write_text(
        "".join(f"export {key}={shlex.quote(value)}\n" for key, value in variables.items())
    )
print("PLATFORM_SEARCH_SCOPE_PASS catalog_and_asset_indexes=isolated cluster_admin=denied key_admin=denied")
PY
fi
require_provider_passes() {
    local provider
    for provider in elasticsearch meilisearch; do
        if ! grep -q -- "^[[:space:]]*--- PASS: $1/$provider " "$2"; then
            echo "$1 requires PASS for $provider" >&2
            exit 1
        fi
    done
}
if [ "$test_group" = all ] || [ "$test_group" = platform-catalog ]; then
    (
        source "$WORK_DIR/catalog-search.env"
        unset ELASTICSEARCH_PASSWORD ELASTICSEARCH_READER_PASSWORD MEILISEARCH_TEST_KEY MEILISEARCH_MASTER_KEY
        cd "$ROOT_DIR/catalog/backend"
        ADDP_PLATFORM_SEARCH_TEST=1 GOWORK=off go test ./internal/service \
            -run '^TestPlatformCatalogSearchProviders$' -count=1 -timeout=90s -v
    ) | tee "$WORK_DIR/platform-catalog.log"
    require_provider_passes TestPlatformCatalogSearchProviders "$WORK_DIR/platform-catalog.log"
fi
if [ "$test_group" = all ] || [ "$test_group" = platform-asset ]; then
    (
        source "$WORK_DIR/asset-search.env"
        unset ELASTICSEARCH_PASSWORD ELASTICSEARCH_READER_PASSWORD MEILISEARCH_TEST_KEY MEILISEARCH_MASTER_KEY
        cd "$ROOT_DIR/asset/backend"
        ADDP_PLATFORM_ASSET_SEARCH_TEST=1 GOWORK=off go test ./internal/search \
            -run '^TestPlatformAssetSearchProviders$' -count=1 -timeout=90s -v
    ) | tee "$WORK_DIR/platform-asset.log"
    require_provider_passes TestPlatformAssetSearchProviders "$WORK_DIR/platform-asset.log"
fi
if [ "$test_group" = all ] || [ "$test_group" = platform-manager ]; then
    (cd "$ROOT_DIR/manager/backend" && ADDP_PLATFORM_MANAGER_SEARCH_TEST=1 GOWORK=off go test ./internal/service \
        -run '^(TestElasticsearchManagerDeliveryProof|TestPlatformManagerCandidateIdentityIndexes)$' \
        -count=1 -timeout=90s -v) | tee "$WORK_DIR/platform-manager.log"
    for required_test in TestElasticsearchManagerDeliveryProof/lost_response_write_purge_delete \
        TestElasticsearchManagerDeliveryProof/partial_bulk_isolated TestElasticsearchManagerDeliveryProof/whole_index_maintenance \
        TestPlatformManagerCandidateIdentityIndexes/elasticsearch TestPlatformManagerCandidateIdentityIndexes/meilisearch; do
        if ! grep -q -- "^[[:space:]]*--- PASS: $required_test " "$WORK_DIR/platform-manager.log"; then
            echo "Manager search gate requires PASS for $required_test" >&2
            exit 1
        fi
    done
    if grep -q -- '^[[:space:]]*--- SKIP:' "$WORK_DIR/platform-manager.log"; then
        echo "Manager search gate refuses skipped tests" >&2
        exit 1
    fi
fi
if [ "$test_group" != all ]; then
    exit 0
fi
python3 - "$ROOT_DIR" "$WORK_DIR" <<'PY'
import sys
sys.path.insert(0, sys.argv[1] + '/engines/spark-workflow')
from spark_dependencies import ensure_elasticsearch_jar, ensure_doris_jar
ensure_elasticsearch_jar(sys.argv[2])
ensure_doris_jar(sys.argv[2])
PY
compose up -d
python3 "$ROOT_DIR/business/elasticsearch/init.py"
# Reinitialization must be idempotent.
python3 "$ROOT_DIR/business/elasticsearch/init.py"
export ADDP_ELASTICSEARCH_INTEGRATION=1
for specification in 'common engine/plugins/elasticsearch' 'manager/backend internal/preview' 'meta/backend internal/scanruntime'; do
    read -r owner package <<< "$specification"
    (cd "$ROOT_DIR/$owner" && GOWORK=off go test "./$package" -run '^TestIntegrationElasticsearch' -count=1 -v) 2>&1 | tee "$WORK_DIR/${owner//\//-}.log"
    if grep -q -- '--- SKIP:' "$WORK_DIR/${owner//\//-}.log"; then echo "Elasticsearch T2 refuses skipped tests" >&2; exit 1; fi
    grep -q -- '--- PASS: TestIntegrationElasticsearch' "$WORK_DIR/${owner//\//-}.log" || { echo "Elasticsearch T2 requires real owner tests" >&2; exit 1; }
done
compose exec -T spark-worker hostname > "$WORK_DIR/worker-hostname"
python3 - "$ROOT_DIR" <<'PY'
import base64, importlib.util, os, sys, urllib.error, urllib.request
spec = importlib.util.spec_from_file_location('es_fixture', sys.argv[1] + '/business/elasticsearch/init.py')
fixture = importlib.util.module_from_spec(spec); spec.loader.exec_module(fixture)
endpoint, password = os.environ['ELASTICSEARCH_ENDPOINT'], os.environ['ELASTICSEARCH_PASSWORD']
headers = {'Authorization': 'Basic ' + base64.b64encode((os.environ['ELASTICSEARCH_READER_USER'] + ':' + os.environ['ELASTICSEARCH_READER_PASSWORD']).encode()).decode()}
for path, expected in (('/', 200), ('/_cluster/health/addp_orders.v1', 200), ('/_nodes/http', 403), ('/_cluster/settings', 403)):
    try:
        with urllib.request.urlopen(urllib.request.Request(endpoint + path, headers=headers), timeout=10) as response: actual = response.status
    except urllib.error.HTTPError as error: actual = error.code
    assert actual == expected, (path, actual, expected)
mapping = fixture.request(endpoint, password, 'GET', '/addp_orders.v1/_mapping')['addp_orders.v1']['mappings']
fixture.request(endpoint, password, 'PUT', '/addp_multi.v1', {'settings': {'number_of_shards': 3, 'number_of_replicas': 0}, 'mappings': mapping})
fixture.request(endpoint, password, 'POST', '/_reindex?refresh=true', {'source': {'index': 'addp_orders.v1'}, 'dest': {'index': 'addp_multi.v1'}})
fixture.request(endpoint, password, 'POST', '/_aliases', {'actions': [{'add': {'index': 'addp_orders.v1', 'alias': 'addp_alias'}}]})
fixture.request(endpoint, password, 'PUT', '/foreign_private', {'settings': {'number_of_replicas': 0}})
PY
compose exec -T spark-master python3 /addp/elasticsearch-spark-contract.py 2>&1 | tee "$WORK_DIR/spark.log"
grep -q '^ES_SPARK_PASS rows=25 amount_sum=562.5 empty=true multi_shard=true distributed=true$' "$WORK_DIR/spark.log"
python3 - "$ROOT_DIR" <<'PY'
import importlib.util, os, sys, time
spec = importlib.util.spec_from_file_location('es_fixture', sys.argv[1] + '/business/elasticsearch/init.py')
fixture = importlib.util.module_from_spec(spec); spec.loader.exec_module(fixture)
for attempt in range(30):
    stats = fixture.request(os.environ['ELASTICSEARCH_ENDPOINT'], os.environ['ELASTICSEARCH_PASSWORD'], 'GET', '/_nodes/stats/indices/search')
    if all(node['indices']['search']['open_contexts'] == 0 for node in stats['nodes'].values()): break
    time.sleep(1)
else: raise AssertionError('Elasticsearch scroll/PIT contexts remain after reads or errors')
PY
echo 'ELASTICSEARCH_T2_PASS plugin, consumers and distributed Spark contracts'
