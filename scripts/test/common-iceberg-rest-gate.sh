#!/usr/bin/env bash
# ADDP_T2_OWNED_SERVICES=minio,polaris,polaris-bootstrap,polaris-db
# ADDP_T2_COMPOSE_FILE=business/docker-compose.yml
# ADDP_T2_INPUT_FILES=business/polaris/initialize.sql business/docker-compose.yml business/scripts/polaris.sh business/.env.example scripts/test/polaris-catalog.py scripts/infra/Dockerfile.minio scripts/infra/minio-observation/ common/format/plugins/iceberg/ common/engine/plugins/icebergrest/
# Exercise the Business definitions in a disposable project with private credentials.
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
cd "$ROOT_DIR"
umask 077
work=$(mktemp -d)
project=addp-iceberg-$(openssl rand -hex 8)
compose() { docker compose -p "$project" -f "$work/compose.json" "$@"; }
cleanup() {
    result=$?
    if [[ -s "$work/compose.json" ]]; then
        if (( result != 0 )); then
            compose logs --no-color polaris-bootstrap polaris | sed -e "s/$POLARIS_BOOTSTRAP_SECRET/[redacted]/g" -e "s/$POLARIS_DB_PASSWORD/[redacted]/g" -e "s/$POLARIS_STORAGE_SECRET_KEY/[redacted]/g" >&2
        fi
        compose down --volumes --remove-orphans || result=1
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
docker compose --env-file /dev/null -f business/docker-compose.yml --profile polaris config --format json |
    python3 -c 'import sys,json
all_services=json.load(sys.stdin)["services"]
services={name:all_services[name] for name in ("polaris-db","polaris-bootstrap","polaris","minio")}
for name,svc in services.items():
    svc.pop("container_name",None)
    svc.pop("profiles",None)
    svc.pop("ports",None)
services["polaris"]["ports"]=["127.0.0.1::8181"]
json.dump({"services":services,"networks":{"business-network":{}},"volumes":{"polaris_data":{},"minio_data":{}}},sys.stdout)' >"$work/compose.json"
if ! docker image inspect addp-minio:RELEASE.2025-10-15T17-29-55Z >/dev/null 2>&1; then
    compose build minio
fi
compose up -d --wait --wait-timeout 180 minio polaris
compose exec -T minio sh -ec 'mc alias set local http://localhost:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null; mc mb local/lake-fixture'
export POLARIS_TEST_URI="http://$(compose port polaris 8181)"
python3 scripts/test/polaris-catalog.py create "$work/table.json"
metadata_key=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["metadata"].removeprefix("s3://"))' "$work/table.json")
compose exec -T minio mc stat "local/$metadata_key" >/dev/null
compose stop polaris polaris-bootstrap polaris-db
compose up -d --wait --wait-timeout 150 polaris
export POLARIS_TEST_URI="http://$(compose port polaris 8181)"
python3 scripts/test/polaris-catalog.py verify "$work/table.json"
(cd common && go test -count=1 -v ./engine/plugins/icebergrest)
