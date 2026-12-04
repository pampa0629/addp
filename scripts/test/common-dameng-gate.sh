#!/usr/bin/env bash
# common-dameng-gate.sh - Run the local Linux ARM64 Docker DM8 Provider contract.

set -euo pipefail

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
# shellcheck source=../lib/dameng-official-media.sh
source "$ROOT_DIR/scripts/lib/dameng-official-media.sh"

DATABASE_CONTAINER=business-dameng
TEST_CONTAINER=addp-dameng-provider-t2
NETWORK=business_business-network
DATABASE_OWNED=false
NETWORK_OWNED=false
DISPOSABLE=false
GO_TEST_IMAGE=golang:1.24.2-bookworm@sha256:79390b5e5af9ee6e7b1173ee3eac7fadf6751a545297672916b59bfa0ecf6f71
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-common-dameng.XXXXXX")
DRIVER_ZIP=$WORK_DIR/dm-go-driver.zip
DRIVER_DIR=$WORK_DIR/driver
TEST_CONTAINER_OWNED=false
READER_OWNED=false
READER_USER=

fail() {
    echo "Common DM8 gate failed: $*" >&2
    exit 1
}

cleanup() {
    local status=$?
    trap - EXIT INT TERM
    set +e
    if [ "$TEST_CONTAINER_OWNED" = true ]; then
        if docker container inspect "$TEST_CONTAINER" >/dev/null 2>&1; then
            docker rm --force "$TEST_CONTAINER" >/dev/null 2>&1 || status=1
        fi
        docker container inspect "$TEST_CONTAINER" >/dev/null 2>&1 && status=1
    fi
    if [ "$READER_OWNED" = true ]; then
        reader_cleanup=$(printf 'DROP USER "%s";\nSELECT COUNT(*) AS READER_REMAINING FROM SYS.DBA_USERS WHERE USERNAME=\x27%s\x27;\nEXIT\n' "$READER_USER" "$READER_USER" | dameng_disql "$DATABASE_CONTAINER" 2>&1)
        if grep -Eq '\[-[0-9]+\]' <<< "$reader_cleanup" || ! grep -Eq '^[[:space:]]*1[[:space:]]+0[[:space:]]*$' <<< "$reader_cleanup"; then
            echo "Common DM8 gate failed: isolated reader cleanup was not proven" >&2
            status=1
        else
            echo "DM8 isolated source reader cleanup passed; remaining=0"
        fi
    fi
    if [ "$DATABASE_OWNED" = true ]; then
        docker rm --force --volumes "$DATABASE_CONTAINER" >/dev/null 2>&1 || status=1
        docker container inspect "$DATABASE_CONTAINER" >/dev/null 2>&1 && status=1
    fi
    if [ "$NETWORK_OWNED" = true ]; then
        docker network rm "$NETWORK" >/dev/null 2>&1 || status=1
        docker network inspect "$NETWORK" >/dev/null 2>&1 && status=1
    fi
    if [ "$DISPOSABLE" = true ] && [ "$status" -eq 0 ]; then
        echo 'DM8 disposable Provider fixture cleanup passed; remaining=0'
    fi
    chmod -R u+rwX "$WORK_DIR" >/dev/null 2>&1 || true
    rm -rf "$WORK_DIR"
    exit "$status"
}
trap cleanup EXIT INT TERM

# Recover only explicitly named synthetic tables from an interrupted owner run.
# Never enumerate a prefix or accept SQL identifiers supplied without validation.
CLEANUP_TABLES=()
if [ "${1:-}" = --disposable ]; then
    [ "$#" -eq 1 ] || fail "--disposable accepts no additional arguments"
    DISPOSABLE=true
    DATABASE_CONTAINER="${WORK_DIR##*/}-db"
    TEST_CONTAINER="${WORK_DIR##*/}-go"
    NETWORK="${WORK_DIR##*/}-net"
elif [ "$#" -gt 0 ]; then
    [ "$1" = --cleanup-owned-tables ] || fail "unknown argument"
    shift
    [ "$#" -gt 0 ] || fail "explicit owned test table names are required"
    for table in "$@"; do
        [[ "$table" =~ ^ADDP_FAIL_[0-9A-F]{12}$ ]] || fail "refusing a non-fixture table name"
        CLEANUP_TABLES+=("$table")
    done
fi

for command in docker unzip openssl; do
    command -v "$command" >/dev/null 2>&1 || fail "$command is required"
done

dameng_require_arm64_docker
if [ "$DISPOSABLE" = false ]; then
    docker container inspect "$DATABASE_CONTAINER" >/dev/null 2>&1 || fail "start DM8 with: bash business/scripts/start.sh -dameng"
    [ "$(docker inspect --format '{{.State.Running}}' "$DATABASE_CONTAINER")" = true ] || fail "$DATABASE_CONTAINER is not running"
    [ "$(docker inspect --format '{{ index .Config.Labels "com.addp.business-fixture" }}' "$DATABASE_CONTAINER")" = dameng ] || fail "$DATABASE_CONTAINER is not the ADDP Business fixture"
fi
dameng_validate_local_image || fail "$DAMENG_OFFICIAL_IMAGE does not match the pinned official media"
if [ "$DISPOSABLE" = true ]; then
    docker network create "$NETWORK" >/dev/null
    NETWORK_OWNED=true
    docker run --detach --name "$DATABASE_CONTAINER" --platform linux/arm64 \
        --network "$NETWORK" "$DAMENG_OFFICIAL_IMAGE" >/dev/null
    DATABASE_OWNED=true
    ready=false
    for _ in $(seq 1 120); do
        if dameng_container_ready "$DATABASE_CONTAINER"; then
            ready=true
            break
        fi
        [ "$(docker inspect --format '{{.State.Running}}' "$DATABASE_CONTAINER")" = true ] || fail "isolated DM8 exited before readiness"
        sleep 2
    done
    [ "$ready" = true ] || fail "isolated DM8 did not become ready within 240 seconds"
    fixture_output=$(printf '%s\n' "$DAMENG_BUSINESS_PASSWORD" | bash "$ROOT_DIR/business/dameng/render-init.sh" | dameng_disql "$DATABASE_CONTAINER" 2>&1) || fail "isolated DM8 initialization failed"
    if grep -Eiq 'error\[|\[-[0-9]+\]' <<< "$fixture_output"; then
        fail "isolated DM8 initialization failed"
    fi
    unset fixture_output
else
    dameng_container_ready "$DATABASE_CONTAINER" || fail "$DATABASE_CONTAINER is not ready"
fi
docker container inspect "$TEST_CONTAINER" >/dev/null 2>&1 && fail "refusing to overlap existing test container: $TEST_CONTAINER"
if [ "${#CLEANUP_TABLES[@]}" -gt 0 ]; then
    for table in "${CLEANUP_TABLES[@]}"; do
        printf 'DROP TABLE "%s"."%s";\nEXIT\n' "$DAMENG_BUSINESS_USER" "$table" | dameng_business_disql "$DATABASE_CONTAINER" >/dev/null 2>&1
        remaining=$(printf "SET HEADING OFF\nSET FEEDBACK OFF\nSELECT COUNT(*) FROM USER_OBJECTS WHERE OBJECT_NAME='%s';\nEXIT\n" "$table" | dameng_business_disql "$DATABASE_CONTAINER" 2>/dev/null)
        printf '%s\n' "$remaining" | grep -Eq '^[[:space:]]*0[[:space:]]*$' || fail "owned test table cleanup not proven"
    done
    echo "Explicitly named DM8 test tables cleaned; no table enumeration performed."
    exit 0
fi
docker cp "$DATABASE_CONTAINER:$DAMENG_HOME/drivers/go/dm-go-driver.zip" "$DRIVER_ZIP" >/dev/null
dameng_verify_sha256 "$DAMENG_OFFICIAL_GO_DRIVER_SHA256" "$DRIVER_ZIP" || fail "official Go driver SHA-256 mismatch"
mkdir -p "$DRIVER_DIR"
unzip -q "$DRIVER_ZIP" -d "$DRIVER_DIR"
[ -f "$DRIVER_DIR/dm/go.mod" ] || fail "official Go driver module is missing"

READER_USER="ADDP_READ_$(openssl rand -hex 10 | tr '[:lower:]' '[:upper:]')"
READER_PASSWORD="Ab9_$(openssl rand -hex 16)"
reader_creation=$(printf 'CREATE USER "%s" IDENTIFIED BY "%s";\nEXIT\n' "$READER_USER" "$READER_PASSWORD" | dameng_disql "$DATABASE_CONTAINER" 2>&1) || fail 'cannot create the isolated source reader'
if grep -Eq '\[-[0-9]+\]' <<< "$reader_creation" || ! grep -Fq 'executed successfully' <<< "$reader_creation"; then
    fail 'cannot create the isolated source reader'
fi
READER_OWNED=true
unset reader_creation
reader_grants=$(printf 'GRANT CREATE SESSION TO "%s";\nGRANT SELECT ON ADDP_BUSINESS.ADDP_RELATIONAL_SAMPLE TO "%s";\nGRANT SELECT ON ADDP_BUSINESS.ADDP_ENGINE_PROBE TO "%s";\nEXIT\n' "$READER_USER" "$READER_USER" "$READER_USER" | dameng_disql "$DATABASE_CONTAINER" 2>&1) || fail 'cannot grant the isolated source reader access'
if grep -Eq '\[-[0-9]+\]' <<< "$reader_grants" || [ "$(grep -c 'executed successfully' <<< "$reader_grants")" -ne 3 ]; then
    fail 'cannot grant the isolated source reader access'
fi
unset reader_grants

if [ "$DISPOSABLE" = true ]; then
    control_password="Ab9_$(openssl rand -hex 16)"
    control_output=$(dameng_disql "$DATABASE_CONTAINER" 2>&1 <<SQL
CREATE USER "NODE_CONTROL" IDENTIFIED BY "$control_password";
CREATE TABLE "NODE_CONTROL"."ADDP_RELATIONAL_SAMPLE" (ID BIGINT PRIMARY KEY);
INSERT INTO "NODE_CONTROL"."ADDP_RELATIONAL_SAMPLE" VALUES (2);
COMMIT;
GRANT SELECT ON "NODE_CONTROL"."ADDP_RELATIONAL_SAMPLE" TO "$READER_USER";
EXIT
SQL
) || fail 'cannot create the isolated cross-schema source'
    if grep -Eiq 'error\[|\[-[0-9]+\]' <<< "$control_output"; then
        fail 'cannot create the isolated cross-schema source'
    fi
    unset control_password control_output
fi


# Use only the download portion as a Go proxy. Dependency extraction and the
# licensed driver remain private to this run.
GO_PROXY_ARGS=()
if [ -n "${ADDP_BUILD_GOMODCACHE:-}" ]; then
    [ -d "$ADDP_BUILD_GOMODCACHE/cache/download" ] || fail "Go module download cache is missing"
    GO_PROXY_ARGS=(--volume "$ADDP_BUILD_GOMODCACHE/cache/download:/opt/go-proxy:ro"
                   --env GOPROXY=file:///opt/go-proxy,https://proxy.golang.org)
fi

TEST_CONTAINER_OWNED=true
docker run --rm \
    --name "$TEST_CONTAINER" \
    --platform linux/arm64 \
    --network "$NETWORK" \
    ${GO_PROXY_ARGS[@]+"${GO_PROXY_ARGS[@]}"} \
    --volume "$ROOT_DIR/common:/workspace/common:ro" \
    --volume "$DRIVER_DIR/dm:/opt/dm-driver:ro" \
    --env ADDP_DAMENG_INTEGRATION=1 \
    --env ADDP_DAMENG_DISPOSABLE="$DISPOSABLE" \
    --env ADDP_TEST_DAMENG_HOST="$DATABASE_CONTAINER" \
    --env ADDP_TEST_DAMENG_PORT="$DAMENG_DATABASE_PORT" \
    --env ADDP_TEST_DAMENG_USER="$DAMENG_BUSINESS_USER" \
    --env ADDP_TEST_DAMENG_PASSWORD="$DAMENG_BUSINESS_PASSWORD" \
    --env ADDP_TEST_DAMENG_READER_USER="$READER_USER" \
    --env ADDP_TEST_DAMENG_READER_PASSWORD="$READER_PASSWORD" \
    --env GOTOOLCHAIN=local \
    --workdir /workspace/common \
    "$GO_TEST_IMAGE" \
    bash -ceu '
        cp -a /workspace/common /tmp/common
        cd /tmp/common
        go mod edit -require=dm@v0.0.0 -replace=dm=/opt/dm-driver
        go test -tags dameng_official ./engine/plugins/dameng ./engine/plugins/builtin/general \
            -run "^TestIntegrationDM8(ProviderContract|TypedJSONWrites|GuardedQueryRead)$|^TestGeneralBuiltinPluginsRegistered$|^TestDM8(SelectReadSets|ExactTableSummaryQuery)$" \
            -count=1 -v
    ' 2>&1 | tee "$WORK_DIR/provider.log"

if grep -q -- '--- SKIP:' "$WORK_DIR/provider.log"; then
    fail "DM8 Provider gate refuses skipped tests"
fi

if [ "$DISPOSABLE" = true ]; then
    PYTHONPATH="$ROOT_DIR" DM8_PROBE_CONTAINER="$DATABASE_CONTAINER" DM8_PROBE_ADMIN="$DAMENG_DATABASE_PASSWORD" \
        DM8_PROBE_READER="$READER_USER" DM8_PROBE_PASSWORD="$READER_PASSWORD" python3 - <<'PY'
from importlib import import_module
import json
import os

audit = import_module("scripts.test.dameng-source-audit")
report = audit.disposable_probe(*(os.environ[f"DM8_PROBE_{key}"] for key in ("CONTAINER", "ADMIN", "READER", "PASSWORD")))
print("DM8 native audit:", json.dumps(report, sort_keys=True))
PY
fi

residual=$(printf "SET HEADING OFF\nSET FEEDBACK OFF\nSELECT COUNT(*) FROM USER_OBJECTS WHERE OBJECT_TYPE = 'TABLE' AND OBJECT_NAME = 'ADDP_DM8_PROVIDER_CONTRACT';\nEXIT\n" | dameng_business_disql "$DATABASE_CONTAINER" 2>/dev/null)
printf '%s\n' "$residual" | grep -Eq '(^|[[:space:]])0([[:space:]]|$)' || fail "DM8 Provider test table residue remains"
docker container inspect "$TEST_CONTAINER" >/dev/null 2>&1 && fail "DM8 Provider test container residue remains"

echo "DM8 Provider T2 passed in Linux ARM64 Docker."
