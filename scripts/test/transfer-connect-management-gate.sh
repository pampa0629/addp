#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
d=$(mktemp -d "${TMPDIR:-/tmp}/addp-connect-management.XXXXXXXX")
connect_image=quay.io/debezium/connect:3.6.0.Final@sha256:698f0559e667a242f962221079e75917b2b7a3ad4de62661e977628da0e33b45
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
image_fixture=$(docker create --network none "$connect_image")
docker cp "$image_fixture:/kafka/libs" "$d/libs"
docker rm -v "$image_fixture" >/dev/null
image_fixture=
mkdir -p "$d/classes/META-INF/services" "$d/tests"
printf '%s\n' io.addp.cdc.ConnectManagementAccess > "$d/classes/META-INF/services/org.apache.kafka.connect.rest.ConnectRestExtension"
javac --release 17 -cp "$d/libs/*" -d "$d/classes" "$root/transfer/connect/control/io/addp/cdc/ConnectManagementAccess.java"
javac --release 17 -cp "$d/classes:$d/libs/*" -d "$d/tests" "$root/transfer/connect/test/ConnectManagementProbe.java"
jar cf "$d/addp-connect-management.jar" -C "$d/classes" .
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
java -Djava.security.auth.login.config="$d/host.jaas" -cp "$d/classes:$d/tests:$d/libs/*" ConnectManagementProbe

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
    -e POSTGRES_PASSWORD=source-fixture "$postgres_image" -c wal_level=logical >/dev/null
sql() { docker exec -e PGPASSWORD=source-fixture "$source" psql -XAtq -h 127.0.0.1 -U postgres -d postgres -v ON_ERROR_STOP=1 -c "$1"; }
for _ in $(seq 1 25); do
    if sql 'SELECT 1' >/dev/null 2>&1; then break; fi
    sleep 1
done
sql 'CREATE TABLE public.orders (id integer PRIMARY KEY); INSERT INTO public.orders VALUES (1);'
cat > "$d/native.jaas" <<'EOF'
KafkaConnect {
  org.apache.kafka.connect.rest.basic.auth.extension.PropertyFileLoginModule required
  file="/policy/users";
};
EOF
keytool -genkeypair -alias fixture -dname 'CN=Connect management gate' -ext 'SAN=dns:leader,dns:follower' \
    -keyalg RSA -keysize 2048 -validity 2 -storetype PKCS12 -keystore "$d/tls.p12" \
    -storepass fixture-tls -keypass fixture-tls -noprompt >/dev/null 2>&1
keytool -exportcert -rfc -alias fixture -keystore "$d/tls.p12" -storepass fixture-tls -file "$d/tls.crt" >/dev/null 2>&1
keytool -importcert -noprompt -alias fixture -file "$d/tls.crt" -storetype PKCS12 \
    -keystore "$d/trust.p12" -storepass fixture-tls >/dev/null 2>&1
chmod 644 "$d/tls.p12" "$d/trust.p12"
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
    -e CONNECT_LISTENERS_HTTPS_SSL_KEYSTORE_LOCATION=/policy/tls.p12 \
    -e CONNECT_LISTENERS_HTTPS_SSL_KEYSTORE_PASSWORD=fixture-tls \
    -e CONNECT_LISTENERS_HTTPS_SSL_KEY_PASSWORD=fixture-tls \
    -e CONNECT_LISTENERS_HTTPS_SSL_TRUSTSTORE_TYPE=PKCS12 \
    -e CONNECT_LISTENERS_HTTPS_SSL_TRUSTSTORE_LOCATION=/policy/trust.p12 \
    -e CONNECT_LISTENERS_HTTPS_SSL_TRUSTSTORE_PASSWORD=fixture-tls \
    --mount "type=bind,source=$d/tls.p12,target=/policy/tls.p12,readonly" \
    --mount "type=bind,source=$d/trust.p12,target=/policy/trust.p12,readonly" \
    --mount "type=bind,source=$d/tls.crt,target=/policy/tls.crt,readonly" \
    -e CONNECT_REST_EXTENSION_CLASSES=io.addp.cdc.ConnectManagementAccess \
    -e KAFKA_OPTS=-Djava.security.auth.login.config=/policy/jaas \
    -e ENABLE_JOLOKIA=false -e ENABLE_APICURIO_CONVERTERS=false \
    --mount "type=bind,source=$d/native.jaas,target=/policy/jaas,readonly" \
    --mount "type=bind,source=$d/access.properties,target=/policy/users,readonly" \
    --mount "type=bind,source=$d/addp-connect-management.jar,target=/kafka/libs/addp-connect-management.jar,readonly" \
    "$connect_image" >/dev/null
}
start_connect "$connect" leader
control=addp-transfer:transfer-fixture
operator=addp-cdc-operator:operator-fixture
path=addp-cdc-00112233445566778899aabbccddeeff-g1
endpoint=https://leader:8083
for _ in $(seq 1 60); do
    if docker exec "$connect" curl -fsS --cacert /policy/tls.crt --max-time 2 -u "$control" "$endpoint/connectors" >/dev/null 2>&1; then break; fi
    sleep 1
done
result() {
    local wanted=$1 method=$2 suffix=$3 received
    shift 3
    received=$(docker exec "$connect" curl -sS --cacert /policy/tls.crt --max-time 15 -o /tmp/access-response -w '%{http_code}' -X "$method" "$endpoint/$suffix" "$@")
    [[ $received == "$wanted" ]] || {
        printf '%s /%s returned %s, expected %s\n' "$method" "$suffix" "$received" "$wanted" >&2
        return 1
    }
    printf '%s /%s -> %s\n' "$method" "$suffix" "$received"
}
result 401 GET connectors
result 403 GET "connectors?expand=info" -u "$operator"
result 200 GET connectors -u "$operator"
result 403 GET "connectors/$path/config" -u "$operator"
result 403 PUT "connectors/$path/resume" -u "$operator"
result 403 PUT "connectors/$path/config" -u "$operator"
result 403 PUT "connectors/foreign/stop" -u "$operator"
result 404 GET "connectors/$path/status" -u "$operator"
result 200 GET connector-plugins -u "$control"
fixture='{"connector.class":"io.debezium.connector.postgresql.PostgresConnector","database.hostname":"cdc-source","database.port":"5432","database.user":"postgres","database.password":"source-fixture","database.dbname":"postgres","topic.prefix":"fixture_events","plugin.name":"pgoutput","slot.name":"fixture_slot","publication.name":"fixture_pub","publication.autocreate.mode":"filtered","table.include.list":"public.orders","tasks.max":"1"}'
result 201 PUT "connectors/$path/config" -u "$control" -H 'Content-Type: application/json' --data "$fixture"
await_slot() {
    local state=$1 value
    for _ in $(seq 1 25); do
        value=$(sql "SELECT active FROM pg_replication_slots WHERE slot_name='fixture_slot'")
        if [[ $value == "$state" ]]; then return 0; fi
        sleep 1
    done
    printf "PostgreSQL slot did not become active=%s\n" "$state" >&2
    printf "PostgreSQL slot did not become active=%s\n" "$state" >&2
    return 1
}
await_slot t
original_pid=$(sql "SELECT active_pid FROM pg_replication_slots WHERE slot_name='fixture_slot'")
start_connect "$peer" follower
endpoint=https://follower:8083
for _ in $(seq 1 60); do
    if docker exec "$connect" curl -fsS --cacert /policy/tls.crt --max-time 2 -u "$operator" \
        "$endpoint/connectors/$path/status" >/dev/null 2>&1 &&
        docker logs "$peer" 2>&1 | rg 'Finished starting connectors and tasks' >/dev/null; then
        break
    fi
    sleep 1
done
result 204 PUT "connectors/$path/stop" -u "$operator"
await_slot f
[[ $(sql "SELECT COUNT(*) FROM pg_stat_activity WHERE pid = $original_pid") == 0 ]]
echo 'PostgreSQL observed the original replication session disconnect; slot retained'
result 403 PUT "connectors/$path/resume" -u "$operator"
result 202 PUT "connectors/$path/resume" -u "$control"
await_slot t
resumed_pid=$(sql "SELECT active_pid FROM pg_replication_slots WHERE slot_name='fixture_slot'")
[[ $original_pid != "$resumed_pid" ]]
echo 'Transfer identity resumed a new replication session on the same slot'
