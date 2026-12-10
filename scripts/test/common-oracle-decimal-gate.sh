#!/usr/bin/env bash
# Verify Oracle catalog/typed writes in a disposable database, or an explicit
# existing instance's catalog with --read-only (no fixture or business writes).
# ADDP_T2_HOSTED_ONLY=oracle
# ADDP_T2_INPUT_FILES=business/oracle/ common/engine/plugins/oracle/ common/engine/plugin/ common/engine/registry/ common/datatype/ common/dataitem/ common/middleware/i18n/ common/go.mod common/go.sum go.work go.work.sum transfer/backend/internal/executor/ transfer/backend/internal/models/ transfer/backend/go.mod transfer/backend/go.sum

set -euo pipefail

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
CONTAINER_NAME=addp-oracle-decimal-disposable
ORACLE_IMAGE='gvenzl/oracle-free:23-slim@sha256:fbbd3023d5abc33e36d3814816e6fd740e8efabeaa70cf470ddeab5874a3f6f8'
SPATIAL_INTEGRATION=0
reader_password=
TEST_PATTERN='^TestIntegrationOracle(DecimalTableWriteDefinition|TypedJSONWrites|PartitionedApplyScalarTypeMatrix|ReadOnlyCatalog)$'
ORACLE_PASSWORD='addp_oracle_sys_password'
ORACLE_USER=addp
ORACLE_APP_PASSWORD='addp_oracle_password'
CONTAINER_OWNED=false
MODE=${1:-test}
OWNER=oracle-native-test
if [[ "$MODE" == online-* ]]; then
    [ "${GITHUB_ACTIONS:-}/${RUNNER_OS:-}/${ADDP_ONLINE_HOST:-}/${ONLINE_SUITE_INPUT:-}" = "true/Linux/1/oracle-consumer-flow" ] ||
        { echo "disposable Hosted Oracle required" >&2; exit 1; }
    CONTAINER_NAME=addp-oracle-source-online
    OWNER="oracle-consumer-flow:${GITHUB_RUN_ID:?}:${GITHUB_RUN_ATTEMPT:?}"
fi
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-common-oracle-decimal.XXXXXX")

check_owned() {
    [ "$(docker inspect --format '{{index .Config.Labels "com.addp.online-fixture"}}' "$CONTAINER_NAME")" = "$OWNER" ]
}

admin_sql() {
    docker exec -i "$CONTAINER_NAME" sh -c 'exec sqlplus -s "system/$ORACLE_PASSWORD@//localhost:1521/FREEPDB1"'
}

create_node_table() {
    local schema table value create_schema result
    case "$1" in
        online-node-outside) schema=NODE_CONTROL; table=CUSTOMER_LOCATIONS; value=ORACLE-OUTSIDE ;;
        online-node-namespace) schema=ADDP; table=NODE_GRANT_FUTURE; value=ORACLE-NODE-FUTURE ;;
        online-node-root) schema=NODE_FUTURE; table=NODE_GRANT_FUTURE; value=ORACLE-ROOT-FUTURE ;;
    esac
    create_schema=''
    if [ "$schema" != ADDP ]; then
        create_schema="CREATE USER $schema NO AUTHENTICATION DEFAULT TABLESPACE USERS QUOTA 1M ON USERS;"
    fi
    admin_sql <<SQL
WHENEVER SQLERROR EXIT FAILURE ROLLBACK
$create_schema
CREATE TABLE $schema.$table (id NUMBER(10) PRIMARY KEY, name VARCHAR2(120 CHAR) NOT NULL);
INSERT INTO $schema.$table VALUES (1, '$value');
COMMIT;
GRANT SELECT ON $schema.$table TO BUSINESS_READER;
CREATE AUDIT POLICY ADDP_READ_${schema} ACTIONS SELECT ON $schema.$table;
AUDIT POLICY ADDP_READ_${schema} BY BUSINESS_READER;
EXIT SUCCESS
SQL

    # A just-created Oracle table can still reject a read-only snapshot with ORA-01466.
    # Measure fixture readiness as SYSTEM, outside the consumer's audit window.
    local deadline=$((SECONDS + 15))
    while true; do
        if result=$(admin_sql <<SQL
WHENEVER SQLERROR EXIT FAILURE ROLLBACK
SET PAGESIZE 0 HEADING OFF FEEDBACK OFF VERIFY OFF
SET TRANSACTION READ ONLY;
SELECT name FROM $schema.$table WHERE id=1;
ROLLBACK;
EXIT SUCCESS
SQL
        ); then
            grep -Eq "^[[:space:]]*${value}[[:space:]]*$" <<< "$result" || {
                echo "Oracle fixture row missing: $schema.$table" >&2
                return 1
            }
            return 0
        fi
        if [[ "$result" != *ORA-01466:* || "$SECONDS" -ge "$deadline" ]]; then
            echo "$result" >&2
            return 1
        fi
        sleep 0.25
    done
}

cleanup() {
    local status=$?
    trap - EXIT
    set +e
    if [ "$CONTAINER_OWNED" = true ] && docker container inspect "$CONTAINER_NAME" >/dev/null 2>&1; then
        if [ "$status" -ne 0 ] && [ "$MODE" != online-start ]; then
            docker logs "$CONTAINER_NAME" > "$WORK_DIR/oracle-container.log" 2>&1
            tail -n 200 "$WORK_DIR/oracle-container.log" >&2
        fi
        docker rm --force --volumes "$CONTAINER_NAME" >/dev/null 2>&1 || status=1
        if docker container inspect "$CONTAINER_NAME" >/dev/null 2>&1; then
            echo "Oracle gate left its owned container behind: $CONTAINER_NAME" >&2
            status=1
        fi
    fi
    case "$WORK_DIR" in
        "${TMPDIR:-/tmp}"/addp-common-oracle-decimal.*) rm -rf "$WORK_DIR" ;;
    esac
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

case "${1:-}" in
    --read-only)
        if [ "$#" -ne 1 ]; then
            echo "read-only Oracle verification accepts no additional arguments" >&2
            exit 2
        fi
        for required in ADDP_TEST_ORACLE_HOST ADDP_TEST_ORACLE_PORT ADDP_TEST_ORACLE_SERVICE_NAME ADDP_TEST_ORACLE_USER ADDP_TEST_ORACLE_PASSWORD; do
            if [ -z "${!required:-}" ]; then
                echo "$required is required for read-only Oracle verification" >&2
                exit 2
            fi
        done
        command -v go >/dev/null || { echo "go is required" >&2; exit 1; }
        cd "$ROOT_DIR/common"
        ADDP_ORACLE_READONLY_INTEGRATION=1 \
            go test ./engine/plugins/oracle -run '^TestIntegrationOracleReadOnlyCatalog$' \
            -count=1 -v 2>&1 | tee "$WORK_DIR/oracle-readonly.log"
        if grep -q -- '--- SKIP:' "$WORK_DIR/oracle-readonly.log"; then
            echo "read-only Oracle verification refuses skipped tests" >&2
            exit 1
        fi
        exit 0
        ;;
    online-stop)
        if docker container inspect "$CONTAINER_NAME" >/dev/null 2>&1; then
            check_owned
            volumes=$(docker inspect --format '{{range .Mounts}}{{if eq .Type "volume"}}{{println .Name}}{{end}}{{end}}' "$CONTAINER_NAME")
            docker rm --force --volumes "$CONTAINER_NAME" >/dev/null
            for volume in $volumes; do
                [ -z "$(docker volume ls -q --filter "name=^$volume$")" ]
            done
        fi
        [ -z "$(docker ps -aq --filter "label=com.addp.online-fixture=$OWNER")" ]
        echo 'Oracle Hosted source cleanup passed'
        exit 0
        ;;
    online-node-outside|online-node-namespace|online-node-root)
        check_owned
        create_node_table "$MODE"
        exit
        ;;
    online-audit)
        check_owned
        admin_sql <<'SQL'
WHENEVER SQLERROR EXIT FAILURE
SET PAGESIZE 0 HEADING OFF FEEDBACK OFF VERIFY OFF LINESIZE 200 TRIMOUT ON
SELECT sessionid || ':' || statement_id || ':' || MAX(return_code)
FROM unified_audit_trail
WHERE dbusername='BUSINESS_READER' AND action_name='SELECT'
  AND (object_schema, object_name) IN (('ADDP','CUSTOMER_LOCATIONS'),('ADDP','ORDERS'),
      ('NODE_CONTROL','CUSTOMER_LOCATIONS'),('ADDP','NODE_GRANT_FUTURE'),('NODE_FUTURE','NODE_GRANT_FUTURE'))
GROUP BY sessionid, statement_id
ORDER BY min(event_timestamp_utc), sessionid, statement_id;
EXIT SUCCESS
SQL
        exit
        ;;
    --spatial|online-start)
        if [ "$#" -ne 1 ]; then
            echo "spatial Oracle verification accepts no additional arguments" >&2
            exit 2
        fi
        ORACLE_IMAGE='gvenzl/oracle-free:23@sha256:e2763af84ecc345d48e4e3fe7999d0b7bb57885b6e0166051acd5f62e27eb605'
        SPATIAL_INTEGRATION=1
        TEST_PATTERN='^TestIntegrationOracle(DecimalTableWriteDefinition|TypedJSONWrites|PartitionedApplyScalarTypeMatrix|ReadOnlyCatalog|SpatialDelete|GuardedQueryRead)$'
        ;;
    '')
        if [ "$#" -ne 0 ]; then
            echo "Oracle verification accepts no empty arguments" >&2
            exit 2
        fi
        ;;
    *) echo "unknown Oracle verification mode: $1" >&2; exit 2 ;;
esac

for command in docker go; do
    if ! command -v "$command" >/dev/null 2>&1; then
        echo "$command is required for the disposable Oracle decimal gate" >&2
        exit 1
    fi
done
if docker container inspect "$CONTAINER_NAME" >/dev/null 2>&1; then
    echo "refusing to replace existing container: $CONTAINER_NAME" >&2
    exit 1
fi

CONTAINER_OWNED=true
docker run --detach \
    --name "$CONTAINER_NAME" \
    --label "com.addp.online-fixture=$OWNER" \
    --publish 127.0.0.1::1521 \
    --env "ORACLE_PASSWORD=$ORACLE_PASSWORD" \
    --env "APP_USER=$ORACLE_USER" \
    --env "APP_USER_PASSWORD=$ORACLE_APP_PASSWORD" \
    "$ORACLE_IMAGE" >/dev/null

ready=false
for _ in $(seq 1 120); do
    if docker exec "$CONTAINER_NAME" healthcheck.sh >/dev/null 2>&1; then
        ready=true
        break
    fi
    if [ "$(docker inspect --format '{{.State.Running}}' "$CONTAINER_NAME" 2>/dev/null || true)" != "true" ]; then
        echo "Oracle disposable container exited before readiness" >&2
        exit 1
    fi
    sleep 5
done
if [ "$ready" != true ]; then
    echo "Oracle disposable container did not become ready within 600 seconds" >&2
    exit 1
fi

host_mapping=$(docker port "$CONTAINER_NAME" 1521/tcp)
host_port=${host_mapping##*:}
case "$host_port" in
    ''|*[!0-9]*)
        echo "cannot determine disposable Oracle host port from: $host_mapping" >&2
        exit 1
        ;;
esac

if [ "$SPATIAL_INTEGRATION" = 1 ]; then
    seed_business_samples() {
        ORACLE_CONTAINER="$CONTAINER_NAME" ORACLE_APP_USER="$ORACLE_USER" \
            ORACLE_APP_PASSWORD="$ORACLE_APP_PASSWORD" bash "$ROOT_DIR/business/oracle/test-data.sh"
    }
    sample_sql() {
        docker exec -i "$CONTAINER_NAME" sqlplus -s "$ORACLE_USER/$ORACLE_APP_PASSWORD@//localhost:1521/FREEPDB1"
    }
    seed_business_samples
    # Keep the disposable credential within the length supported by the Go Oracle driver.
    reader_password="Addp$(openssl rand -hex 12)"
    if ! admin_sql > "$WORK_DIR/seed-reader.log" 2>&1 <<SQL
WHENEVER SQLERROR EXIT FAILURE ROLLBACK
CREATE USER business_reader IDENTIFIED BY "$reader_password";
GRANT CREATE SESSION TO business_reader;
GRANT SELECT ON ADDP.CUSTOMER_LOCATIONS TO business_reader;
GRANT SELECT ON ADDP.ORDERS TO business_reader;
CREATE AUDIT POLICY ADDP_SQL_SOURCE_READ ACTIONS SELECT ON ADDP.CUSTOMER_LOCATIONS, SELECT ON ADDP.ORDERS;
AUDIT POLICY ADDP_SQL_SOURCE_READ BY BUSINESS_READER;
EXIT SUCCESS
SQL
    then
        sed "s/$reader_password/[redacted]/g" "$WORK_DIR/seed-reader.log" >&2
        exit 1
    fi
    if [ "$MODE" = online-start ]; then
        umask 077
        ADDP_ORACLE_READER_PASSWORD="$reader_password" python3 - "$host_port" "${ADDP_ONLINE_SECRET_DIR:?}/oracle-engine.json" <<'PYTHON'
import json
import os
from pathlib import Path
import sys

port, output = sys.argv[1:]
descriptor = {
    "engine_type": "oracle", "engine_origin": "general",
    "name": "Oracle isolated source",
    "description": "Oracle Develop source authorization fixture",
    "connection_info": {
        "host": "127.0.0.1", "port": int(port), "service_name": "FREEPDB1",
        "user": "business_reader", "password": os.environ["ADDP_ORACLE_READER_PASSWORD"],
    },
}
with Path(output).open("x") as file:
    json.dump(descriptor, file)
PYTHON
        CONTAINER_OWNED=false
        echo 'Oracle Hosted source ready'
        exit 0
    fi
    create_node_table online-node-root
    sample_sql <<'SQL'
WHENEVER SQLERROR EXIT FAILURE ROLLBACK
UPDATE customers SET name = 'edited before reseeding' WHERE id = 1;
DELETE FROM orders WHERE id = 1002;
COMMIT;
SQL
    seed_business_samples
    sample_sql <<'SQL'
WHENEVER SQLERROR EXIT FAILURE
DECLARE
  kept NUMBER;
  restored NUMBER;
BEGIN
  SELECT COUNT(*) INTO kept FROM customers WHERE id = 1 AND name = 'edited before reseeding';
  SELECT COUNT(*) INTO restored FROM orders WHERE id = 1002 AND amount = 88;
  IF kept <> 1 OR restored <> 1 THEN
    RAISE_APPLICATION_ERROR(-20002, 'Oracle business samples did not preserve the edit and restore the missing row');
  END IF;
END;
/
SQL
fi

cd "$ROOT_DIR/common"
ADDP_TEST_ORACLE_READER_PASSWORD="$reader_password" \
ADDP_ORACLE_SPATIAL_INTEGRATION="$SPATIAL_INTEGRATION" \
ADDP_ORACLE_DECIMAL_INTEGRATION=1 \
ADDP_ORACLE_JSON_INTEGRATION=1 \
ADDP_ORACLE_INTEGRATION=1 \
ADDP_ORACLE_READONLY_INTEGRATION=1 \
ADDP_TEST_ORACLE_HOST=127.0.0.1 \
ADDP_TEST_ORACLE_PORT="$host_port" \
ADDP_TEST_ORACLE_SERVICE_NAME=FREEPDB1 \
ADDP_TEST_ORACLE_USER="$ORACLE_USER" \
ADDP_TEST_ORACLE_PASSWORD="$ORACLE_APP_PASSWORD" \
ADDP_TEST_ORACLE_ADMIN_PASSWORD="$ORACLE_PASSWORD" \
    go test ./engine/plugins/oracle \
    -run "$TEST_PATTERN" \
    -count=1 -v 2>&1 | tee "$WORK_DIR/common-oracle-decimal.log"

if grep -q -- '--- SKIP:' "$WORK_DIR/common-oracle-decimal.log"; then
    echo "Common Oracle decimal gate refuses skipped tests" >&2
    exit 1
fi

# Exercise the production Transfer delete/prepare/session composition with a
# synthetic source and this same owned Oracle instance, never a saved task.
cd "$ROOT_DIR/transfer/backend"
ADDP_TRANSFER_ORACLE_REPLACE_INTEGRATION=1 \
ADDP_ORACLE_SPATIAL_INTEGRATION="$SPATIAL_INTEGRATION" \
ADDP_TEST_ORACLE_HOST=127.0.0.1 \
ADDP_TEST_ORACLE_PORT="$host_port" \
ADDP_TEST_ORACLE_SERVICE_NAME=FREEPDB1 \
ADDP_TEST_ORACLE_USER="$ORACLE_USER" \
ADDP_TEST_ORACLE_PASSWORD="$ORACLE_APP_PASSWORD" \
    go test ./internal/executor -run '^TestIntegrationTransferOracleReplace$' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/transfer-oracle-replace.log"

if grep -q -- '--- SKIP:' "$WORK_DIR/transfer-oracle-replace.log"; then
    echo "Transfer Oracle replace gate refuses skipped tests" >&2
    exit 1
fi
