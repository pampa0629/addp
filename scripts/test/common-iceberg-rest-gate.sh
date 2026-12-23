#!/usr/bin/env bash
# ADDP_T2_OWNED_SERVICES=minio,polaris,polaris-bootstrap,polaris-db
# ADDP_T2_COMPOSE_FILE=business/docker-compose.yml
# ADDP_T2_INPUT_FILES=engines/duckdb/ engines/spark-workflow/spark_dependencies.py engines/spark-workflow/iceberg_driver.py engines/spark-workflow/query_driver.py engines/spark-workflow/query_http.py engines/spark-workflow/system_client.py common/client/system_iceberg_read.go common/client/iceberg_aggregate.go common/client/iceberg_integer.go system/backend/internal/service/iceberg_read.go system/backend/internal/service/iceberg_read_test.go scripts/test/iceberg-spark-reader.py business/polaris/initialize.sql business/docker-compose.yml business/scripts/polaris.sh business/.env.example scripts/test/polaris-catalog.py scripts/infra/Dockerfile.minio scripts/infra/minio-observation/ common/format/plugins/iceberg/ common/engine/plugins/icebergrest/ common/engine/plugin/ common/datatype/ common/dataitem/ common/resourcetree/ common/go.mod common/go.sum go.work.sum meta/backend/go.mod meta/backend/go.sum system/backend/go.mod system/backend/go.sum meta/backend/internal/scanruntime/native_table_catalog.go meta/backend/internal/scanruntime/native_table_catalog_test.go
# Exercise the Business definitions in a disposable project with private credentials.
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
cd "$ROOT_DIR"
storage=minio
case "${1:-}:$#" in
    :0) ;;
    --rustfs-read-lease:1) storage=rustfs ;;
    *) echo "usage: $0 [--rustfs-read-lease]" >&2; exit 2 ;;
esac
umask 077
work=$(mktemp -d)
project=addp-iceberg-$(openssl rand -hex 8)
compose() { docker compose -p "$project" -f "$work/compose.json" "$@"; }
cleanup() {
    result=$?
    if [[ -s "$work/compose.json" ]]; then
        if (( result != 0 )); then
            compose logs --no-color polaris-db polaris-bootstrap polaris |
                sed -e "s/$POLARIS_BOOTSTRAP_SECRET/[redacted]/g" \
                    -e "s/$POLARIS_DB_PASSWORD/[redacted]/g" \
                    -e "s/$POLARIS_STORAGE_SECRET_KEY/[redacted]/g" >&2 ||
                echo "Could not collect Polaris logs" >&2
        fi
        compose down --volumes --remove-orphans || result=1
        for kind in container volume network; do
            flags=(-q)
            if [[ "$kind" == container ]]; then flags=(-aq); fi
            if ! remaining=$(docker "$kind" ls "${flags[@]}" --filter "label=com.docker.compose.project=$project") || [[ -n "$remaining" ]]; then
                echo "Iceberg gate cleanup could not confirm zero $kind resources" >&2
                result=1
            fi
        done
    fi
    rm -rf "$work"
    exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
export POLARIS_BOOTSTRAP_SECRET=$(openssl rand -hex 20)
export POLARIS_DB_PASSWORD=$(openssl rand -hex 20)
export MINIO_ROOT_USER=fixture
export MINIO_ROOT_PASSWORD=$(openssl rand -hex 20)
export POLARIS_STORAGE_ACCESS_KEY=$MINIO_ROOT_USER POLARIS_STORAGE_SECRET_KEY=$MINIO_ROOT_PASSWORD
export RUSTFS_ACCESS_KEY=$POLARIS_STORAGE_ACCESS_KEY RUSTFS_SECRET_KEY=$POLARIS_STORAGE_SECRET_KEY
docker compose --env-file /dev/null -f business/docker-compose.yml --profile polaris --profile "$storage" config --format json |
    python3 -c 'import sys,json
storage=sys.argv[1]
all_services=json.load(sys.stdin)["services"]
services={name:all_services[name] for name in ("polaris-db","polaris-bootstrap","polaris",storage)}
for name,svc in services.items():
    svc.pop("container_name",None)
    svc.pop("profiles",None)
    svc.pop("ports",None)
services[storage]["ports"]=["127.0.0.1::9000"]
services["polaris"]["ports"]=["127.0.0.1::8181"]
json.dump({"services":services,"networks":{"business-network":{}},"volumes":{"polaris_data":{},storage+"_data":{}}},sys.stdout)' "$storage" >"$work/compose.json"
if [[ "$storage" == minio ]] && ! docker image inspect addp-minio:RELEASE.2025-10-15T17-29-55Z >/dev/null 2>&1; then
    compose build minio
fi
compose up -d --wait --wait-timeout 180 "$storage" polaris
export ADDP_ICEBERG_S3_ENDPOINT=$(compose port "$storage" 9000)
if [[ "$storage" == rustfs ]]; then
    export POLARIS_TEST_STORAGE_ENDPOINT="http://$ADDP_ICEBERG_S3_ENDPOINT"
    export POLARIS_TEST_STORAGE_INTERNAL_ENDPOINT=http://rustfs:9000
    curl --fail --silent --show-error --max-time 15 --aws-sigv4 'aws:amz:us-east-1:s3' \
        --user "$RUSTFS_ACCESS_KEY:$RUSTFS_SECRET_KEY" -X PUT "$POLARIS_TEST_STORAGE_ENDPOINT/lake-fixture" >/dev/null
else
    compose exec -T minio sh -ec 'mc alias set local http://localhost:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null; mc mb local/lake-fixture'
fi
export POLARIS_TEST_URI="http://$(compose port polaris 8181)"
python3 scripts/test/polaris-catalog.py create "$work/table.json"
if [[ "$storage" == minio ]]; then
    metadata_key=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["metadata"].removeprefix("s3://"))' "$work/table.json")
    compose exec -T minio mc stat "local/$metadata_key" >/dev/null
fi
# Reopen the same named volume in a fresh database container. A reused
# container reported as Running during shutdown can exit before the health check.
previous_db=$(compose ps -q polaris-db)
compose stop polaris polaris-bootstrap polaris-db
compose up -d --force-recreate --wait --wait-timeout 150 polaris-db polaris-bootstrap polaris
current_db=$(compose ps -q polaris-db)
if [[ -z "$previous_db" || -z "$current_db" || "$previous_db" == "$current_db" ]]; then
    echo "Iceberg persistence check requires a new Polaris database container" >&2
    exit 1
fi
export POLARIS_TEST_URI="http://$(compose port polaris 8181)"
python3 scripts/test/polaris-catalog.py verify "$work/table.json"
(cd common && go test -count=1 -v ./engine/plugins/icebergrest)

if [[ "$storage" == minio ]]; then
    (cd meta/backend && go test -count=1 -run '^TestPolarisMetaScan$' -v ./internal/scanruntime)
fi

export ADDP_ICEBERG_READER="$work/reader.json"
python3 scripts/test/polaris-catalog.py reader "$ADDP_ICEBERG_READER"
(cd common && go test -count=1 -v -run '^TestPolarisReadOnlyLease$' ./engine/plugins/icebergrest)
if [[ "$storage" == rustfs ]]; then
    exit 0
fi
export ADDP_ICEBERG_MINIO_ENDPOINT=$ADDP_ICEBERG_S3_ENDPOINT

# Load the same Java 11 / Scala 2.12 artifacts that are resolved by the runtime.
jar_cache=${ADDP_ICEBERG_TEST_JARS:-$work/jars}
mkdir -m 755 "$work/spark-jars"
jars=$(PYTHONPATH=engines/spark-workflow python3 -c 'import shutil,sys
from pathlib import Path
from spark_dependencies import ensure_iceberg_jars
jars = ensure_iceberg_jars(sys.argv[1])
for jar in jars:
    target = Path(sys.argv[2]) / jar.name
    shutil.copyfile(jar, target)
    target.chmod(0o644)
print(",".join("/opt/iceberg/" + jar.name for jar in jars))' "$jar_cache" "$work/spark-jars")
spark_image=$(docker compose --env-file /dev/null -f business/docker-compose.yml config --format json |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["spark-master"]["image"])')
docker run --rm --network "${project}_business-network" \
    -e AWS_REGION=us-east-1 -e AWS_ACCESS_KEY_ID="$MINIO_ROOT_USER" -e AWS_SECRET_ACCESS_KEY="$MINIO_ROOT_PASSWORD" \
    -e POLARIS_BOOTSTRAP_SECRET -v "$work/spark-jars:/opt/iceberg:ro" -v "$ROOT_DIR/scripts/test/iceberg-spark-reader.py:/opt/probe.py:ro" \
    "$spark_image" /opt/spark/bin/spark-submit --jars "$jars" /opt/probe.py | tee "$work/spark.log"
export ADDP_ICEBERG_READ_RECEIPT=$(sed -n 's/^ADDP_ICEBERG_READ_RECEIPT=//p' "$work/spark.log")
: "${ADDP_ICEBERG_READ_RECEIPT:?missing Spark snapshot receipt}"
# Spark runs as a non-root UID. Bind the protected fixture through an anonymous stdin pipe.
docker run --rm -i --network "${project}_business-network" \
    -e AWS_REGION=us-east-1 -e ADDP_ICEBERG_READ_RECEIPT \
    -v "$work/spark-jars:/opt/iceberg:ro" -v "$ROOT_DIR/scripts/test/iceberg-spark-reader.py:/opt/probe.py:ro" \
    "$spark_image" /bin/sh -ec 'umask 077; cat > /tmp/reader.json; exec /opt/spark/bin/spark-submit --jars "$1" /opt/probe.py verify-reader' \
    sh "$jars" < "$ADDP_ICEBERG_READER"
python3 scripts/test/polaris-catalog.py projection-reader
export ADDP_ICEBERG_LEASE_FILE="$work/system-lease.json"
(cd system/backend && go test -count=1 -run '^TestIcebergReadHandoff$' -v ./internal/service)
(cd engines/duckdb && go test -count=1 -run '^TestIcebergSnapshotReads$' -v ./internal/duckdb)

docker run --rm -i --network "${project}_business-network" -e PYTHONPATH=/opt/addp-reader \
    -v "$work/spark-jars:/opt/iceberg:ro" \
    -v "$ROOT_DIR/engines/spark-workflow:/opt/addp-reader:ro" \
    -v "$ROOT_DIR/scripts/test/iceberg-spark-reader.py:/opt/probe.py:ro" \
    "$spark_image" /bin/sh -ec 'umask 077; cat > /tmp/lease.json; exec /opt/spark/bin/spark-submit --jars "$1" /opt/probe.py verify-runtime' \
    sh "$jars" < "$work/spark-lease.json"
