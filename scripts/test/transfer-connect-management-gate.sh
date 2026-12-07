#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
d=$(mktemp -d "${TMPDIR:-/tmp}/addp-connect-management.XXXXXXXX")
postgres_image=postgres:15@sha256:74e110c41804365e3915fcc09d5e7a1eff50161aaa94d5da0e58e0cd75ae509c
image_fixture=
network="addp-connect-management-$(openssl rand -hex 6)"
broker="$network-broker"
connect="$network-connect"
peer="$network-peer"
source="$network-postgres"
cleanup() {
    local status=$?
    if [[ $status != 0 ]]; then
        docker logs --tail 80 "$connect" >&2 || true
        docker logs --tail 80 "$peer" >&2 || true
    fi
    if [[ -n $image_fixture ]]; then docker rm -v "$image_fixture" >/dev/null 2>&1 || true; fi
    docker rm -fv "$connect" "$peer" "$broker" "$source" >/dev/null 2>&1 || true
    docker network rm "$network" >/dev/null 2>&1 || true
    rm -rf "$d"
}
trap cleanup EXIT
docker build --iidfile "$d/connect-image" "$root/transfer/connect"
connect_image=$(cat "$d/connect-image")
python3 - "$root" "$d" <<'PYACCESS'
import runpy
import sys
from pathlib import Path

destination = Path(sys.argv[2]) / "access"
prepare = runpy.run_path(str(Path(sys.argv[1]) / "scripts/prod/connect-access.py"))["prepare"]
prepare(destination)
before = (destination / "transfer/password").read_bytes()
prepare(destination)
assert before == (destination / "transfer/password").read_bytes()
assert before != (destination / "operator/password").read_bytes()
PYACCESS
image_fixture=$(docker create --network none "$connect_image")
docker cp "$image_fixture:/kafka/libs" "$d/libs"
docker rm -v "$image_fixture" >/dev/null
image_fixture=
mkdir -p "$d/tests"
javac --release 17 -cp "$d/libs/*" -d "$d/tests" "$root/transfer/connect/test/ConnectManagementProbe.java"
cat > "$d/access.properties" <<'EOF'
addp-transfer=transfer-fixture
addp-cdc-operator=operator-fixture
unassigned=unassigned-fixture
EOF
cat > "$d/host.jaas" <<EOF
KafkaConnect {
  org.apache.kafka.connect.rest.basic.auth.extension.PropertyFileLoginModule required
  file="$d/access.properties";
};
EOF
java -Djava.security.auth.login.config="$d/host.jaas" -cp "$d/tests:$d/libs/*" ConnectManagementProbe

docker network create --internal "$network" >/dev/null
docker run -d --name "$broker" --network "$network" --network-alias broker \
    docker.redpanda.com/redpandadata/redpanda:v24.3.18 \
    redpanda start --mode=dev-container --smp 1 --memory 256M --overprovisioned \
    --kafka-addr 0.0.0.0:29092 --advertise-kafka-addr broker:29092 >/dev/null
for _ in $(seq 1 30); do
    if docker exec "$broker" rpk cluster info -X brokers=broker:29092 >/dev/null 2>&1; then break; fi
    sleep 1
done
docker run -d --name "$source" --network "$network" --network-alias cdc-source \
    -e POSTGRES_PASSWORD=source-fixture "$postgres_image" -c wal_level=logical -c log_disconnections=on -c "log_line_prefix=%m [%p] " >/dev/null
sql() { docker exec -e PGPASSWORD=source-fixture "$source" psql -XAtq -h 127.0.0.1 -U postgres -d postgres -v ON_ERROR_STOP=1 -c "$1"; }
for _ in $(seq 1 25); do
    if sql 'SELECT 1' >/dev/null 2>&1; then break; fi
    sleep 1
done
sql 'CREATE TABLE public.orders (id integer PRIMARY KEY); INSERT INTO public.orders VALUES (1);'
start_connect() {
    local container=$1 alias=$2
    docker run -d --name "$container" --network "$network" --network-alias "$alias" \
    -e BOOTSTRAP_SERVERS=broker:29092 -e GROUP_ID=connect-control-fixture \
    -e CONFIG_STORAGE_TOPIC=fixture-configs -e OFFSET_STORAGE_TOPIC=fixture-offsets -e STATUS_STORAGE_TOPIC=fixture-status \
    -e CONFIG_STORAGE_REPLICATION_FACTOR=1 -e OFFSET_STORAGE_REPLICATION_FACTOR=1 -e STATUS_STORAGE_REPLICATION_FACTOR=1 \
    -e CONNECT_CONNECT_PROTOCOL=sessioned \
    -e CONNECT_LISTENERS=https://0.0.0.0:8083 \
    -e ADVERTISED_HOST_NAME="$alias" -e ADVERTISED_PORT=8083 \
    -e CONNECT_REST_ADVERTISED_LISTENER=https \
    -e CONNECT_LISTENERS_HTTPS_SSL_KEYSTORE_TYPE=PKCS12 \
    -e CONNECT_LISTENERS_HTTPS_SSL_KEYSTORE_LOCATION=/run/addp-connect/keystore.p12 \
    -e CONNECT_LISTENERS_HTTPS_SSL_TRUSTSTORE_TYPE=PKCS12 \
    -e CONNECT_REST_EXTENSION_CLASSES=io.addp.cdc.ConnectManagementAccess \
    -e CONNECT_ADDP_CDC_SOURCE_PUBLIC_KEY_FILE=/run/addp-connect/cdc-source-public.pem \
    -e KAFKA_OPTS=-Djava.security.auth.login.config=/run/addp-connect/login.conf \
    -e ENABLE_JOLOKIA=false -e ENABLE_APICURIO_CONVERTERS=false \
    --mount "type=bind,source=$d/access/server,target=/run/addp-connect,readonly" \
    "$connect_image" >/dev/null
}
start_connect "$connect" kafka-connect
control="addp-transfer:$(<"$d/access/transfer/password")"
operator="addp-cdc-operator:$(<"$d/access/operator/password")"
path=addp-cdc-00112233445566778899aabbccddeeff-g1
endpoint=https://kafka-connect:8083
for _ in $(seq 1 60); do
    if docker exec "$connect" curl -fsS --cacert /run/addp-connect/ca.pem --max-time 2 -u "$control" "$endpoint/connectors" >/dev/null 2>&1; then break; fi
    sleep 1
done
result() {
    local wanted=$1 method=$2 suffix=$3 received
    shift 3
    received=$(docker exec "$connect" curl -sS --cacert /run/addp-connect/ca.pem --max-time 15 -o /tmp/access-response -w '%{http_code}' -X "$method" "$endpoint/$suffix" "$@")
    [[ $received == "$wanted" ]] || {
        printf '%s /%s returned %s, expected %s\n' "$method" "$suffix" "$received" "$wanted" >&2
        return 1
    }
    printf '%s /%s -> %s\n' "$method" "$suffix" "$received"
}
result 401 GET connectors
result 403 GET "connectors?expand=info" -u "$operator"
result 403 POST "addp/cdc-source/$(printf '%064d' 0)/activate" -u "$operator"
docker exec "$connect" test ! -e /run/addp-connect/cdc-source-private.pem
result 200 GET connectors -u "$operator"
result 403 GET "connectors/$path/config" -u "$operator"
result 403 PUT "connectors/$path/resume" -u "$operator"
result 403 PUT "connectors/$path/config" -u "$operator"
result 403 PUT "connectors/foreign/stop" -u "$operator"
result 404 GET "connectors/$path/status" -u "$operator"
result 200 GET connector-plugins -u "$control"
(
    cd "$root/system/backend"
    ADDP_TEST_CDC_GUARD_CONNECT_CONTAINER="$connect" ADDP_TEST_CDC_GUARD_POSTGRES_CONTAINER="$source" \
        ADDP_TEST_CDC_GUARD_SIGNING_KEY="$d/access/system/cdc-source-private.pem" \
        go test ./internal/api -run '^TestCDCSourceLeaseStopsPostgresReplication$' -v -count=1
)

fixture='{"connector.class":"io.debezium.connector.postgresql.PostgresConnector","database.hostname":"cdc-source","database.port":"5432","database.user":"postgres","database.password":"source-fixture","database.dbname":"postgres","topic.prefix":"'"$path"'","plugin.name":"pgoutput","slot.name":"fixture_slot","publication.name":"fixture_pub","publication.autocreate.mode":"filtered","table.include.list":"public.orders","tasks.max":"1"}'
result 201 PUT "connectors/$path/config" -u "$control" -H 'Content-Type: application/json' --data "$fixture"
await_slot() {
    local state=$1 value
    for _ in $(seq 1 25); do
        value=$(sql "SELECT CASE WHEN active THEN active_pid::text ELSE 'inactive' END FROM pg_replication_slots WHERE slot_name='fixture_slot'") || return 1
        if [[ $state == active && $value =~ ^[1-9][0-9]*$ ]]; then
            printf '%s\n' "$value"
            return 0
        fi
        if [[ $state == inactive && $value == inactive ]]; then return 0; fi
        sleep 1
    done
    printf "PostgreSQL fixture_slot did not reach %s with the expected replication PID state\n" "$state" >&2
    return 1
}
await_slot active >/dev/null
start_connect "$peer" kafka-connect-2
endpoint=https://kafka-connect-2:8083
peer_ready=false
for _ in $(seq 1 60); do
    if docker exec "$connect" curl -fsS --cacert /run/addp-connect/ca.pem --max-time 2 -u "$operator" \
        "$endpoint/connectors/$path/status" >/dev/null 2>&1 &&
        docker logs "$peer" 2>&1 | grep -F 'Finished starting connectors and tasks' >/dev/null; then
        peer_ready=true
        break
    fi
    sleep 1
done
if [[ $peer_ready != true ]]; then
    echo 'Peer Connect did not finish starting connectors and tasks' >&2
    exit 1
fi
# A peer can trigger reassignment. Observe the fixture slot again just before stop.
original_pid=$(await_slot active)
result 204 PUT "connectors/$path/stop" -u "$operator"
await_slot inactive
[[ $(sql "SELECT COUNT(*) FROM pg_stat_activity WHERE pid = $original_pid") == 0 ]]
printf 'PostgreSQL observed replication PID %s disconnect; fixture_slot retained\n' "$original_pid"
result 403 PUT "connectors/$path/resume" -u "$operator"
run_resume_assertion() {
    (
        cd "$root/transfer/backend"
        ADDP_TEST_CDC_RESUME_CONNECT_CONTAINER="$peer" ADDP_TEST_CDC_RESUME_CONNECTOR="$path" \
            go test ./internal/capture -run "^TestIntegrationPostgresCDCResumeSourceOffset$/$1$" -v -count=1
    ) | tee "$d/resume-$1.log"
    grep -F -- "--- PASS: TestIntegrationPostgresCDCResumeSourceOffset/$1 " "$d/resume-$1.log"
}
expect_order_event() {
    local offset=$1 op=$2 id=$3
    docker exec "$broker" timeout 25s rpk topic consume "$path.public.orders" -X brokers=broker:29092 \
        -p 0 -o "$offset" -n 1 -f '%v\n' |
        python3 -c 'import json, sys
record = json.load(sys.stdin)
event = record.get("payload", record)
actual = (event["op"], event["after"]["id"])
expected = (sys.argv[1], int(sys.argv[2]))
if actual != expected:
    raise SystemExit(f"expected {expected}, got {actual}")
print(f"Kafka event at offset {sys.argv[3]}: op={actual[0]} order={actual[1]}")
' "$op" "$id" "$offset"
}
expect_order_event 0 r 1
sql 'INSERT INTO public.orders VALUES (2);'
run_resume_assertion original_offset
resumed_pid=$(await_slot active)
[[ $original_pid != "$resumed_pid" ]]
printf 'Transfer identity resumed replication with PID %s on fixture_slot\n' "$resumed_pid"
expect_order_event 1 c 2

# Simulate a missing persisted source offset on the same stopped connector.
# The original slot and the target apply facts are kept for the refusal check.
result 204 PUT "connectors/$path/stop" -u "$operator"
await_slot inactive
result 200 DELETE "connectors/$path/offsets" -u "$control"
run_resume_assertion missing_offset
[[ $(sql "SELECT active FROM pg_replication_slots WHERE slot_name='fixture_slot'") == f ]]
echo 'Transfer refused resume with lost source offset; original PostgreSQL slot remains inactive'
