#!/usr/bin/env bash
# Business-owned physical facts for the continuous execution event Hosted suite.
set -euo pipefail
fail() { echo "Continuous fixture failed: $*" >&2; exit 1; }
[ "${GITHUB_ACTIONS:-}" = true ] && [ "${RUNNER_OS:-}" = Linux ] &&
  [ "${ADDP_ONLINE_HOSTED:-}" = 1 ] && [ "${ADDP_ONLINE_HOST:-}" = 1 ] &&
  [ "$(uname -s)" = Linux ] && [ "$(uname -m)" = x86_64 ] || fail 'disposable Hosted Linux is required'
secret=${ADDP_ONLINE_SECRET_DIR:?}
[ -d "$secret" ] && [ "$(stat -c %a "$secret")" = 700 ] || fail 'private Hosted secret directory required'
[ "${POSTGRES_DB:-}" = addp_online ] || fail 'disposable application database required'
python3 - <<'CHECK'
import os,re
from pathlib import Path
secret=Path(os.environ['ADDP_ONLINE_SECRET_DIR']).resolve(strict=True)
runner=Path(os.environ['RUNNER_TEMP']).resolve(strict=True)
if (secret.parent != runner or not re.fullmatch(r'addp-online-secret-[A-Za-z0-9_.-]+',secret.name)
    or secret.stat().st_uid != os.getuid() or secret.stat().st_mode & 0o777 != 0o700):
    raise SystemExit('private fixture ownership mismatch')
CHECK
owner=$(basename "$secret")
pg=addp-continuous-pg-online-disposable
kafka=addp-continuous-kafka-online-disposable
owned() {
  [ "$(docker inspect -f '{{ index .Config.Labels "com.addp.online-fixture" }}' "$1")" = continuous ] &&
    [ "$(docker inspect -f '{{ index .Config.Labels "com.addp.online-run" }}' "$1")" = "$owner" ] || fail 'fixture ownership mismatch'
}
psql_owned() { owned "$pg"; docker exec -i "$pg" psql -U postgres -d continuous_fixture -v ON_ERROR_STOP=1 -At "$@"; }
native_network=0
if [ "${ONLINE_SUITE:-}" = cleanup-native-effects ]; then
  case "${ADDP_ONLINE_NATIVE_CASE:-}" in transfer-engine|transfer-dlq-unknown|transfer-capture-unknown) native_network=1 ;; *) fail 'explicit Transfer native case required' ;; esac
fi
guarded_pg_case=0
case "${ADDP_ONLINE_CONTINUOUS_CASE:-}" in
  pg-source-grant-expiry|pg-source-system-outage|pg-source-grant-revocation) guarded_pg_case=1 ;;
esac
action=${1:-}
if [[ "$action" == *-mysql || "$action" == *-mysql-inflight || "$action" == verify-mysql-* || "$action" == emit-mysql-* ]]; then
  [[ "${ONLINE_SUITE:-}" == transfer-continuous-events && "${ADDP_ONLINE_CONTINUOUS_CASE:-}" == mysql-target ]] || fail 'isolated MySQL CDC case required'
  ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
  source "$ROOT_DIR/business/scripts/online-continuous-mysql-fixture.sh"
  exit $?
fi
case "$action" in
  stop)
    for container in "$kafka" "$pg"; do
      if docker container inspect "$container" >/dev/null 2>&1; then owned "$container"; docker rm -fv "$container" >/dev/null; fi
      ! docker container inspect "$container" >/dev/null 2>&1 || fail 'fixture container remains'
    done
    exit 0 ;;
  start)
    for container in "$pg" "$kafka"; do ! docker container inspect "$container" >/dev/null 2>&1 || fail 'refusing existing fixture'; done
    export POSTGRES_PASSWORD
    POSTGRES_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_hex(32))')
    pg_args=(-c wal_level=logical -c max_replication_slots=10 -c max_wal_senders=10)
    if [[ "$guarded_pg_case" == 1 ]]; then
      pg_args+=(-c log_disconnections=on -c log_replication_commands=on -c log_timezone=UTC -c 'log_line_prefix=%m [%p] ')
    fi
    docker run -d --name "$pg" --network addp-network --label com.addp.online-fixture=continuous \
      --label "com.addp.online-run=$owner" -e POSTGRES_PASSWORD -e POSTGRES_DB=continuous_fixture \
      addp-postgres-pgvector:latest postgres "${pg_args[@]}" >/dev/null
    ready=0
    for _ in $(seq 1 60); do
      # The socket-only bootstrap server can accept probes before its shutdown.
      # Require the final TCP server and a query against the intended database.
      if [ "$(PGPASSWORD="$POSTGRES_PASSWORD" PGCONNECT_TIMEOUT=2 docker exec -e PGPASSWORD -e PGCONNECT_TIMEOUT \
          "$pg" psql -h 127.0.0.1 -U postgres -d continuous_fixture -Atqc 'SELECT current_database()' 2>/dev/null)" = continuous_fixture ]; then
        ready=1
        break
      fi
      sleep 1
    done
    [ "$ready" = 1 ] || fail 'source PostgreSQL did not become ready'
    if [[ "${ONLINE_SUITE:-}" = transfer-continuous-events || "${ADDP_ONLINE_NATIVE_CASE:-}" = transfer-engine || "${ADDP_ONLINE_NATIVE_CASE:-}" = transfer-capture-unknown ]]; then
      psql_owned < "$(dirname "${BASH_SOURCE[0]}")/../../common/engine/plugins/postgresql/cdc_target_init.sql" >/dev/null
    fi
    psql_owned >/dev/null <<'SQL'
CREATE TABLE public.continuous_source (id bigint PRIMARY KEY, label text NOT NULL);
INSERT INTO public.continuous_source VALUES (1,'business-value-sentinel-initial'),(2,'business-value-sentinel-delete');
CREATE TABLE public.continuous_scan_sibling (id bigint PRIMARY KEY, label text NOT NULL);
INSERT INTO public.continuous_scan_sibling VALUES (1,'business-value-sentinel-sibling'),(2,'business-value-sentinel-sibling');
SQL
    if [[ "${ADDP_ONLINE_CONTINUOUS_CASE:-full}" != infra-broker-providers &&
          "${ADDP_ONLINE_CONTINUOUS_CASE:-full}" != infra-broker-graceful-stop &&
          "${ADDP_ONLINE_CONTINUOUS_CASE:-full}" != mysql-target && "$guarded_pg_case" == 0 ]]; then
      kafka_network=(-p 127.0.0.1:29094:29094)
      export CONTINUOUS_KAFKA_BOOTSTRAP=127.0.0.1:29094
      if [ "$native_network" = 1 ]; then
        kafka_network=(--network addp-network)
        CONTINUOUS_KAFKA_BOOTSTRAP="$kafka:29094"
      fi
      docker run -d --name "$kafka" --label com.addp.online-fixture=continuous --label "com.addp.online-run=$owner" \
        "${kafka_network[@]}" "${REDPANDA_IMAGE:?}" redpanda start --overprovisioned \
        --smp 1 --memory 512M --reserve-memory 0M --node-id 0 --check=false \
        --kafka-addr 0.0.0.0:29094 --advertise-kafka-addr "$CONTINUOUS_KAFKA_BOOTSTRAP" >/dev/null
      ready=0
      for _ in $(seq 1 60); do if docker exec "$kafka" rpk cluster info -X brokers=127.0.0.1:29094 >/dev/null 2>&1; then ready=1; break; fi; sleep 1; done
      [ "$ready" = 1 ] || fail 'business Kafka did not become ready'
      docker exec "$kafka" rpk topic create continuous_events -p 2 -r 1 -X brokers=127.0.0.1:29094 >/dev/null
    fi
    export CONTINUOUS_PG_HOST
    CONTINUOUS_PG_HOST=$(docker inspect -f '{{(index .NetworkSettings.Networks "addp-network").IPAddress}}' "$pg")
    python3 - <<'PY'
import json,os
from pathlib import Path
root=Path(os.environ['ADDP_ONLINE_SECRET_DIR'])
descriptors={
 'pg':{'name':'Hosted continuous PostgreSQL','description':'Disposable PostgreSQL CDC source and target','engine_type':'postgresql','engine_origin':'general','connection_info':{'host':os.environ['CONTINUOUS_PG_HOST'],'port':5432,'database':'continuous_fixture','user':'postgres','password':os.environ['POSTGRES_PASSWORD'],'sslmode':'disable'}},
}
if os.environ.get('ADDP_ONLINE_CONTINUOUS_CASE') not in {'infra-broker-providers', 'infra-broker-graceful-stop', 'mysql-target', 'pg-source-grant-expiry', 'pg-source-system-outage', 'pg-source-grant-revocation'}:
 descriptors['kafka']={'name':'Hosted business Kafka','description':'Disposable business Kafka continuous source','engine_type':'kafka','engine_origin':'general','connection_info':{'bootstrap_servers':os.environ['CONTINUOUS_KAFKA_BOOTSTRAP']}}
for kind,value in descriptors.items():
 fd=os.open(root/f'continuous-{kind}.json',os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
 with os.fdopen(fd,'w') as output: json.dump(value,output)
PY
    ;;
  produce-grant-*|verify-grant-*)
    [[ "$ONLINE_SUITE" == transfer-continuous-events && "$ADDP_ONLINE_CONTINUOUS_CASE" == kafka-topic-grants ]] ||
      fail 'Kafka Grant fixture scope required'
    case "$action" in
      produce-grant-future)
        owned "$kafka"
        docker exec "$kafka" rpk topic create future.events -p 1 -r 1 -X brokers=127.0.0.1:29094 >/dev/null
        printf '%s\n' '{"id":9,"label":"business-value-sentinel-future"}' |
          docker exec -i "$kafka" rpk topic produce future.events --partition 0 -X brokers=127.0.0.1:29094 >/dev/null ;;
      produce-grant-[123])
        owned "$kafka"
        printf '{"id":%s,"label":"business-value-sentinel-%s"}\n' "${action##*-}" "${action##*-}" |
          docker exec -i "$kafka" rpk topic produce continuous_events --partition 0 -X brokers=127.0.0.1:29094 >/dev/null ;;
      verify-grant-[123]|verify-grant-replay-[12])
        table=continuous_kafka_target
        if [[ "$action" == verify-grant-replay-* ]]; then table=continuous_replay_${action##*-}; fi
        actual=$(psql_owned -c "SELECT id,label FROM public.$table ORDER BY id" 2>/dev/null) || exit 2
        expected=$(for ((n=1;n<=${action##*-};n++)); do printf '%d|business-value-sentinel-%d\n' "$n" "$n"; done)
        [[ "$actual" == "$expected" ]] || exit 3 ;;
      *) fail 'invalid Kafka Grant operation' ;;
    esac
    ;;
  produce-initial|produce-after-recovery|produce-invalid)
    owned "$kafka"
    case "$action" in
      produce-initial) records='{"id":1,"label":"business-value-sentinel-first"}
{"id":2,"label":"business-value-sentinel-second"}' ;;
      produce-after-recovery) records='{"id":1,"label":"business-value-sentinel-recovered"}
{"id":3,"label":"business-value-sentinel-third"}' ;;
      produce-invalid) records='{"label":"business-value-sentinel-invalid"}' ;;
    esac
    printf '%s\n' "$records" | docker exec -i "$kafka" rpk topic produce continuous_events -X brokers=127.0.0.1:29094 >/dev/null
    ;;
  produce-dlq-invalid|produce-dlq-valid|observe-dlq-source)
    [[ "${ADDP_ONLINE_CONTINUOUS_CASE:-}" == infra-broker-dlq ]] || fail 'DLQ comparison case required'
    owned "$kafka"
    if [[ "$action" == observe-dlq-source ]]; then
      [[ "${2:-}" == 0 || "${2:-}" == 1 ]] || fail 'exact fixture source offset required'
      docker exec "$kafka" rpk topic consume continuous_events --partitions 0 --offset "$2" --num 1 \
        --format json --pretty-print=false -X brokers=127.0.0.1:29094
    else
      if [[ "$action" == produce-dlq-invalid ]]; then
        key=fixture-invalid-key
        record='{"id":71,"label":{"canary":"business-value-sentinel-dlq-invalid"}}'
      else
        key=fixture-valid-key
        record='{"id":72,"label":"business-value-sentinel-dlq-valid"}'
      fi
      printf '%s\n' "$record" | docker exec -i "$kafka" rpk topic produce continuous_events --partition 0 \
        --key "$key" --header 'fixture:business-value-sentinel-dlq-header' -X brokers=127.0.0.1:29094 >/dev/null
    fi
    ;;
  verify-dlq-target-empty|verify-dlq-target-valid)
    [[ "${ADDP_ONLINE_CONTINUOUS_CASE:-}" == infra-broker-dlq ]] || fail 'DLQ comparison case required'
    actual=$(psql_owned -q -c "SET statement_timeout='3s'; SELECT id,label FROM public.continuous_kafka_graceful_target ORDER BY id LIMIT 2;" 2>/dev/null) || exit 2
    expected=''
    if [[ "$action" == verify-dlq-target-valid ]]; then expected='72|business-value-sentinel-dlq-valid'; fi
    [ "$actual" = "$expected" ] || exit 3
    ;;
  mutate-cdc) psql_owned -c "UPDATE public.continuous_source SET label='business-value-sentinel-updated' WHERE id=1; DELETE FROM public.continuous_source WHERE id=2; INSERT INTO public.continuous_source VALUES (3,'business-value-sentinel-inserted');" >/dev/null ;;
  observe-cdc-grant-replication-log)
    [[ "${ONLINE_SUITE:-}" == transfer-continuous-events &&
       "$guarded_pg_case" == 1 &&
       "${2:-}" =~ ^[a-z0-9_]{1,63}$ && "${3:-}" =~ ^[1-9][0-9]*$ ]] || fail 'exact grant expiry fixture required'
    owned "$pg"
    # Emit only original-session disconnections and commands for the exact slot.
    docker logs "$pg" 2>&1 | awk -v slot="$2" -v pid="$3" '
      $3 == "UTC" && $4 ~ /^\[[0-9]+\]$/ && $5 == "LOG:" {
        session=$4; gsub(/[][]/,"",session)
        if (session == pid && $6 == "disconnection:") print $1 "T" $2 "Z disconnect " pid
        for (i=6; i<NF-3; i++) {
          if ($i == "START_REPLICATION" && $(i+1) == "SLOT" && $(i+3) == "LOGICAL") {
            name=$(i+2); gsub(/^"|"$/,"",name)
            if (name == slot) print $1 "T" $2 "Z start " session
          }
        }
      }'
    ;;
  observe-cdc-source)
    # Private names originate in the exact Hosted task generation, never in a user query.
    [[ "${2:-}" =~ ^[a-z0-9_]{1,63}$ && "${3:-}" =~ ^[a-z0-9_]{1,63}$ ]] || fail 'exact CDC resources required'
    psql_owned -q -v slot="$2" -v publication="$3" <<'SQL'
BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
WITH wal AS MATERIALIZED (SELECT pg_current_wal_lsn() AS current_lsn)
SELECT json_build_object(
 'identity_matches', s.slot_type='logical' AND s.plugin='pgoutput' AND s.database=current_database()
   AND NOT p.puballtables
   AND (SELECT count(*) FROM pg_publication_tables WHERE pubname=:'publication')=1
   AND EXISTS(SELECT 1 FROM pg_publication_tables WHERE pubname=:'publication'
              AND schemaname='public' AND tablename='continuous_source'),
 'slot_count', (SELECT count(*) FROM pg_replication_slots),
 'publication_count', (SELECT count(*) FROM pg_publication),
 'slot_active', s.active, 'wal_status', s.wal_status,
 'confirmed_flush_lsn', s.confirmed_flush_lsn::text,
 'capture_session', (SELECT json_build_array(r.pid, r.backend_start) FROM pg_stat_replication r WHERE r.pid=s.active_pid),
 'retained_wal_bytes', pg_wal_lsn_diff(w.current_lsn,s.restart_lsn)::text,
 'unacknowledged_wal_bytes', pg_wal_lsn_diff(w.current_lsn,s.confirmed_flush_lsn)::text,
 'safe_wal_size_bytes', s.safe_wal_size::text,
 'wal_keep_unlimited', current_setting('max_slot_wal_keep_size')='-1')
FROM pg_replication_slots s CROSS JOIN wal w
JOIN pg_publication p ON p.pubname=:'publication' WHERE s.slot_name=:'slot';
COMMIT;
SQL
    ;;
  observe-cdc-stop-source)
    [[ "${ADDP_ONLINE_CONTINUOUS_CASE:-}" == infra-broker-graceful-stop &&
       "${2:-}" =~ ^[a-z0-9_]{1,63}$ && "${3:-}" =~ ^[a-z0-9_]{1,63}$ &&
       ( "${4:-}" == continuous_source || "${4:-}" == continuous_scan_sibling ) ]] || fail 'exact CDC stop resources required'
    psql_owned -q -v slot="$2" -v publication="$3" -v source="$4" <<'SQL'
BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT json_build_object(
 'slot_present', EXISTS(SELECT 1 FROM pg_replication_slots WHERE slot_name=:'slot'),
 'publication_present', EXISTS(SELECT 1 FROM pg_publication WHERE pubname=:'publication'),
 'bound', EXISTS(SELECT 1 FROM pg_replication_slots WHERE slot_name=:'slot' AND slot_type='logical'
                 AND plugin='pgoutput' AND database=current_database())
  AND EXISTS(SELECT 1 FROM pg_publication WHERE pubname=:'publication' AND NOT puballtables)
  AND (SELECT count(*) FROM pg_publication_tables WHERE pubname=:'publication')=1
  AND EXISTS(SELECT 1 FROM pg_publication_tables
             WHERE pubname=:'publication' AND schemaname='public' AND tablename=:'source'));
COMMIT;
SQL
    ;;
  insert-cdc-peer-marker)
    [[ "${ADDP_ONLINE_CONTINUOUS_CASE:-}" == infra-broker-graceful-stop ]] || fail 'CDC stop case required'
    psql_owned -c "INSERT INTO public.continuous_scan_sibling VALUES (3,'business-value-sentinel-peer-after-stop');" >/dev/null
    ;;
  verify-cdc-peer-initial|verify-cdc-peer-marker)
    [[ "${ADDP_ONLINE_CONTINUOUS_CASE:-}" == infra-broker-graceful-stop ]] || fail 'CDC stop case required'
    expected='1|business-value-sentinel-sibling
2|business-value-sentinel-sibling'
    if [[ "$action" == verify-cdc-peer-marker ]]; then
      expected="$expected
3|business-value-sentinel-peer-after-stop"
    fi
    actual=$(psql_owned -q -c "SET statement_timeout='3s'; SELECT id,label FROM public.continuous_cdc_peer_target ORDER BY id LIMIT 4;" 2>/dev/null) || exit 2
    [ "$actual" = "$expected" ] || exit 3
    ;;
  alter-cdc) psql_owned -c "ALTER TABLE public.continuous_source ADD COLUMN scan_extra text; UPDATE public.continuous_source SET scan_extra='business-value-sentinel-added' WHERE id=1;" >/dev/null ;;
  risk-mutate-cdc)
    psql_owned -c "UPDATE public.continuous_source SET label=label WHERE id IN (1,3);" >/dev/null
    ;;
  performance-target-lock|performance-target-unlock|performance-fill|performance-clear)
    [ "${ONLINE_SUITE:-}" = transfer-continuous-events ] || fail 'CDC performance suite required'
    owned "$pg"
    case "$action" in
      performance-target-lock)
        # A private stdin session holds only the owned target table lock. EOF rolls back.
        docker exec -i -e PGAPPNAME=addp-continuous-performance-lock "$pg" \
          psql -X -qAt -U postgres -d continuous_fixture -v ON_ERROR_STOP=1 ;;
      performance-target-unlock)
        psql_owned -q -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname=current_database() AND usename='postgres' AND application_name='addp-continuous-performance-lock' AND pid<>pg_backend_pid();" >/dev/null ;;
      performance-fill)
        psql_owned -q -c "SET statement_timeout='15s'; INSERT INTO public.continuous_source(id,label) SELECT i,repeat('business-value-sentinel-performance',200) FROM generate_series(100001,160000) i;" >/dev/null ;;
      performance-clear)
        psql_owned -q -c "SET statement_timeout='15s'; DELETE FROM public.continuous_source WHERE id BETWEEN 100001 AND 160000;" >/dev/null ;;
    esac
    ;;
  risk-pause-source|risk-unpause-source)
    [ "${ONLINE_SUITE:-}" = transfer-continuous-events ] || fail 'CDC risk suite required'
    owned "$pg"
    if [ "$action" = risk-pause-source ]; then docker pause "$pg" >/dev/null; else docker unpause "$pg" >/dev/null; fi
    ;;
  risk-drop-slot)
    [ "${ONLINE_SUITE:-}" = transfer-continuous-events ] || fail 'CDC risk suite required'
    [[ "${2:-}" =~ ^[a-z0-9_]{1,63}$ && "${3:-}" =~ ^[a-z0-9_]{1,63}$ ]] || fail 'exact CDC resources required'
    psql_owned -q -v slot="$2" -v publication="$3" <<'SQL' >/dev/null
SET statement_timeout='3s'; SET lock_timeout='1s';
SELECT count(*)=1 AS owned_slot FROM pg_replication_slots s
JOIN pg_publication p ON p.pubname=:'publication'
WHERE s.slot_name=:'slot' AND NOT s.active AND s.slot_type='logical'
 AND s.plugin='pgoutput' AND s.database=current_database() AND NOT p.puballtables
 AND (SELECT count(*) FROM pg_publication_tables WHERE pubname=:'publication')=1
 AND EXISTS(SELECT 1 FROM pg_publication_tables WHERE pubname=:'publication'
            AND schemaname='public' AND tablename='continuous_source') \gset
\if :owned_slot
SELECT pg_drop_replication_slot(:'slot');
\else
\quit 4
\endif
SQL
    ;;
  verify-cdc-altered|verify-cdc-rebuilt)
    table=continuous_cdc_target
    [ "$action" != verify-cdc-rebuilt ] || table=continuous_cdc_rebuilt_target
    # The third row proves any surplus without exporting the temporary large workload.
    actual=$(psql_owned -q -c "SET statement_timeout='3s';
SELECT count(*)=2
 AND count(*) FILTER (WHERE id=1 AND label='business-value-sentinel-updated'
                      AND scan_extra='business-value-sentinel-added')=1
 AND count(*) FILTER (WHERE id=3 AND label='business-value-sentinel-inserted'
                      AND COALESCE(scan_extra,'')='')=1
FROM (SELECT id,label,scan_extra FROM public.$table ORDER BY id LIMIT 3) AS actual;" 2>/dev/null) || exit 1
    [ "$actual" = t ] || exit 1
    ;;
  verify-kafka-initial|verify-kafka-recovered|verify-cdc-initial|verify-cdc-mutated)
    case "$action" in
      verify-kafka-initial) expected='1|business-value-sentinel-first
2|business-value-sentinel-second'; table=continuous_kafka_target ;;
      verify-kafka-recovered) expected='1|business-value-sentinel-recovered
2|business-value-sentinel-second
3|business-value-sentinel-third'; table=continuous_kafka_target ;;
      verify-cdc-initial) expected='1|business-value-sentinel-initial
2|business-value-sentinel-delete'; table=continuous_cdc_target ;;
      verify-cdc-mutated) expected='1|business-value-sentinel-updated
3|business-value-sentinel-inserted'; table=continuous_cdc_target ;;
    esac
    actual=$(psql_owned -c "SELECT id,label FROM public.$table ORDER BY id" 2>/dev/null) || exit 2
    [ "$actual" = "$expected" ] || exit 3
    ;;
  verify-scheduled)
    actual=$(psql_owned -c "SELECT id,label FROM public.continuous_scheduled_target ORDER BY id" 2>/dev/null) || exit 1
    [ "$actual" = '1|business-value-sentinel-sibling
2|business-value-sentinel-sibling' ] || exit 1
    ;;
  observe-kafka-target-position)
    [[ ( "${ADDP_ONLINE_CONTINUOUS_CASE:-}" == infra-broker-providers ||
       "${ADDP_ONLINE_CONTINUOUS_CASE:-}" == infra-broker-dlq ||
       "${ADDP_ONLINE_CONTINUOUS_CASE:-}" == kafka-topic-grants ||
       "$guarded_pg_case" == 1 ) &&
       "${2:-}" =~ ^[0-9a-f-]{36}$ ]] || fail 'exact Kafka target apply identity required'
    psql_owned -q -v apply="$2" <<'SQL'
BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT json_build_object('partition', partition, 'type', position_type, 'version', position_version,
                         'next_offset', next_offset, 'source_identity', source_identity, 'target_identity', target_identity)
FROM addp_transfer.apply_positions
WHERE apply_identity=:'apply'::uuid;
COMMIT;
SQL
    ;;
  verify-clean)
    remaining=$(psql_owned -c "SELECT (SELECT count(*) FROM pg_replication_slots)+(SELECT count(*) FROM pg_publication WHERE pubname <> '');")
    [ "$remaining" = 0 ] || fail 'CDC slots or publications remain'
    ;;
  *) fail 'unsupported fixture action' ;;
esac
