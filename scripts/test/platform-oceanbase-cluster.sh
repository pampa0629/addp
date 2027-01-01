#!/usr/bin/env bash
# Exercise platform-database prerequisites in an isolated OceanBase cluster.
set -euo pipefail
umask 077

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
if [[ -n "${ADDP_TEST_OCEANBASE_HARNESS_ROOT:-}" ]]; then
  root=$(cd "$ADDP_TEST_OCEANBASE_HARNESS_ROOT" && pwd)
fi
cd "$root"
iam49=${ADDP_TEST_OCEANBASE_IAM49_DIR:-}
if [[ -n "$iam49" ]]; then
  iam49=$(cd "$iam49" && pwd -P)
  previous_commit=$(git -C "$iam49" rev-parse HEAD)
  changes=$(git -C "$iam49" status --porcelain -- common system/backend)
  if [[ -n "${ADDP_TEST_OCEANBASE_PRECOMPILED_DIR:-}" || "$previous_commit" != d2905fe0812dbcd83338799d4f8c55d21aaecc72 || -n "$changes" ]]; then
    echo "IAM upgrade requires the clean v49 source and source builds" >&2
    exit 2
  fi
fi
meta_layout=${ADDP_TEST_OCEANBASE_META_LAYOUT:-}
case "$meta_layout:${ADDP_TEST_OCEANBASE_SYSTEM_HTTP:-}" in
  :*|baseline:meta-scan|grouped:meta-scan) ;;
  *) echo "Meta layout comparison requires meta-scan and baseline or grouped" >&2; exit 2 ;;
esac
if [[ -n "${ADDP_TEST_OCEANBASE_RELEASE_PHASE:-}" || -n "${ADDP_TEST_OCEANBASE_EVIDENCE:-}" ]]; then
  case "${ADDP_TEST_OCEANBASE_RELEASE_PHASE:-}" in installed|restarted) ;; *) exit 2 ;; esac
  [[ -z "${ADDP_TEST_OCEANBASE_SYSTEM_HTTP:-}" && -z "${ADDP_TEST_OCEANBASE_RESTORE:-}" ]] || exit 2
  exec python3 scripts/test/platform-oceanbase-system-http.py "$ADDP_TEST_OCEANBASE_RELEASE_PHASE" \
    "${ADDP_TEST_OCEANBASE_EVIDENCE:?expected private evidence path}"
fi
work=$(mktemp -d "${TMPDIR:-/tmp}/addp-oceanbase-platform.XXXXXXXX")
echo "OceanBase evidence: $work"
name="addp-ob-platform-${work##*.}"
label="org.addp.oceanbase-platform=$name"
image=$(docker compose --env-file /dev/null -f "$root/scripts/test/docker-compose.local-macos-ci.yml" config --images oceanbase)
observer_home=/root/platform-ob
nodes=()
addresses=()
network=
backup_volume=
restore=${ADDP_TEST_OCEANBASE_RESTORE:-0}
credentials=
bootstrap_container=
iam_builder=
system_http=
gateway_http=
meta_http=
meta_worker=
peer_worker=
meta_source=
manager_http=
model_runtime=
model_source=
security_http=
meili_http=
manager_objectstore=
redis_http=
odp_http=
tx_pid=
http_probe_pid=
session_probe_pid=
iam_fault_node=
http_mode=${ADDP_TEST_OCEANBASE_SYSTEM_HTTP:-0}
product_override=${ADDP_TEST_OCEANBASE_PRODUCT_DIR:-}
case "$http_mode" in
  0|1|failover|odp-failover|meta-scan|meta-worker-failover|manager-search|all-owners) ;;
  *) echo "Unknown OceanBase acceptance mode" >&2; exit 2 ;;
esac
meta_mode=false
if [[ "$http_mode" == meta-scan || "$http_mode" == meta-worker-failover || "$http_mode" == manager-search ]]; then meta_mode=true; fi
case "$restore:$http_mode" in
  0:*|1:1|1:all-owners) ;;
  *) echo "Restore requires a successful IAM HTTP run without a stopped node" >&2; exit 2 ;;
esac
stage=image
root_password=$(openssl rand -hex 20)
runtime_password=$(openssl rand -hex 20)

cleanup() {
  local result=$? node index container cleanup_status=passed
  trap - EXIT
  if [[ -n "$session_probe_pid" ]]; then
    kill "$session_probe_pid" 2>/dev/null || true
    wait "$session_probe_pid" 2>/dev/null || true
  fi
  if [[ -n "$tx_pid" ]]; then
    exec 9>&-
    kill "$tx_pid" 2>/dev/null || true
    wait "$tx_pid" 2>/dev/null || true
  fi
  if [[ -n "$http_probe_pid" ]]; then
    kill "$http_probe_pid" 2>/dev/null || true
    wait "$http_probe_pid" 2>/dev/null || true
  fi
  if [[ -n "$bootstrap_container" ]] && docker container inspect "$bootstrap_container" >/dev/null 2>&1; then
    docker rm -fv "$bootstrap_container" >/dev/null || cleanup_status=failed
  fi
  if [[ -n "$credentials" ]]; then
    python3 - "$credentials" <<'PY_CLEAN' || cleanup_status=failed
from pathlib import Path
import sys

directory = Path(sys.argv[1])
for entry in directory.iterdir():
    entry.unlink()
directory.rmdir()
PY_CLEAN
  fi
  for container in "$model_runtime" "$model_source" "$manager_http" "$security_http" "$meili_http" "$manager_objectstore"; do
    if [[ -n "$container" ]]; then docker rm -fv "$container" >/dev/null || cleanup_status=failed; fi
  done
  if [[ -n "$gateway_http" ]]; then docker rm -fv "$gateway_http" >/dev/null || cleanup_status=failed; fi
  if [[ -n "$peer_worker" ]]; then docker rm -fv "$peer_worker" >/dev/null || cleanup_status=failed; fi
  if [[ -n "$meta_worker" ]]; then docker rm -fv "$meta_worker" >/dev/null || cleanup_status=failed; fi
  if [[ -n "$meta_http" ]]; then docker rm -fv "$meta_http" >/dev/null || cleanup_status=failed; fi
  if [[ -n "$meta_source" ]]; then docker rm -fv "$meta_source" >/dev/null || cleanup_status=failed; fi
  if [[ -n "$system_http" ]]; then docker rm -fv "$system_http" >/dev/null || cleanup_status=failed; fi
  if [[ -n "$odp_http" ]]; then docker rm -fv "$odp_http" >/dev/null || cleanup_status=failed; fi
  if [[ -n "$redis_http" ]]; then docker rm -fv "$redis_http" >/dev/null || cleanup_status=failed; fi
  if [[ -n "$iam_builder" ]]; then docker rm -fv "$iam_builder" >/dev/null || cleanup_status=failed; fi
  for index in "${!nodes[@]}"; do
    node=${nodes[index]}
    if [[ $(docker inspect --format '{{.State.Running}}' "$node") == true ]]; then
      docker exec "$node" bash -c 'for f in "$1"/log/{observer,election}.log "$1"/log_obshell/obshell.log; do
        if [[ -f "$f" ]]; then printf "\n%s\n" "$f"; tail -n 60 "$f"; fi
      done' _ "$observer_home" >"$work/node-$index.log" 2>&1 || true
    fi
    docker rm -fv "$node" >/dev/null || cleanup_status=failed
  done
  if [[ -n "$backup_volume" ]]; then
    if [[ $(docker volume inspect --format '{{index .Labels "org.addp.oceanbase-platform"}}' "$backup_volume") == "$name" ]]; then
      docker volume rm "$backup_volume" >/dev/null || cleanup_status=failed
    else
      cleanup_status=failed
    fi
  fi
  if [[ -n "$network" ]]; then docker network rm "$network" >/dev/null || cleanup_status=failed; fi
  docker ps -aq --filter "label=$label" >"$work/remaining-containers.txt" || cleanup_status=failed
  docker volume ls -q --filter "label=$label" >"$work/remaining-volumes.txt" || cleanup_status=failed
  docker network ls -q --filter "label=$label" >"$work/remaining-networks.txt" || cleanup_status=failed
  if [[ -s "$work/remaining-containers.txt" || -s "$work/remaining-volumes.txt" || -s "$work/remaining-networks.txt" ]]; then
    cleanup_status=failed
  fi
  if [[ -n "${precompiled:-}" ]]; then rm -f "$work"/*.test || cleanup_status=failed; fi
  printf 'image=%s\nstage=%s\nexit=%s\ncleanup=%s\n' "$image" "$stage" "$result" "$cleanup_status" | tee "$work/summary.txt"
  [[ "$cleanup_status" == passed ]] || exit 1
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
[[ "$image" =~ ^oceanbase/oceanbase-ce:4[.]4[.]2-lts@sha256:[0-9a-f]{64}$ ]]
ensure_image() {
  if docker image inspect "$1" >/dev/null 2>&1; then return; fi
  if [[ -n "${ADDP_TEST_OCEANBASE_PRECOMPILED_DIR:-}" ]]; then
    echo "Missing offline image: $1" >&2
    exit 2
  fi
  docker pull "$1"
}
ensure_image "$image"
arch=$(docker image inspect --format '{{.Architecture}}' "$image")
if [[ "$http_mode" == all-owners ]]; then
  stage=release-inputs
  git -C "$root" diff --quiet HEAD
  python3 - "$root/dist/compose-release/manifest.json" "$(git -C "$root" rev-parse HEAD)" "linux/$arch" >"$work/owner-images.tsv" <<'PY_RELEASE'
import json, re, sys
from pathlib import Path
manifest = json.loads(Path(sys.argv[1]).read_text())
selection = manifest["selection"]
if (manifest["schema"], manifest["source_commit"], manifest["platform"], selection["ADDP_DEPLOYMENT_SCOPE"],
        selection["ADDP_INFRA_DATABASE_PROVIDER"]) != ("addp.compose-release/v1", sys.argv[2], sys.argv[3], "full", "oceanbase"):
    raise SystemExit("expected the full OceanBase release prepared from this commit")
for name, ref in sorted(manifest["projects"]["platform"].items()):
    image = manifest["image_ids"][ref]
    if not re.fullmatch(r".+@sha256:[a-f0-9]{64}", ref) or not re.fullmatch(r"sha256:[a-f0-9]{64}", image):
        raise SystemExit("missing immutable image for " + name)
    print(name, image, sep="\t")
PY_RELEASE
  while IFS=$'\t' read -r service id; do
    case "$service" in
      gateway|*-backend)
        actual=$(docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$id")
        [[ "$actual" == "$id linux/$arch" ]] || exit 1 ;;
    esac
  done <"$work/owner-images.tsv"
fi
iam_build_image=golang:1.24.2-bookworm@sha256:79390b5e5af9ee6e7b1173ee3eac7fadf6751a545297672916b59bfa0ecf6f71
binaries=(oceanbase-common.test oceanbase-claim.test iam.test migration.test server.test engineaccess.test)
if [[ "$http_mode" == manager-search ]]; then binaries+=(repository.test); fi
if [[ "$http_mode" == meta-scan ]]; then binaries+=(service.test); fi
# Run the existing installed-module contracts only against the full disposable tenant.
installed_cases=(
  'asset service TestInstalledAssetCategories'
  'catalog repository TestInstalledCatalogFulfillment'
  'catalog service TestInstalledCatalogSharingDecision'
  'develop repository TestInstalledDevelopTask'
  'graph repository TestInstalledGraphOntology'
  'model service TestInstalledModelEntity'
  'monitor service TestInstalledActiveAlertUniqueness'
  'ontology service TestInstalledOntologyRevision'
  'quality repository TestInstalledQualityStorage'
  'service repository TestInstalledServiceCatalog'
  'service service TestInstalledPeriodicTakeover'
  'standard repository TestInstalledMetricDependencyTransactions'
  'standard service TestInstalledElementPublication'
  'transfer repository TestInstalledTransferStorage'
  'transfer service TestInstalledTransferApproval'
)
precompiled=${ADDP_TEST_OCEANBASE_PRECOMPILED_DIR:-}
if [[ -n "$precompiled" ]]; then
  stage=precompiled-binaries
else
  stage=compile-common
  (
    cd "$root/common"
    export GOWORK=off GOOS=linux GOARCH="$arch" CGO_ENABLED=0
    go test -c -o "$work/oceanbase-common.test" ./schema
    go test -c -o "$work/oceanbase-claim.test" ./execution
  )

  stage=compile-iam
  if ! docker image inspect "$iam_build_image" >/dev/null 2>&1; then docker pull --platform "linux/$arch" "$iam_build_image"; fi
  compile_gate() {
    local module=$1 log=$2
    shift 2
    iam_builder=$(docker create --pull never --platform "linux/$arch" --label "$label" \
      -v "$root:/workspace:ro" -v "$work:/acceptance" \
      -v "${ADDP_BUILD_GOMODCACHE:-$(go env GOMODCACHE)}:/go/pkg/mod" \
      -v "${ADDP_BUILD_GOCACHE:-$(go env GOCACHE)}:/root/.cache/go-build" \
      -e CGO_ENABLED=1 -e GOWORK=off -e GOTOOLCHAIN=local -e "GOPROXY=${GOPROXY:-}" -w "/workspace/$module/backend" "$iam_build_image" \
      go test -mod=readonly -c -tags netgo,osusergo -ldflags '-linkmode external -extldflags -static' \
      -o /acceptance/ "$@")
    docker start -a "$iam_builder" >"$work/$log" 2>&1
    docker rm -v "$iam_builder" >/dev/null
    iam_builder=
  }
  if [[ -n "$iam49" ]]; then
    stage=compile-iam49
    root="$iam49" compile_gate system system-iam49-build.log ./cmd/server
    mv "$work/server.test" "$work/server49.test"
    binaries+=(server49.test)
    printf '%s\n' "$previous_commit" >"$work/iam49-source.txt"
    stage=compile-iam
  fi
  compile_gate system system-iam-build.log ./internal/iam ./internal/migration ./cmd/server ./internal/engineaccess
  if [[ "$http_mode" == manager-search ]]; then
    stage=compile-manager
    compile_gate manager manager-build.log ./internal/repository
  fi
  if [[ "$http_mode" == meta-scan ]]; then
    stage=compile-meta
    compile_gate meta meta-build.log ./internal/service
  fi
fi
if [[ "$http_mode" == all-owners ]]; then
  stage=owner-test-inputs
  for entry in "${installed_cases[@]}"; do
    read -r module pkg probe <<<"$entry"
    if [[ -z "$precompiled" ]]; then
      compile_gate "$module" "$probe-build.log" "./internal/$pkg"
      mv "$work/$pkg.test" "$work/$probe.test"
    fi
    binaries+=("$probe.test")
  done
fi
for binary in "${binaries[@]}"; do
  input="${precompiled:-$work}/$binary"
  if [[ ! -f "$input" || ! -x "$input" ]]; then
    echo "Missing or non-executable OceanBase test binary: $binary" >&2
    exit 2
  fi
  if [[ -n "$precompiled" ]]; then install -m 0700 "$input" "$work/$binary"; fi
done

stage=bootstrap
observer_options=()
resources='memory_limit=12G,system_memory=2G,log_disk_size=10G,datafile_size=8G,cpu_count=4'
if [[ "$restore" == 1 ]]; then
  if [[ $http_mode == all-owners && ! -s "$work/owner-images.tsv" ]]; then
    echo "Restore needs the full owner installation gate for all-owners" >&2
    exit 2
  fi
  # Two live tenants, each with its own 5 GiB unit per zone. No host bind mount.
  resources='memory_limit=18G,system_memory=2G,log_disk_size=16G,datafile_size=16G,cpu_count=8'
  backup_volume=$(docker volume create --label "$label")
  [[ $backup_volume =~ ^[a-f0-9]{64}$ ]] || exit 1
  observer_options=(-v "$backup_volume:/addp-drill")
fi
network=$(docker network create --internal --label "$label" "$name")
for zone in 1 2 3; do
  node=$(docker run --init --pull never --detach --label "$label" --name "$name-$zone" --network "$network" \
    ${observer_options[@]+"${observer_options[@]}"} --entrypoint /bin/bash "$image" -c 'exec sleep infinity')
  nodes+=("$node")
  address=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$node")
  addresses+=("$address")
  docker exec "$node" bash -ec 'mkdir "$1"; cp -al /root/demo/{bin,admin,lib} "$1/"; cd "$1";
    ./bin/obshell agent start --ip "$2" -P 2886' _ "$observer_home" "$address" >"$work/agent-$zone.log" 2>&1
done
if [[ $restore == 1 ]]; then
  docker exec "${nodes[0]}" mkdir -m 700 /addp-drill/log /addp-drill/data
fi
for zone in 1 2 3; do
  docker exec "${nodes[zone-1]}" "$observer_home/bin/obshell" cluster join -s "${addresses[0]}:2886" -z "addpz$zone" \
    -p 2881 -P 2882 -o "$resources,production_mode=false,syslog_level=WARN,enable_syslog_recycle=true,max_syslog_file_count=4" \
    >"$work/join-$zone.log" 2>&1
done
docker exec "${nodes[0]}" "$observer_home/bin/obshell" cluster init -n addp_disposable --rp "$root_password" >"$work/init.log" 2>&1

# cluster init returns when the command is accepted. Wait for all three
# observers to report ACTIVE before creating the tenant and its replicas.
# Without this barrier OceanBase can reject the first resource pool with
# "replica num not enough" while election/schema refresh is still in flight.
topology_deadline=$((SECONDS + 180))
while true; do
  active_servers=$(docker exec -i "${nodes[0]}" obclient --connect-timeout=5 -h 127.0.0.1 -P2881 \
    -u root@sys -p"$root_password" -NB -e "SELECT COUNT(*) FROM oceanbase.DBA_OB_SERVERS WHERE STATUS='ACTIVE'" 2>/dev/null || true)
  if [[ "$active_servers" == 3 ]]; then
    break
  fi
  if (( SECONDS >= topology_deadline )); then
    echo "OceanBase observers did not all become ACTIVE" >&2
    printf 'active_servers=%s\n' "$active_servers" >"$work/topology-ready.txt"
    exit 1
  fi
  sleep 2
done
printf 'active_servers=%s\n' "$active_servers" >"$work/topology-ready.txt"

sql() {
  local node=$1 user=$2 password=$3
  shift 3
  # Each client runs inside the selected OBServer's own network namespace.
  MYSQL_PWD=$password docker exec -e MYSQL_PWD -i "${nodes[node]}" \
    obclient --connect-timeout=5 -h 127.0.0.1 -P2881 -u "$user" -NB "$@"
}
sys_sql() {
  local node=$1
  shift
  sql "$node" root@sys "$root_password" "$@"
}
runtime_sql() {
  local node=$1
  shift
  sql "$node" addp_runtime@addp_platform "$runtime_password" -D addp_platform "$@"
}

stage=topology
sys_sql 0 -e 'SELECT VERSION()' | tee "$work/version.txt"
grep -Eq '^5[.]7[.]25-OceanBase_CE-v4[.]4[.]2([.]|$)' "$work/version.txt"
sys_sql 0 -e 'SELECT SVR_IP, ZONE, STATUS FROM oceanbase.DBA_OB_SERVERS ORDER BY ZONE' >"$work/servers.tsv"
for index in "${!addresses[@]}"; do
  printf '%s\taddpz%d\tACTIVE\n' "${addresses[index]}" "$((index + 1))"
done >"$work/expected-servers.tsv"
cmp "$work/expected-servers.tsv" "$work/servers.tsv"
sys_sql 0 -e 'SELECT ZONE,SVR_IP,MEM_CAPACITY,MEM_ASSIGNED,LOG_DISK_CAPACITY,LOG_DISK_ASSIGNED
  FROM oceanbase.GV$OB_SERVERS ORDER BY ZONE' >"$work/server-resources.tsv"
sys_sql 0 <<'SQL'
CREATE RESOURCE UNIT addp_unit MAX_CPU 2, MIN_CPU 2, MEMORY_SIZE '5G', LOG_DISK_SIZE '3G';
CREATE RESOURCE POOL addp_pool UNIT='addp_unit', UNIT_NUM=1, ZONE_LIST=('addpz1','addpz2','addpz3');
CREATE TENANT addp_platform PRIMARY_ZONE='RANDOM', LOCALITY='FULL{1}@addpz1,FULL{1}@addpz2,FULL{1}@addpz3',
  RESOURCE_POOL_LIST=('addp_pool') SET ob_compatibility_mode='mysql';
SQL
sql 0 root@addp_platform '' <<SQL
CREATE DATABASE addp_platform;
USE addp_platform;
CREATE TABLE index_probe (shard INT NOT NULL, id BIGINT NOT NULL, ref VARCHAR(32) NOT NULL, payload INT NOT NULL,
  PRIMARY KEY (shard,id)) PARTITION BY HASH(shard) PARTITIONS 4;
CREATE UNIQUE INDEX uk_probe_ref ON index_probe (ref) GLOBAL;
CREATE USER 'addp_runtime'@'127.0.0.1' IDENTIFIED BY '$runtime_password';
GRANT SELECT, INSERT, UPDATE ON addp_platform.index_probe TO 'addp_runtime'@'127.0.0.1';
SQL
tenant=$(sys_sql 0 -e "SELECT TENANT_ID FROM oceanbase.DBA_OB_TENANTS WHERE TENANT_NAME='addp_platform'")
[[ "$tenant" =~ ^[0-9]+$ ]]
locations="SELECT TABLE_ID, TABLET_ID, PARTITION_NAME, LS_ID, ZONE, SVR_IP, ROLE, REPLICA_TYPE, INDEX_NAME
  FROM oceanbase.CDB_OB_TABLE_LOCATIONS WHERE TENANT_ID=$tenant AND DATABASE_NAME='addp_platform'
  AND (TABLE_NAME='index_probe' OR INDEX_NAME='uk_probe_ref') ORDER BY TABLE_ID,TABLET_ID,ZONE"
sys_sql 0 -e "$locations" >"$work/table-and-index-replicas.tsv"
awk -F '\t' '
  NR == FNR { address[$2]=$1; next }
  $8 != "FULL" || address[$5] != $6 { exit 1 }
  { key=$1 FS $2; by_zone[key,$5]++; rows[key]++; leaders[key]+=($7=="LEADER") }
  $9 == "uk_probe_ref" { indexed[key]=1 }
  END {
    for (key in rows) {
      if (rows[key] != 3 || leaders[key] != 1 || by_zone[key,"addpz1"] != 1 ||
          by_zone[key,"addpz2"] != 1 || by_zone[key,"addpz3"] != 1) exit 1
      if (indexed[key]) index_tablets++; else table_tablets++
    }
    if (table_tablets != 4 || index_tablets < 1) exit 1
  }
' "$work/servers.tsv" "$work/table-and-index-replicas.tsv"
check_log_streams() {
  sys_sql 0 -e "SELECT LS_ID,ZONE,SVR_IP,ROLE,PAXOS_REPLICA_NUMBER,REPLICA_TYPE FROM oceanbase.CDB_OB_LS_LOCATIONS
    WHERE TENANT_ID=$1 ORDER BY LS_ID,ZONE" >"$2"
  awk -F '\t' '
    NR == FNR { address[$2]=$1; next }
    address[$2] != $3 || $6 != "FULL" { exit 1 }
    { by_zone[$1,$2]++; rows[$1]++ }
    $4=="LEADER" { if ($5 != 3) exit 1; leaders[$1]++ }
    END {
      for (id in rows) {
        if (rows[id] != 3 || leaders[id] != 1 || by_zone[id,"addpz1"] != 1 ||
            by_zone[id,"addpz2"] != 1 || by_zone[id,"addpz3"] != 1) exit 1
        checked++
      }
      if (!checked) exit 1
    }
  ' "$work/servers.tsv" "$2"
}
check_log_streams "$tenant" "$work/log-stream-replicas.tsv"

stage=index
runtime_sql 0 -e "INSERT INTO index_probe VALUES (0,1,'before',101)"
runtime_sql 1 -e "EXPLAIN SELECT payload FROM index_probe FORCE INDEX (uk_probe_ref) WHERE ref='before'" >"$work/index-plan.txt"
grep -Eq 'TABLE (GET|RANGE SCAN|FULL SCAN).*uk_probe_ref' "$work/index-plan.txt"
runtime_sql 1 -e "SELECT payload FROM index_probe FORCE INDEX (uk_probe_ref) WHERE ref='before'" | tee "$work/before.txt"
grep -qx '101' "$work/before.txt"
if runtime_sql 2 -e "INSERT INTO index_probe VALUES (1,2,'before',102)" >"$work/duplicate-before.txt" 2>&1; then exit 1; fi
grep -Eq 'ERROR 1062 .*uk_probe_ref' "$work/duplicate-before.txt"

stage=partition-plans
# Compare the same row via a complete hash key and without the partition
# column. Only the isolated observer reads SQL audit data. Never export SQL.
for shape in point fanout; do
  predicate='id=1'
  if [[ "$shape" == point ]]; then predicate='shard=0 AND id=1'; fi
  statement="SELECT payload AS addp_ob_$shape FROM index_probe FORCE INDEX (PRIMARY) WHERE $predicate"
  runtime_sql 1 -e "EXPLAIN EXTENDED $statement" >"$work/plan-$shape.txt"
  runtime_sql 1 -e "$statement" >"$work/plan-$shape-result.txt"
  grep -qx '101' "$work/plan-$shape-result.txt"
done
grep -Eiq 'partitions\(p[0-3]\)' "$work/plan-point.txt"
grep -Eiq 'partitions\(p(\[0-3\]|0, *p1, *p2, *p3)\)' "$work/plan-fanout.txt"
audit_sql="SELECT CASE WHEN LOCATE('SELECT payload AS addp_ob_point ',QUERY_SQL)=1 THEN 'point' ELSE 'fanout' END,
 TRACE_ID,PLAN_TYPE,PARTITION_CNT,RETURN_ROWS,MEMSTORE_READ_ROW_COUNT,SSSTORE_READ_ROW_COUNT,ELAPSED_TIME
 FROM oceanbase.GV\$OB_SQL_AUDIT WHERE TENANT_ID=$tenant AND RET_CODE=0
 AND (LOCATE('SELECT payload AS addp_ob_point ',QUERY_SQL)=1 OR LOCATE('SELECT payload AS addp_ob_fanout ',QUERY_SQL)=1)"
deadline=$((SECONDS+15))
while true; do
  sys_sql 0 -e "$audit_sql" >"$work/partition-audit.tsv"
  if awk -F '\t' '
    NF==8 && $2!="" && $3~/^[0-9]+$/ && $4~/^[0-9]+$/ && $5~/^1$/ && $6~/^[0-9]+$/ && $7~/^[0-9]+$/ && $8~/^[0-9]+$/ { seen[$1]=1 }
    END { exit !(seen["point"] && seen["fanout"]) }
  ' "$work/partition-audit.tsv"; then break; fi
  if (( SECONDS >= deadline )); then echo "Incomplete partition audit" >&2; exit 1; fi
  sleep 1
done

stage=storage-layouts
# Compare new writes, rollbacks and point reads independent of optimizer plan selection.
for layout in row column hybrid; do
  case "$layout" in
    row) groups='all columns' ;;
    column) groups='each column' ;;
    hybrid) groups='all columns, each column' ;;
  esac
  table="layout_$layout"
  sql 0 root@addp_platform '' -D addp_platform <<SQL
CREATE TABLE $table (shard INT NOT NULL, id BIGINT NOT NULL, amount DECIMAL(18,2) NOT NULL,
  PRIMARY KEY(shard,id)) PARTITION BY HASH(shard) PARTITIONS 4 WITH COLUMN GROUP($groups);
GRANT SELECT, INSERT, UPDATE ON addp_platform.$table TO 'addp_runtime'@'127.0.0.1';
SQL
  partitions=$(runtime_sql 0 -e "SELECT COUNT(*) FROM information_schema.partitions
    WHERE table_schema=DATABASE() AND table_name='$table' AND partition_name IS NOT NULL")
  [[ "$partitions" == 4 ]] || exit 1
  runtime_sql 0 -e "SHOW CREATE TABLE $table" >"$work/$layout-ddl.txt"
  grep -qi "CREATE TABLE" "$work/$layout-ddl.txt"
  definition=$(tr -d '[:space:]' <"$work/$layout-ddl.txt" | tr '[:upper:]' '[:lower:]')
  case "$layout" in
    row) [[ "$definition" != *eachcolumn* ]] || exit 1 ;;
    column) [[ "$definition" == *'withcolumngroup(eachcolumn)'* ]] || exit 1 ;;
    hybrid) [[ "$definition" == *'withcolumngroup(allcolumns,eachcolumn)'* ]] || exit 1 ;;
  esac
  runtime_sql 0 --skip-reconnect -e "SET SESSION ob_read_consistency=3;
    INSERT INTO $table VALUES (0,11,1.01),(1,12,2.02),(2,13,3.03),(3,14,4.04);
    SELECT ROW_COUNT();
    SELECT COUNT(*),MIN(ORA_ROWSCN),MAX(ORA_ROWSCN) FROM $table" >"$work/$layout-insert.tsv"
  awk -F '\t' 'NR==1 && $0=="4" { inserted=1 }
    NR==2 && NF==3 && $1==4 && $2~/^[1-9][0-9]*$/ && $3~/^[1-9][0-9]*$/ { visible=1 }
    END { exit !(inserted && visible && NR==2) }' "$work/$layout-insert.tsv"
  # Keep the transaction on one connection and retain the writer's evidence even
  # when a later cross-node read disagrees. Never retry either UPDATE.
  runtime_sql 1 --skip-reconnect -e "SET SESSION ob_read_consistency=3;
    SELECT CONNECTION_ID(),@@ob_read_consistency,CURRENT_SCN();
    START TRANSACTION; UPDATE $table SET amount=0; SELECT ROW_COUNT(); ROLLBACK;
    SELECT COUNT(*),SUM(amount) FROM $table;
    START TRANSACTION; UPDATE $table SET amount=amount+1 WHERE shard IN (0,3);
    SELECT ROW_COUNT(); COMMIT;
    SELECT CONNECTION_ID();
    SELECT shard,id,amount FROM $table ORDER BY shard" >"$work/$layout-writer.tsv"
  IFS=$'\t' read -r session consistency scn <"$work/$layout-writer.tsv"
  [[ $session =~ ^[0-9]+$ && $consistency == STRONG && $scn =~ ^[1-9][0-9]*$ ]] || exit 1
  committed=$(tail -1 "$work/$layout-insert.tsv" | cut -f3)
  # Compare the full decimal strings without floating point rounding.
  if (( ${#scn} < ${#committed} )) || [[ ${#scn} == ${#committed} && $scn < $committed ]]; then
    echo "$layout: reader SCN $scn precedes committed row version $committed" >&2
    exit 1
  fi
  printf '%s\tSTRONG\t%s\n4\n4\t10.10\n2\n%s\n0\t11\t2.01\n1\t12\t2.02\n2\t13\t3.03\n3\t14\t5.04\n' \
    "$session" "$scn" "$session" | cmp - "$work/$layout-writer.tsv"
done

check_layouts() {
  local node=$1 phase=$2 layout
  for layout in row column hybrid; do
    runtime_sql "$node" -e "SET SESSION ob_read_consistency=3;
      SELECT COUNT(*),SUM(amount) FROM layout_$layout;
      SELECT id,amount FROM layout_$layout ORDER BY amount DESC,id LIMIT 2 OFFSET 1;
      SELECT amount FROM layout_$layout WHERE shard=0 AND id=11" >"$work/$layout-$phase.tsv"
    printf '4\t12.10\n13\t3.03\n12\t2.02\n2.01\n' | cmp - "$work/$layout-$phase.tsv"
  done
}
check_layouts 2 committed

# Incremental writes also use row MemTables on columnar tables. Wait for a
# newer, completed major compaction in this disposable tenant only.
stage=layout-compaction
view="oceanbase.CDB_OB_MAJOR_COMPACTION WHERE TENANT_ID=$tenant"
before=$(sys_sql 0 -e "SELECT FROZEN_SCN FROM $view")
[[ "$before" =~ ^[0-9]+$ ]] || exit 1
printf 'before=%s\n' "$before" >"$work/layout-compaction.tsv"
sql 0 root@addp_platform '' -e 'ALTER SYSTEM MAJOR FREEZE'
deadline=$((SECONDS + 600))
while true; do
  progress=$(sys_sql 0 -e "SELECT FROZEN_SCN,LAST_SCN,STATUS,IS_ERROR FROM $view")
  printf '%s\n' "$progress" >>"$work/layout-compaction.tsv"
  IFS=$'\t' read -r frozen last state failed <<<"$progress"
  [[ "$frozen" =~ ^[0-9]+$ && "$last" =~ ^[0-9]+$ && "$failed" == NO ]] || exit 1
  if [[ "$state" == IDLE ]] && (( frozen > before && last >= frozen )); then break; fi
  if (( SECONDS >= deadline )); then echo "New tenant compaction did not finish" >&2; exit 1; fi
  sleep 3
done
check_layouts 1 compacted

stage=claim
for node in "${nodes[@]}"; do
  docker exec "$node" bash -ec '
    mapfile -t timezone_files < <(find /root/.obd/repository/oceanbase-ce/4.4.2.1 -type f -name "timezone*.data")
    [[ "${#timezone_files[@]}" -eq 4 ]]
    for data in "${timezone_files[@]}"; do
      target="$1/etc/${data##*/}"
      if [[ ! "$data" -ef "$target" ]]; then cp --remove-destination "$data" "$target"; fi
    done' _ "$observer_home"
done
sys_sql 0 <<SQL
SET SESSION ob_query_timeout=100000000;
ALTER SYSTEM LOAD MODULE DATA module=timezone tenant='addp_platform' infile='etc/';
ALTER TENANT addp_platform VARIABLES ob_tcp_invited_nodes='127.0.0.1,::1,${addresses[0]}';
SQL
timezone_deadline=$((SECONDS + 60))
for index in "${!nodes[@]}"; do
  timezone_error="$work/claim-timezone-$index.err"
  while true; do
    if timezone=$(sql "$index" root@addp_platform '' -e "SET SESSION time_zone='Asia/Shanghai'; SELECT @@session.time_zone" 2>"$timezone_error"); then
      break
    else
      timezone_status=$?
    fi
    if [[ ! -e "$work/claim-timezone-$index.first-error" ]]; then
      cp "$timezone_error" "$work/claim-timezone-$index.first-error"
    fi
    if ! grep -Eq '^ERROR 1298 \(' "$timezone_error"; then
      cat "$timezone_error" >&2
      exit "$timezone_status"
    fi
    if (( SECONDS >= timezone_deadline )); then
      echo "OceanBase timezone Asia/Shanghai did not become ready within 60s on ${addresses[index]}" >&2
      cat "$timezone_error" >&2
      exit "$timezone_status"
    fi
    sleep 2
  done
  printf '%s\t%s\n' "${addresses[index]}" "$timezone"
  if [[ "$timezone" != Asia/Shanghai ]]; then
    echo "OceanBase did not confirm Asia/Shanghai on ${addresses[index]}" >&2
    exit 1
  fi
done >"$work/claim-timezone.tsv"

stage=common-install
deployment_password=$(openssl rand -hex 20)
common_runtime_password=$(openssl rand -hex 20)
sql 0 root@addp_platform '' <<SQL
CREATE DATABASE common;
CREATE USER 'addp_common_deploy'@'${addresses[0]}' IDENTIFIED BY '$deployment_password';
CREATE USER 'addp_common_runtime'@'${addresses[0]}' IDENTIFIED BY '$common_runtime_password';
GRANT ALL ON common.* TO 'addp_common_deploy'@'${addresses[0]}';
GRANT SELECT, INSERT, UPDATE, DELETE ON common.* TO 'addp_common_runtime'@'${addresses[0]}';
SQL
docker cp "$work/oceanbase-common.test" "${nodes[0]}:$observer_home/oceanbase-common.test"
common_env=(-e "ADDP_TEST_OCEANBASE_COMMON_HOSTS=${addresses[0]},${addresses[1]},${addresses[2]}"
  -e ADDP_TEST_OCEANBASE_COMMON=1 -e ADDP_INFRA_DATABASE_PROVIDER=oceanbase -e TZ=Asia/Shanghai
  -e "ADDP_MYSQL_HOST=${addresses[0]}" -e ADDP_MYSQL_PORT=2881 -e ADDP_MYSQL_SSLMODE=disable)
prepare_common() {
  local phase=$1
  ADDP_DATABASE_DEPLOY_PASSWORD="$deployment_password" docker exec "${common_env[@]}" \
    -e "ADDP_TEST_OCEANBASE_COMMON_PHASE=$phase" -e ADDP_DATABASE_DEPLOY_USER=addp_common_deploy@addp_platform \
    -e ADDP_DATABASE_DEPLOY_PASSWORD "${nodes[0]}" "$observer_home/oceanbase-common.test" \
    -test.run '^TestOceanBaseCommonInstallation$' -test.v -test.timeout 120s >"$work/common-$phase.log" 2>&1
  grep -F -- '--- PASS: TestOceanBaseCommonInstallation ' "$work/common-$phase.log"
}
verify_transaction_recovery() {
  stage=common-transaction-recovery
  ADDP_DATABASE_RUNTIME_PASSWORD="$common_runtime_password" docker exec -e ADDP_TEST_OCEANBASE_TX=1 -e TZ=Asia/Shanghai \
    -e "ADDP_TEST_OB_FIRST=${addresses[0]}" -e "ADDP_TEST_OB_SECOND=${addresses[1]}" \
    -e ADDP_DATABASE_RUNTIME_USER=addp_common_runtime@addp_platform -e ADDP_DATABASE_RUNTIME_PASSWORD \
    "${nodes[0]}" "$observer_home/oceanbase-claim.test" \
    -test.run '^TestOceanBaseTransactionRecovery$' -test.v -test.timeout 150s >"$work/transaction-recovery.log" 2>&1
  for scenario in rollback_after_event rollback_after_update lost_before_commit lost_after_commit lock_wait deadlock; do
    grep -F -- "--- PASS: TestOceanBaseTransactionRecovery/$scenario " "$work/transaction-recovery.log"
  done
  grep -F -- '--- PASS: TestOceanBaseTransactionRecovery ' "$work/transaction-recovery.log"
}
verify_common_runtime() {
  local phase=$1 outcome scenario
  ADDP_DATABASE_RUNTIME_PASSWORD="$common_runtime_password" docker exec "${common_env[@]}" \
    -e "ADDP_TEST_OB_SECOND=${addresses[1]}" -e "ADDP_TEST_OCEANBASE_COMMON_PHASE=$phase" -e ADDP_DATABASE_RUNTIME_USER=addp_common_runtime@addp_platform \
    -e ADDP_DATABASE_RUNTIME_PASSWORD "${nodes[0]}" "$observer_home/oceanbase-common.test" \
    -test.run '^TestOceanBaseCommonRuntime$' -test.v -test.timeout 240s >"$work/common-$phase.log" 2>&1
  grep -F -- '--- PASS: TestOceanBaseCommonRuntime ' "$work/common-$phase.log"
  if [[ "$phase" == ready ]]; then
    for scenario in read_consistency storage_semantics string_order session_lifecycle named_locks sql_limits execution_resources \
      execution_references execution_references/delete_first_{true,false}_commit_{true,false}; do
      grep -F -- "--- PASS: TestOceanBaseCommonRuntime/$scenario " "$work/common-ready.log"
    done
    for outcome in {claim,renew,complete}_{rolled_back,committed}; do
      grep -F -- "--- PASS: TestOceanBaseCommonRuntime/worker_commit_recovery/$outcome " "$work/common-ready.log"
    done
  fi
}
prepare_common interrupt
verify_common_runtime pending
prepare_common prepare
stage=common-discovery
ADDP_DATABASE_DEPLOY_PASSWORD="$deployment_password" docker exec "${common_env[@]}" \
  -e ADDP_TEST_OCEANBASE_COMMON_PHASE=discovery -e ADDP_DATABASE_DEPLOY_USER=addp_common_deploy@addp_platform \
  -e ADDP_DATABASE_DEPLOY_PASSWORD "${nodes[0]}" "$observer_home/oceanbase-common.test" \
  -test.run '^TestOceanBaseSchemaDiscovery$' -test.v -test.timeout 120s >"$work/common-discovery.log" 2>&1
grep -E '^--- PASS: TestOceanBaseSchemaDiscovery [(]' "$work/common-discovery.log"
stage=common-install
verify_common_runtime ready
unset deployment_password

docker cp "$work/oceanbase-claim.test" "${nodes[0]}:$observer_home/oceanbase-claim.test"
verify_transaction_recovery
stage=common-id-backfill
ADDP_DATABASE_RUNTIME_PASSWORD="$common_runtime_password" docker exec "${common_env[@]}" \
  -e "ADDP_TEST_OB_ID_HOSTS=${addresses[0]},${addresses[1]},${addresses[2]}" \
  -e ADDP_DATABASE_RUNTIME_USER=addp_common_runtime@addp_platform -e ADDP_DATABASE_RUNTIME_PASSWORD \
  "${nodes[0]}" "$observer_home/oceanbase-claim.test" \
  -test.run '^TestOceanBaseExecutionIDBackfill$' -test.v -test.timeout 60s >"$work/common-id-backfill.log" 2>&1
grep -F -- '--- PASS: TestOceanBaseExecutionIDBackfill ' "$work/common-id-backfill.log"
if [[ "$http_mode" != odp-failover ]]; then unset common_runtime_password; fi

stage=claim
claim_password=$(openssl rand -hex 20)
sql 0 root@addp_platform '' <<SQL
CREATE USER 'addp_claim'@'${addresses[0]}' IDENTIFIED BY '$claim_password';
GRANT SELECT, INSERT, UPDATE, DELETE ON common.task_executions TO 'addp_claim'@'${addresses[0]}';
SQL
export ADDP_DATABASE_RUNTIME_PASSWORD="$claim_password"
docker exec -e ADDP_TEST_OCEANBASE_CLAIM=1 -e TZ=Asia/Shanghai \
  -e "ADDP_TEST_OB_FIRST=${addresses[0]}" -e "ADDP_TEST_OB_SECOND=${addresses[1]}" \
  -e ADDP_DATABASE_RUNTIME_USER=addp_claim@addp_platform -e ADDP_DATABASE_RUNTIME_PASSWORD \
  "${nodes[0]}" "$observer_home/oceanbase-claim.test" \
  -test.run '^TestOceanBaseClaimSkipsLockedHead$' -test.v -test.timeout 120s >"$work/claim.log" 2>&1
unset ADDP_DATABASE_RUNTIME_PASSWORD claim_password
grep -F -- '--- PASS: TestOceanBaseClaimSkipsLockedHead ' "$work/claim.log"
grep -F -- '--- PASS: TestOceanBaseClaimSkipsLockedHead/query_results ' "$work/claim.log"
for plan_name in claim claim-next recovery authorized-count authorized-page; do
  grep -E "plan=$plan_name$" "$work/claim.log"
done

stage=system-iam-principal-locks
iam_password=$(openssl rand -hex 20)
sql 0 root@addp_platform '' >"$work/system-iam-ddl.log" 2>&1 <<SQL
CREATE DATABASE system;
CREATE USER 'addp_iam_runtime'@'${addresses[0]}' IDENTIFIED BY '$iam_password';
GRANT SELECT, INSERT, UPDATE, DELETE ON system.* TO 'addp_iam_runtime'@'${addresses[0]}';
SQL
migration_dir="$root/system/backend/internal/migration"
for migration in mysql_iam/001_principals.sql \
  oceanbase_iam/{001_principal_lock_slots,002_lock_principal_writer,003_seed_principal_lock_slots,004_guard_principal_version,005_guard_principal_delete}.sql; do
  printf 'Installing %s\n' "$migration" >>"$work/system-iam-ddl.log"
  ddl=$(<"$migration_dir/$migration")
  printf 'USE system;\nDELIMITER $$\n%s\n$$\nDELIMITER ;\n' "$ddl" \
    | sql 0 root@addp_platform '' >>"$work/system-iam-ddl.log" 2>&1
done
docker cp "$work/iam.test" "${nodes[0]}:$observer_home/oceanbase-iam.test"
printf -v iam_hosts '%s:2881,' "${addresses[@]}"
ADDP_DATABASE_RUNTIME_PASSWORD="$iam_password" docker exec -e ADDP_TEST_OCEANBASE_IAM=1 -e TZ=Asia/Shanghai \
  -e "ADDP_TEST_OCEANBASE_IAM_HOSTS=${iam_hosts%,}" \
  -e ADDP_DATABASE_RUNTIME_USER=addp_iam_runtime@addp_platform -e ADDP_DATABASE_RUNTIME_PASSWORD \
  "${nodes[0]}" "$observer_home/oceanbase-iam.test" \
  -test.run '^TestOceanBasePrincipalAuthorizationLocks$' -test.v -test.timeout 60s >"$work/system-iam-principal-locks.log" 2>&1
unset iam_password
for test_name in TestOceanBasePrincipalAuthorizationLocks{,/direct_write_false,/direct_write_true}; do
  grep -E "^[[:space:]]*--- PASS: $test_name \(" "$work/system-iam-principal-locks.log"
done

stage=system-iam-tenant-revocation
tenant_deploy_password=$(openssl rand -hex 20)
tenant_runtime_password=$(openssl rand -hex 20)
sql 0 root@addp_platform '' >"$work/system-iam-tenant-accounts.log" 2>&1 <<SQL
DROP USER 'addp_iam_runtime'@'${addresses[0]}';
DROP DATABASE system;
CREATE DATABASE system;
CREATE USER 'addp_tenant_deploy'@'${addresses[0]}' IDENTIFIED BY '$tenant_deploy_password';
GRANT ALL ON system.* TO 'addp_tenant_deploy'@'${addresses[0]}' WITH GRANT OPTION;
CREATE USER 'addp_tenant_runtime'@'${addresses[0]}' IDENTIFIED BY '$tenant_runtime_password';
GRANT SELECT ON system.* TO 'addp_tenant_runtime'@'${addresses[0]}';
SQL
docker cp "$work/migration.test" "${nodes[0]}:$observer_home/oceanbase-iam-migration.test"
ADDP_DATABASE_DEPLOY_PASSWORD="$tenant_deploy_password" docker exec \
  -e ADDP_TEST_OCEANBASE_TENANT_REVOKE_FIXTURE=1 -e TZ=Asia/Shanghai -e ADDP_INFRA_DATABASE_PROVIDER=oceanbase \
  -e "ADDP_MYSQL_HOST=${addresses[0]}" -e ADDP_MYSQL_PORT=2881 -e ADDP_MYSQL_SSLMODE=disable \
  -e ADDP_DATABASE_DEPLOY_USER=addp_tenant_deploy@addp_platform -e ADDP_DATABASE_DEPLOY_PASSWORD \
  "${nodes[0]}" "$observer_home/oceanbase-iam-migration.test" \
  -test.run '^TestPrepareOceanBaseTenantRoleRevocationFixture$' -test.v -test.timeout 60s >"$work/system-iam-tenant-fixture.log" 2>&1
grep -F -- '--- PASS: TestPrepareOceanBaseTenantRoleRevocationFixture ' "$work/system-iam-tenant-fixture.log"
ADDP_DATABASE_DEPLOY_PASSWORD="$tenant_deploy_password" ADDP_DATABASE_RUNTIME_PASSWORD="$tenant_runtime_password" docker exec \
  -e ADDP_TEST_OCEANBASE_TENANT_REVOKE=1 -e TZ=Asia/Shanghai -e "ADDP_TEST_OCEANBASE_IAM_HOSTS=${iam_hosts%,}" \
  -e ADDP_DATABASE_DEPLOY_USER=addp_tenant_deploy@addp_platform -e ADDP_DATABASE_DEPLOY_PASSWORD \
  -e ADDP_DATABASE_RUNTIME_USER=addp_tenant_runtime@addp_platform -e ADDP_DATABASE_RUNTIME_PASSWORD \
  "${nodes[0]}" "$observer_home/oceanbase-iam-migration.test" \
  -test.run '^TestOceanBaseTenantRoleRevocation$' -test.v -test.timeout 60s >"$work/system-iam-tenant-revocation.log" 2>&1
unset tenant_deploy_password tenant_runtime_password
for test_name in TestOceanBaseTenantRoleRevocation{,/revocation_commit_recovery,/oauth_readers_and_revocation,/oauth_rejects_a_stale_authorization_snapshot,/tenant_initialization_and_administrator_guard,/membership_and_principal_lifecycle}; do
  grep -E "^[[:space:]]*--- PASS: $test_name \(" "$work/system-iam-tenant-revocation.log"
done

stage=system-installation
sql 0 root@addp_platform '' >"$work/system-installation-reset.log" 2>&1 <<SQL
DROP DATABASE system;
DROP USER 'addp_tenant_deploy'@'${addresses[0]}';
DROP USER 'addp_tenant_runtime'@'${addresses[0]}';
SQL
docker cp "$work/server.test" "${nodes[0]}:$observer_home/oceanbase-system-server.test"
run_installation() {
  local mode=$1 binary=$2 test_name=$3 log=$4
  ADDP_DATABASE_DEPLOY_PASSWORD="$installer_password" ADDP_DATABASE_RUNTIME_PASSWORD="$system_runtime_password" docker exec \
    -e "ADDP_TEST_OCEANBASE_IAM_HOSTS=${iam_hosts%,}" -e "ADDP_TEST_OCEANBASE_SYSTEM_INSTALL=$mode" -e TZ=Asia/Shanghai -e ADDP_INFRA_DATABASE_PROVIDER=oceanbase \
    -e "ADDP_MYSQL_HOST=${addresses[0]}" -e ADDP_MYSQL_PORT=2881 -e ADDP_MYSQL_SSLMODE=disable \
    -e "ADDP_DATABASE_DEPLOY_USER=$installer_user@addp_platform" -e ADDP_DATABASE_DEPLOY_PASSWORD \
    -e "ADDP_DATABASE_RUNTIME_USER=$runtime_user@addp_platform" -e ADDP_DATABASE_RUNTIME_PASSWORD \
    "${nodes[0]}" "$observer_home/oceanbase-system-$binary.test" \
    -test.run "^$test_name\$" -test.v -test.timeout 240s >"$work/system-installation-$log.log" 2>&1
}
install_modes=(clean resume)
if [[ -n "${iam49:-}" ]]; then
  docker cp "$work/server49.test" "${nodes[0]}:$observer_home/oceanbase-system-v49.test"
  install_modes=(upgrade clean resume)
fi
for mode in "${install_modes[@]}"; do
  installer_user="addp_system_${mode}_deploy"
  runtime_user="addp_system_${mode}_runtime"
  installer_password=$(openssl rand -hex 20)
  system_runtime_password=$(openssl rand -hex 20)
  sql 0 root@addp_platform '' >"$work/system-installation-$mode-accounts.log" 2>&1 <<SQL
CREATE DATABASE system;
CREATE USER '$installer_user'@'${addresses[0]}' IDENTIFIED BY '$installer_password';
GRANT ALL ON common.* TO '$installer_user'@'${addresses[0]}' WITH GRANT OPTION;
GRANT ALL ON system.* TO '$installer_user'@'${addresses[0]}' WITH GRANT OPTION;
CREATE USER '$runtime_user'@'${addresses[0]}' IDENTIFIED BY '$system_runtime_password';
GRANT SELECT, INSERT, UPDATE, DELETE ON common.* TO '$runtime_user'@'${addresses[0]}';
GRANT SELECT ON system.* TO '$runtime_user'@'${addresses[0]}';
SQL
  if [[ "$mode" == upgrade ]]; then
    run_installation clean v49 TestOceanBaseSystemInstallation upgrade
  else
    run_installation "$mode" server TestOceanBaseSystemInstallation "$mode"
  fi
  grep -F -- '--- PASS: TestOceanBaseSystemInstallation ' "$work/system-installation-$mode.log"
  grep -F -- '--- PASS: TestOceanBaseSystemInstallation/registry_restrict ' "$work/system-installation-$mode.log"
  grep -F -- '--- PASS: TestOceanBaseSystemInstallation/registry_queries ' "$work/system-installation-$mode.log"
  if [[ "$mode" != resume ]]; then
    grep -F -- '--- PASS: TestOceanBaseSystemInstallation/simple_platform_administrator ' "$work/system-installation-$mode.log"
    grep -F -- '--- PASS: TestOceanBaseSystemInstallation/simple_platform_administrator/identity_integrity ' "$work/system-installation-$mode.log"
    if [[ "$mode" == upgrade ]]; then
      run_installation upgrade server TestOceanBaseIAM49Upgrade iam-upgrade
      grep -F -- '--- PASS: TestOceanBaseIAM49Upgrade ' "$work/system-installation-iam-upgrade.log"
    fi
    sql 0 root@addp_platform '' >>"$work/system-installation-reset.log" 2>&1 <<SQL
DROP DATABASE system;
DROP USER '$installer_user'@'${addresses[0]}';
DROP USER '$runtime_user'@'${addresses[0]}';
SQL
  fi
done

stage=system-published-catalog
# The resumed installation is the final clean System schema, before source-plan fixtures.
for manifest in */authorization/permissions.yaml system/authorization/builtin_roles.yaml; do
  [[ -f "$manifest" && ! -L "$manifest" ]]
  mkdir -p "$work/iam-manifests/$(dirname "$manifest")"
  cp "$manifest" "$work/iam-manifests/$manifest"
done
docker cp "$work/iam-manifests" "${nodes[0]}:$observer_home/iam-manifests"
ADDP_DATABASE_RUNTIME_PASSWORD="$system_runtime_password" docker exec \
  -e "ADDP_TEST_OCEANBASE_IAM_MANIFESTS=$observer_home/iam-manifests" -e TZ=Asia/Shanghai -e ADDP_INFRA_DATABASE_PROVIDER=oceanbase \
  -e "ADDP_MYSQL_HOST=${addresses[0]}" -e ADDP_MYSQL_PORT=2881 -e ADDP_MYSQL_SSLMODE=disable \
  -e "ADDP_DATABASE_RUNTIME_USER=$runtime_user@addp_platform" -e ADDP_DATABASE_RUNTIME_PASSWORD \
  "${nodes[0]}" "$observer_home/oceanbase-iam-migration.test" \
  -test.run '^TestOceanBasePublishedCatalog$' -test.v -test.timeout 60s >"$work/system-published-catalog.log" 2>&1
grep -F -- '--- PASS: TestOceanBasePublishedCatalog ' "$work/system-published-catalog.log"

stage=source-plans
docker cp "$work/engineaccess.test" "${nodes[0]}:$observer_home/engineaccess.test"
ADDP_DATABASE_RUNTIME_PASSWORD="$system_runtime_password" docker exec \
  -e ADDP_TEST_OCEANBASE_SOURCE_PLANS=1 -e TZ=Asia/Shanghai -e ADDP_INFRA_DATABASE_PROVIDER=oceanbase \
  -e "ADDP_MYSQL_HOST=${addresses[1]}" -e ADDP_MYSQL_PORT=2881 -e ADDP_MYSQL_SSLMODE=disable \
  -e "ADDP_DATABASE_RUNTIME_USER=$runtime_user@addp_platform" -e ADDP_DATABASE_RUNTIME_PASSWORD \
  "${nodes[0]}" "$observer_home/engineaccess.test" \
  -test.run '^TestOceanBaseSourcePlans$' -test.v -test.timeout 120s >"$work/source-plans.log" 2>&1
grep -F -- '--- PASS: TestOceanBaseSourcePlans ' "$work/source-plans.log"
for size in 1 128; do
  grep -E "plan=source-rules-$size$" "$work/source-plans.log"
done

stage=system-http
if [[ "$http_mode" == 1 || "$http_mode" == all-owners || "$http_mode" == failover || "$http_mode" == odp-failover || "$meta_mode" == true ]]; then
  if [[ -n "$precompiled" ]]; then
    iam_build_image=${ADDP_TEST_OCEANBASE_BUILD_IMAGE:-$iam_build_image}
    docker image inspect "$iam_build_image" >/dev/null
  fi
  build_args='--services system-backend,gateway'
  if [[ "$meta_mode" == true ]]; then build_args+=',meta-backend,meta-worker'; fi
  if [[ "$http_mode" == manager-search ]]; then build_args+=',manager-backend,security-backend'; fi
  if [[ "$meta_mode" == true || "$http_mode" == all-owners ]]; then build_args+=' --force'; fi
  if [[ -n "$product_override" ]]; then
    product=$(cd "$product_override" && pwd)
    [[ -x "$product/system" && -x "$product/gateway" && -x "$product/manager" &&
      -x "$product/meta" && -x "$product/meta-worker" && -x "$product/security" &&
      -x "$product/addp-iam-bootstrap" ]] || {
      echo "ADDP_TEST_OCEANBASE_PRODUCT_DIR is missing a required ARM64 release binary" >&2
      exit 2
    }
    printf 'product_override=%s\n' "$product" >"$work/http-build.log"
  else
    make -C "$root" build "BUILD_ARGS=$build_args" >"$work/http-build.log" 2>&1
    make -C "$root" build-iam-bootstrap GOOS=linux GOARCH="$arch" >>"$work/http-build.log" 2>&1
    product="$root/dist/release-linux-$arch"
  fi

  http_sql_port=2881
  http_user_suffix=@addp_platform
  if [[ "$http_mode" == odp-failover || "$http_mode" == all-owners || "$meta_mode" == true ]]; then
    stage=system-http-odp
    odp_image=${ADDP_TEST_OCEANBASE_ODP_IMAGE:-ghcr.io/oceanbase/obproxy-ce:4.4.1.0-1@sha256:e54b71bebc837fcda3f3d15cfb601e72d906a344cbb75d9af59ae77d1a51ed3c}
    ensure_image "$odp_image"
    proxyro_password=$(openssl rand -hex 24)
    {
      printf "CREATE USER 'proxyro'@'%s' IDENTIFIED BY '%s';\n" "${addresses[0]}" "$proxyro_password"
      printf "GRANT SELECT ON *.* TO 'proxyro'@'%s';\n" "${addresses[0]}"
    } | sys_sql 0 >"$work/http-odp-account.log" 2>&1
    RS_LIST=$(printf '%s:2881;' "${addresses[@]}")
    PROXYRO_PASSWORD="$proxyro_password" PROXYSYS_PASSWORD="$(openssl rand -hex 24)" RS_LIST="${RS_LIST%;}" \
      docker run -d --pull never --label "$label" --network "container:${nodes[0]}" \
      -e APP_NAME=addp_disposable -e OB_CLUSTER=addp_disposable \
      -e ODP_PROXY_ID=1 -e ODP_CLIENT_SESSION_ID_VERSION=2 \
      -e ODP_ENABLE_SINGLE_LEADER_NODE_ROUTING=false \
      -e PROXYRO_PASSWORD -e PROXYSYS_PASSWORD -e RS_LIST "$odp_image" >"$work/http-odp-id.txt"
    odp_http=$(cat "$work/http-odp-id.txt")
    unset proxyro_password RS_LIST
    http_sql_port=2883
    http_user_suffix=@addp_platform#addp_disposable
    deadline=$((SECONDS + 60))
    while ! MYSQL_PWD="$system_runtime_password" docker exec -e MYSQL_PWD "${nodes[0]}" \
        obclient --connect-timeout=3 -h "${addresses[0]}" -P "$http_sql_port" -u "$runtime_user$http_user_suffix" \
        -NB -e 'SELECT VERSION()' >"$work/http-odp-version.txt" 2>"$work/http-odp-connection.log"; do
      if (( SECONDS >= deadline )) || [[ $(docker inspect --format '{{.State.Running}}' "$odp_http") != true ]]; then
        exit 1
      fi
      sleep 1
    done
    cmp "$work/version.txt" "$work/http-odp-version.txt"
    printf 'image=%s\nport=%s\n' "$odp_image" "$http_sql_port" >"$work/http-odp-release.txt"
  fi

  if [[ "$http_mode" == all-owners ]]; then
    stage=all-owners
    source "$root/scripts/infra/platform-database.sh"
    # Exact release images only. Keep the actual installer order from the production launcher.
    services=$(cut -f1 "$work/owner-images.tsv")
    owners=(system common)
    collect_owner() { owners+=("$1"); }
    addp_prepare_selected_databases collect_owner "$services"
    [[ ${#owners[@]} == 22 ]] || { echo "Incomplete database owner selection" >&2; exit 1; }
    for owner in "${owners[@]:2}"; do
      sql 0 root@addp_platform '' >>"$work/owner-accounts.log" 2>&1 <<SQL
CREATE DATABASE \`$owner\`;
GRANT ALL ON \`$owner\`.* TO '$installer_user'@'${addresses[0]}';
GRANT SELECT, INSERT, UPDATE, DELETE ON \`$owner\`.* TO '$runtime_user'@'${addresses[0]}';
SQL
      [[ $(sql 0 root@addp_platform '' -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='$owner'") == 0 ]] || exit 1
    done
    owner_env=(-e ENV=production -e TZ=Asia/Shanghai -e ADDP_INFRA_DATABASE_PROVIDER=oceanbase
      -e "ADDP_MYSQL_HOST=${addresses[0]}" -e "ADDP_MYSQL_PORT=$http_sql_port" -e ADDP_MYSQL_SSLMODE=disable
      -e "ADDP_DATABASE_RUNTIME_USER=$runtime_user$http_user_suffix" -e ADDP_DATABASE_RUNTIME_PASSWORD)
    release_installer() {
      local module=$1 kind=$2 service="$1-backend" entry=/app/server id
      shift 2
      if [[ "$module" == gateway ]]; then service=gateway; fi
      if [[ "$kind" == python ]]; then entry=python; fi
      id=$(awk -v name="$service" '$1==name { print $2 }' "$work/owner-images.tsv")
      [[ "$id" =~ ^sha256:[0-9a-f]{64}$ ]] || return 1
      ADDP_DATABASE_DEPLOY_PASSWORD="$installer_password" ADDP_DATABASE_RUNTIME_PASSWORD="$system_runtime_password" \
        ENCRYPTION_KEY="$owner_key" docker run --rm --pull never --label "$label" --network "container:${nodes[0]}" \
        "${owner_env[@]}" -e ENCRYPTION_KEY -e "ADDP_DATABASE_DEPLOY_USER=$installer_user$http_user_suffix" -e ADDP_DATABASE_DEPLOY_PASSWORD \
        --entrypoint "$entry" "$id" "$@" >>"$work/$module-$pass.log" 2>&1
    }
    check_python_owner() {
      local owner=$1 action=$2 id
      shift 2
      id=$(awk -v name="$owner-backend" '$1==name {print $2}' "$work/owner-images.tsv")
      [[ "$id" =~ ^sha256:[0-9a-f]{64}$ ]] || return 1
      ADDP_DATABASE_RUNTIME_PASSWORD="$system_runtime_password" docker run --rm --pull never \
        --label "$label" --network "container:${nodes[0]}" "${owner_env[@]}" "$@" \
        -v "$root/scripts/test/python-platform-database.py:/acceptance.py:ro" --entrypoint python \
        "$id" -c 'import runpy; runpy.run_path("/acceptance.py", run_name="__main__")' "$owner" "$action" \
        >"$work/$owner-$action.log" 2>&1
      grep -Fxq "PASS $owner $action" "$work/$owner-$action.log"
    }
    owner_runtime_sql() {
      MYSQL_PWD="$system_runtime_password" docker exec -e MYSQL_PWD "${nodes[0]}" obclient -NB \
        -h "${addresses[0]}" -P "$http_sql_port" -u "$runtime_user$http_user_suffix" -D "$1" -e "$2"
    }
    for owner in agent copilot; do check_python_owner "$owner" unprepared; done
    owner_key=$(openssl rand -base64 32)
    for pass in initial repeat; do
      addp_prepare_module_database system release_installer
      addp_prepare_selected_databases release_installer "$services"
      action=write
      if [[ "$pass" == repeat ]]; then action=read; fi
      for owner in agent copilot; do check_python_owner "$owner" "$action"; done
      for owner in "${owners[@]}"; do
        owner_runtime_sql "$owner" 'SELECT owner,version,pending_version FROM startup_schema_revision ORDER BY owner' >"$work/$owner-$pass.tsv"
        if owner_runtime_sql "$owner" 'CREATE TABLE addp_runtime_ddl_probe (id INT PRIMARY KEY)' 2>"$work/$owner-$pass.ddl"; then
          echo "Runtime unexpectedly created a table in $owner" >&2
          exit 1
        fi
        grep -Eq '^ERROR 1142 [(]42000[)]' "$work/$owner-$pass.ddl"
        awk -F '\t' 'NF!=3 || !$1 || $2!~/^[1-9][0-9]*$/ || $3!="0" { bad=1 } END { exit bad || !NR }' "$work/$owner-$pass.tsv"
        if [[ "$pass" == repeat ]]; then cmp "$work/$owner-initial.tsv" "$work/$owner-repeat.tsv"; fi
        revisions=$(awk 'END {print NR}' "$work/$owner-$pass.tsv")
        for node in 0 1 2; do
          sql "$node" root@addp_platform '' -D "$owner" -e "
            SELECT owner,version,pending_version FROM startup_schema_revision ORDER BY owner;
            SELECT table_name,ordinal_position,column_name,column_type,is_nullable,column_default,extra,generation_expression,collation_name
              FROM information_schema.columns WHERE table_schema=DATABASE() ORDER BY table_name,ordinal_position;
            SELECT table_name,index_name,non_unique,seq_in_index,column_name,sub_part FROM information_schema.statistics
              WHERE table_schema=DATABASE() ORDER BY table_name,index_name,seq_in_index;
            SELECT trigger_name,event_object_table,event_manipulation,action_timing,action_order,definer,action_statement
              FROM information_schema.triggers
              WHERE trigger_schema=DATABASE() ORDER BY trigger_name;
            SELECT routine_name,routine_type,security_type,sql_data_access,definer,routine_definition
              FROM information_schema.routines WHERE routine_schema=DATABASE() ORDER BY routine_type,routine_name" >"$work/$owner-$pass-$node.schema"
          head -n "$revisions" "$work/$owner-$pass-$node.schema" | cmp - "$work/$owner-$pass.tsv"
          (( $(wc -l <"$work/$owner-$pass-$node.schema") > revisions )) || exit 1
          cmp "$work/$owner-initial-0.schema" "$work/$owner-$pass-$node.schema"
        done
      done
    done
    unset owner_key
    # Only this isolated history test needs both identities to reject a modified migration digest.
    ADDP_DATABASE_DEPLOY_PASSWORD="$installer_password" check_python_owner agent history \
      -e "ADDP_DATABASE_DEPLOY_USER=$installer_user$http_user_suffix" -e ADDP_DATABASE_DEPLOY_PASSWORD
    echo "OceanBase: ${#owners[@]} databases prepared twice via ODP; revisions and three node schemas agree"

    stage=domain-writes
    failed=0
    for entry in "${installed_cases[@]}"; do
      read -r module pkg probe <<<"$entry"
      flag="ADDP_TEST_$(echo "$module" | tr 'a-z' 'A-Z')_DEPLOYMENT=1"
      log="$work/$probe.log"
      if ADDP_DATABASE_RUNTIME_PASSWORD="$system_runtime_password" docker run --rm --pull never \
          --label "$label" --network "container:${nodes[0]}" "${owner_env[@]}" -e "$flag" \
          -v "$work/$probe.test:/run/domain-test:ro" --entrypoint /run/domain-test "$iam_build_image" \
          -test.run "^$probe$" -test.v -test.timeout 120s >"$log" 2>&1 &&
          grep -q "^--- PASS: $probe " "$log" && ! grep -q -- '--- SKIP:' "$log"; then
        echo "$probe PASS" >>"$work/domain-results.txt"
      else
        echo "$probe FAIL" >>"$work/domain-results.txt"
        failed=1
      fi
    done
    [[ $failed == 0 ]]
  fi

  stage=system-http
  redis_image=${ADDP_TEST_OCEANBASE_REDIS_IMAGE:-$(docker compose --env-file /dev/null -f "$root/scripts/test/docker-compose.system-infra-configuration-t2.yml" config --no-interpolate --images redis)}
  ensure_image "$redis_image"
  redis_password=$(openssl rand -hex 24)
  manager_redis_password=$(openssl rand -hex 24)
  MANAGER_SEARCH_REDIS_PASSWORD="$manager_redis_password" REDIS_PASSWORD="$redis_password" ADDP_INFRA_REDIS_CONFIG_PASSWORD="$(openssl rand -hex 24)" \
    docker run -d --pull never --label "$label" --network "$network" \
    -e REDIS_PASSWORD -e MANAGER_SEARCH_REDIS_PASSWORD -e ADDP_INFRA_REDIS_CONFIG_PASSWORD --tmpfs /run/addp-redis:mode=0700 --tmpfs /data \
    -v "$root/scripts/infra/redis-authentication.sh:/addp/redis-authentication.sh:ro" \
    "$redis_image" sh /addp/redis-authentication.sh infra >"$work/http-redis-id.txt"
  redis_http=$(cat "$work/http-redis-id.txt")
  redis_address=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$redis_http")

  bootstrap_user=addp_offline_bootstrap
  bootstrap_password=$(openssl rand -hex 24)
  sql 0 root@addp_platform '' <<SQL
CREATE USER '$bootstrap_user'@'${addresses[0]}' IDENTIFIED BY '$bootstrap_password';
GRANT SELECT ON system.startup_schema_revision TO '$bootstrap_user'@'${addresses[0]}';
GRANT SELECT ON system.iam_bootstrap_state TO '$bootstrap_user'@'${addresses[0]}';
GRANT SELECT ON system.principals TO '$bootstrap_user'@'${addresses[0]}';
GRANT SELECT ON system.roles TO '$bootstrap_user'@'${addresses[0]}';
GRANT INSERT, UPDATE ON system.iam_bootstrap_state TO '$bootstrap_user'@'${addresses[0]}';
GRANT INSERT ON system.principals TO '$bootstrap_user'@'${addresses[0]}';
GRANT INSERT ON system.users TO '$bootstrap_user'@'${addresses[0]}';
GRANT INSERT ON system.local_accounts TO '$bootstrap_user'@'${addresses[0]}';
GRANT INSERT ON system.mfa_credentials TO '$bootstrap_user'@'${addresses[0]}';
GRANT INSERT ON system.role_assignments TO '$bootstrap_user'@'${addresses[0]}';
GRANT INSERT ON system.audit_logs TO '$bootstrap_user'@'${addresses[0]}';
SQL
  credentials=$(mktemp -d "$work/http-private.XXXXXXXX")
  bootstrap_container="$name-iam-bootstrap"
  {
    printf 'ENV=production\nTZ=Asia/Shanghai\nSYSTEM_BACKEND_PORT=8180\nPUBLIC_API_URL=http://127.0.0.1:8000\nCONSOLE_URL=http://127.0.0.1:8180\n'
    printf 'ADDP_INFRA_DATABASE_PROVIDER=oceanbase\nADDP_MYSQL_HOST=%s\nADDP_MYSQL_PORT=%s\nADDP_MYSQL_SSLMODE=disable\n' "${addresses[0]}" "$http_sql_port"
    printf 'ADDP_DATABASE_RUNTIME_USER=%s%s\nADDP_DATABASE_RUNTIME_PASSWORD=%s\n' "$runtime_user" "$http_user_suffix" "$system_runtime_password"
    printf 'REDIS_HOST=%s\nREDIS_PASSWORD=%s\n' "$redis_address" "$redis_password"
    for key in ENCRYPTION_KEY IAM_MFA_ENCRYPTION_KEY OAUTH_USER_CODE_PEPPER; do
      printf '%s=%s\n' "$key" "$(openssl rand -base64 32)"
    done
    while read -r key; do
      printf '%s=%s\n' "$key" "$(openssl rand -hex 24)"
    done < <(sed -n 's/.*getEnv("\([A-Z0-9_]*SERVICE_CLIENT_SECRET\)", "").*/\1/p' "$root/system/backend/internal/config/config.go")
  } >"$credentials/runtime.env"
  {
    awk '/^(ENV|TZ|ADDP_INFRA_DATABASE_PROVIDER|ADDP_MYSQL_[A-Z]+|IAM_MFA_ENCRYPTION_KEY)=/' "$credentials/runtime.env"
    printf 'ADDP_DATABASE_BOOTSTRAP_USER=%s%s\nADDP_DATABASE_BOOTSTRAP_PASSWORD=%s\n' "$bootstrap_user" "$http_user_suffix" "$bootstrap_password"
  } >"$credentials/bootstrap.env"
  unset bootstrap_password redis_password
  system_http=$(docker run -d --pull never --label "$label" --network "container:${nodes[0]}" \
    --env-file "$credentials/runtime.env" -v "$product:/release:ro" "$iam_build_image" /release/system)
  deadline=$((SECONDS + 60))
  until docker exec "$system_http" curl -fsS http://127.0.0.1:8180/health/ready >"$work/http-ready.json" 2>/dev/null; do
    if (( SECONDS >= deadline )) || [[ $(docker inspect --format '{{.State.Running}}' "$system_http") != true ]]; then
      docker logs "$system_http" >"$work/http-system.log" 2>&1
      exit 1
    fi
    sleep 1
  done

  stage=system-http-gateway-install
  gateway_user=addp_gateway_runtime
  gateway_password=$(openssl rand -hex 24)
  if [[ "$http_mode" != all-owners ]]; then
    sql 0 root@addp_platform '' >>"$work/http-gateway-accounts.log" 2>&1 <<SQL
CREATE DATABASE gateway;
GRANT ALL ON gateway.* TO '$installer_user'@'${addresses[0]}';
SQL
  fi
  sql 0 root@addp_platform '' >>"$work/http-gateway-accounts.log" 2>&1 <<SQL
CREATE USER '$gateway_user'@'${addresses[0]}' IDENTIFIED BY '$gateway_password';
GRANT SELECT ON gateway.* TO '$gateway_user'@'${addresses[0]}';
SQL
  ADDP_DATABASE_DEPLOY_PASSWORD="$installer_password" docker exec \
    -e "ADDP_DATABASE_DEPLOY_USER=$installer_user$http_user_suffix" -e ADDP_DATABASE_DEPLOY_PASSWORD \
    "$system_http" /release/gateway prepare-database >"$work/http-gateway-install.log" 2>&1
  if [[ "$meta_mode" == true ]]; then
    stage=meta-installation
    meta_user=addp_meta_runtime
    meta_password=$(openssl rand -hex 24)
    sql 0 root@addp_platform '' >"$work/meta-accounts.log" 2>&1 <<SQL
CREATE DATABASE meta;
GRANT ALL ON meta.* TO '$installer_user'@'${addresses[0]}';
GRANT REFERENCES ON system.engines TO '$installer_user'@'${addresses[0]}';
CREATE USER '$meta_user'@'${addresses[0]}' IDENTIFIED BY '$meta_password';
GRANT SELECT, INSERT, UPDATE, DELETE ON meta.* TO '$meta_user'@'${addresses[0]}';
GRANT SELECT, INSERT, UPDATE, DELETE ON common.* TO '$meta_user'@'${addresses[0]}';
SQL
    sql 0 root@addp_platform '' -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='meta'" >"$work/meta-tables-before.txt"
    [[ $(cat "$work/meta-tables-before.txt") == 0 ]] || exit 1
    ADDP_DATABASE_DEPLOY_PASSWORD="$installer_password" docker exec \
      -e "ADDP_DATABASE_DEPLOY_USER=$installer_user$http_user_suffix" -e ADDP_DATABASE_DEPLOY_PASSWORD \
      "$system_http" /release/meta prepare-database >"$work/meta-installation.log" 2>&1
    sql 0 root@addp_platform '' -e "SELECT owner,version,pending_version FROM meta.startup_schema_revision ORDER BY owner" >"$work/meta-revisions.tsv"
    awk '$1 ~ /^meta($|_scan_)/ && $2>0 && $3==0 { count++ } END { exit count!=4 || NR!=4 }' "$work/meta-revisions.tsv"
    if [[ "${meta_layout:-}" == grouped ]]; then
      # Disposable tenant only. Keep the production installer and runtime grants unchanged.
      stage=meta-tablegroup
      sql 0 root@addp_platform '' -D oceanbase >"$work/meta-tablegroup.log" 2>&1 <<'SQL'
CREATE TABLEGROUP addp_meta_inventory SHARDING = 'NONE';
ALTER TABLE meta.meta_item TABLEGROUP = 'addp_meta_inventory';
ALTER TABLE meta.authorization_basis_revisions TABLEGROUP = 'addp_meta_inventory';
ALTER TABLE meta.data_item_changes TABLEGROUP = 'addp_meta_inventory';
ALTER TABLE meta.catalog_feed_position TABLEGROUP = 'addp_meta_inventory';
CALL DBMS_BALANCE.TRIGGER_PARTITION_BALANCE();
SQL
      sql 0 root@addp_platform '' -e "SELECT TABLE_NAME, SHARDING FROM oceanbase.DBA_OB_TABLEGROUP_TABLES
        WHERE TABLEGROUP_NAME='addp_meta_inventory' ORDER BY TABLE_NAME" >"$work/meta-group.tsv"
    fi
    {
      awk '/^(ENV|TZ|ADDP_INFRA_DATABASE_PROVIDER|ADDP_MYSQL_[A-Z]+|REDIS_HOST|REDIS_PASSWORD|META_SERVICE_CLIENT_SECRET)=/' "$credentials/runtime.env"
      printf 'ADDP_DATABASE_RUNTIME_USER=%s%s\nADDP_DATABASE_RUNTIME_PASSWORD=%s\n' "$meta_user" "$http_user_suffix" "$meta_password"
      printf 'SYSTEM_URL=http://127.0.0.1:8180\nSERVICE_HOST=127.0.0.1\nMETA_WORKER_CONCURRENCY=1\n'
    } >"$credentials/meta.env"
    unset meta_password
  fi
  if [[ "$http_mode" == manager-search ]]; then
    stage=manager-search-infra
    meili_image=${ADDP_TEST_OCEANBASE_MEILI_IMAGE:-$(awk '/image: getmeili\/meilisearch:/ {print $2}' "$root/docker-compose.infra.yml")}
    objectstore_image=${ADDP_TEST_OCEANBASE_RUSTFS_IMAGE:-$(awk '/image: rustfs\/rustfs:/ {print $2}' "$root/scripts/infra/rustfs-platform.yml")}
    for dependency in "$meili_image" "$objectstore_image"; do
      ensure_image "$dependency"
    done
    meili_password=$(openssl rand -hex 24)
    MEILI_MASTER_KEY="$meili_password" docker run -d --pull never --label "$label" --network "$network" \
      -e MEILI_MASTER_KEY -e MEILI_ENV=production "$meili_image" >"$work/manager-meili-id.txt"
    meili_http=$(cat "$work/manager-meili-id.txt")
    meili_address=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$meili_http")
    deadline=$((SECONDS + 60))
    until docker exec "$system_http" curl -fsS "http://$meili_address:7700/health" >"$work/manager-meili-ready.json" 2>/dev/null; do
      if (( SECONDS >= deadline )); then exit 1; fi
      sleep 1
    done
    objectstore_key=$(openssl rand -hex 12)
    objectstore_secret=$(openssl rand -hex 24)
    RUSTFS_ACCESS_KEY="$objectstore_key" RUSTFS_SECRET_KEY="$objectstore_secret" \
      docker run -d --pull never --label "$label" --network "$network" \
      -e RUSTFS_ACCESS_KEY -e RUSTFS_SECRET_KEY -e RUSTFS_VOLUMES=/data --tmpfs /data:mode=1777 \
      "$objectstore_image" >"$work/manager-objectstore-id.txt"
    manager_objectstore=$(cat "$work/manager-objectstore-id.txt")
    objectstore_address=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$manager_objectstore")
    # /health can succeed before S3 accepts an authenticated bucket operation.
    # Poll a read only. Never replay bucket creation or the Manager action.
    wait_objectstore() {
      local host=$1 env_file=$2 evidence=$3 code deadline=$((SECONDS + 60))
      while true; do
        code=$(awk -F= '/^RUSTFS_ACCESS_KEY=/{u=$2} /^RUSTFS_SECRET_KEY=/{p=$2}
          END {printf "user = \"%s:%s\"\n", u, p}' "$env_file" |
          docker exec -i "$system_http" curl -sS -K - --max-time 5 --aws-sigv4 'aws:amz:us-east-1:s3' \
            -H 'x-amz-content-sha256: e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855' \
            -o /dev/null -w '%{http_code}' "http://$host:9000/")
        printf '%s\n' "$code" >>"$evidence"
        if [[ "$code" == 200 ]]; then return 0; fi
        if [[ "$code" != 503 ]] || (( SECONDS >= deadline )); then return 1; fi
        sleep 1
      done
    }
    deadline=$((SECONDS + 60))
    until docker exec "$system_http" curl -fsS "http://$objectstore_address:9000/health" >"$work/manager-objectstore-ready.json" 2>/dev/null; do
      if (( SECONDS >= deadline )); then exit 1; fi
      sleep 1
    done
    printf 'RUSTFS_ACCESS_KEY=%s\nRUSTFS_SECRET_KEY=%s\n' "$objectstore_key" "$objectstore_secret" >"$credentials/manager-store.env"
    wait_objectstore "$objectstore_address" "$credentials/manager-store.env" "$work/manager-s3-readiness.log"
    printf 'user = "%s:%s"\n' "$objectstore_key" "$objectstore_secret" | docker exec -i "$system_http" \
      curl -fsS -K - --aws-sigv4 'aws:amz:us-east-1:s3' -X PUT --data-binary '' \
      -H 'Content-Type: application/xml' -H 'x-amz-content-sha256: e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855' \
      -w 'http=%{http_code}\n' "http://$objectstore_address:9000/manager" >"$work/manager-objectstore-bucket.log" 2>&1
    {
      printf 'ADDP_INFRA_SEARCH_PROVIDER=meilisearch\nMEILISEARCH_URL=http://%s:7700\nMEILISEARCH_MASTER_KEY=%s\n' "$meili_address" "$meili_password"
      printf 'MANAGER_SEARCH_CONTENT_INDEX=oceanbase_manager_content_documents\n'
      printf 'ADDP_INFRA_OBJECTSTORE_PROVIDER=rustfs\nMINIO_ENDPOINT=%s:9000\nMINIO_USE_SSL=false\n' "$objectstore_address"
      printf 'MINIO_ROOT_USER=%s\nMINIO_ROOT_PASSWORD=%s\n' "$objectstore_key" "$objectstore_secret"
      printf 'MANAGER_SEARCH_REDIS_PASSWORD=%s\n' "$manager_redis_password"
    } >"$credentials/manager-search.env"
    unset manager_redis_password meili_password objectstore_key objectstore_secret
    for module in manager security; do
      stage="$module-installation"
      module_user="addp_${module}_runtime"
      module_password=$(openssl rand -hex 24)
      sql 0 root@addp_platform '' >"$work/$module-accounts.log" 2>&1 <<SQL
CREATE DATABASE $module;
GRANT ALL ON $module.* TO '$installer_user'@'${addresses[0]}';
CREATE USER '$module_user'@'${addresses[0]}' IDENTIFIED BY '$module_password';
GRANT SELECT, INSERT, UPDATE, DELETE ON $module.* TO '$module_user'@'${addresses[0]}';
SQL
      common_grant='GRANT SELECT ON common.startup_schema_revision'
      if [[ "$module" == manager ]]; then common_grant='GRANT SELECT, INSERT, UPDATE, DELETE ON common.*'; fi
      sql 0 root@addp_platform '' -e "$common_grant TO '$module_user'@'${addresses[0]}';" >>"$work/$module-accounts.log" 2>&1
      sql 0 root@addp_platform '' -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='$module'" >"$work/$module-tables-before.txt"
      [[ $(cat "$work/$module-tables-before.txt") == 0 ]]
      {
        awk -v module="$module" -F= '$1 ~ /^(ENV|TZ|ADDP_INFRA_DATABASE_PROVIDER|ADDP_MYSQL_[A-Z]+|ENCRYPTION_KEY)$/ || (module=="manager" && $1 ~ /^(REDIS_HOST|REDIS_PASSWORD)$/) || $1==toupper(module) "_SERVICE_CLIENT_SECRET"' "$credentials/runtime.env"
        printf 'ADDP_DATABASE_RUNTIME_USER=%s%s\nADDP_DATABASE_RUNTIME_PASSWORD=%s\n' "$module_user" "$http_user_suffix" "$module_password"
        printf 'SYSTEM_URL=http://127.0.0.1:8180\nSERVICE_HOST=127.0.0.1\n'
        if [[ "$module" == manager ]]; then cat "$credentials/manager-search.env"; fi
      } >"$credentials/$module.env"
      ADDP_DATABASE_DEPLOY_USER="$installer_user$http_user_suffix" ADDP_DATABASE_DEPLOY_PASSWORD="$installer_password" \
        docker run --rm --pull never --label "$label" --network "container:${nodes[0]}" \
        --env-file "$credentials/$module.env" -e ADDP_DATABASE_DEPLOY_USER -e ADDP_DATABASE_DEPLOY_PASSWORD \
        -v "$product:/release:ro" "$iam_build_image" "/release/$module" prepare-database >"$work/$module-installation.log" 2>&1
      sql 0 root@addp_platform '' -e "SELECT owner,version,pending_version FROM $module.startup_schema_revision ORDER BY owner" >"$work/$module-revisions.tsv"
      awk 'NF!=3 || $2<=0 || $3!=0 { invalid=1 } END { exit !NR || invalid }' "$work/$module-revisions.tsv"
      if [[ "$module" == manager ]]; then
        stage=manager-profile
        docker cp "$work/repository.test" "${nodes[0]}:$observer_home/oceanbase-manager.test"
        ADDP_DATABASE_RUNTIME_PASSWORD="$module_password" docker exec "${common_env[@]}" \
          -e ADDP_TEST_OCEANBASE_PROFILE=1 -e "ADDP_DATABASE_RUNTIME_USER=$module_user@addp_platform" \
          -e ADDP_DATABASE_RUNTIME_PASSWORD "${nodes[0]}" "$observer_home/oceanbase-manager.test" \
          -test.run '^TestOceanBaseManagerProfile$' -test.v -test.timeout 90s >"$work/manager-profile.log" 2>&1
        grep -F -- '--- PASS: TestOceanBaseManagerProfile/wide_replacement ' "$work/manager-profile.log"
        grep -F -- '--- PASS: TestOceanBaseManagerProfile ' "$work/manager-profile.log"
      fi
    done
    unset module_password
  fi
  sql 0 root@addp_platform '' >>"$work/http-gateway-accounts.log" 2>&1 <<SQL
GRANT INSERT ON gateway.api_access_logs TO '$gateway_user'@'${addresses[0]}';
SQL
  stage=system-http
  declarations=(gateway)
  if [[ "$meta_mode" == true ]]; then declarations+=(system meta); fi
  if [[ "$http_mode" == manager-search ]]; then declarations+=(manager security); fi
  for module in "${declarations[@]}"; do
    publisher_secret=$(openssl rand -hex 24)
    printf '{"secret":"%s"}\n' "$publisher_secret" | docker exec -i "$system_http" \
      /release/system provision-module-publisher "$module" >"$work/http-$module-declaration.log" 2>&1
    ADDP_TEST_PUBLISHER_SECRET="$publisher_secret" python3 -c '
import json
import os
import sys

with open(sys.argv[1]) as artifact:
    json.dump({"secret": os.environ["ADDP_TEST_PUBLISHER_SECRET"], "declaration": json.load(artifact)}, sys.stdout)
' "$root/$module/module-declaration.json" | docker exec -i -e SYSTEM_URL=http://127.0.0.1:8180 "$system_http" \
      /release/system publish-module-declaration "$module" >>"$work/http-$module-declaration.log" 2>&1
  done
  unset publisher_secret system_runtime_password
  {
    awk '/^(ENV|TZ|ADDP_INFRA_DATABASE_PROVIDER|ADDP_MYSQL_[A-Z]+|REDIS_HOST|REDIS_PASSWORD|GATEWAY_SERVICE_CLIENT_SECRET)=/' "$credentials/runtime.env"
    printf 'ADDP_DATABASE_RUNTIME_USER=%s%s\nADDP_DATABASE_RUNTIME_PASSWORD=%s\n' "$gateway_user" "$http_user_suffix" "$gateway_password"
    printf 'SYSTEM_URL=http://127.0.0.1:8180\nSERVICE_HOST=127.0.0.1\nGATEWAY_PORT=8000\nGATEWAY_PUBLISHED_PORT=8046\n'
  } >"$credentials/gateway.env"
  unset gateway_password
  gateway_http=$(docker run -d --pull never --label "$label" --network "container:${nodes[0]}" \
    --env-file "$credentials/gateway.env" -v "$product:/release:ro" "$iam_build_image" /release/gateway)
  deadline=$((SECONDS + 60))
  until docker exec "$gateway_http" curl -fsS http://127.0.0.1:8000/health/ready >"$work/http-gateway-ready.json" 2>/dev/null &&
    [[ "$(sql 0 root@addp_platform '' -D system -e "SELECT count(*) FROM module_runtime_instances i JOIN module_definitions m ON m.id=i.module_definition_id WHERE m.module_name='gateway' AND i.role='ingress' AND i.status='up'")" == 1 ]]; do
    if (( SECONDS >= deadline )) || [[ $(docker inspect --format '{{.State.Running}}' "$gateway_http") != true ]]; then
      docker logs "$gateway_http" >"$work/http-gateway.log" 2>&1
      exit 1
    fi
    sleep 1
  done
  printf 'gateway_ingress_up=1\n' >"$work/http-gateway-registration.txt"
  cat >"$credentials/iam-bootstrap" <<'WRAPPER'
#!/usr/bin/env bash
set -euo pipefail
directory=$(cd "$(dirname "$0")" && pwd)
arguments=("$@")
if [[ "$1" == apply ]]; then arguments=(apply --manifest bootstrap-manifest.json); fi
exec docker run --rm -it --pull never --label "$(cat "$directory/label")" --name "$(cat "$directory/container")" \
  --network "container:$(cat "$directory/db-node")" --env-file "$directory/bootstrap.env" \
  -v "$(cat "$directory/product"):/release:ro" \
  -v "$directory:/input:ro" -w /input "$(cat "$directory/image")" \
  /release/addp-iam-bootstrap "${arguments[@]}"
WRAPPER
  chmod 0700 "$credentials/iam-bootstrap"
  printf '%s\n' "$label" >"$credentials/label"
  printf '%s\n' "$bootstrap_container" >"$credentials/container"
  printf '%s\n' "${nodes[0]}" >"$credentials/db-node"
  printf '%s\n' "$product" >"$credentials/product"
  printf '%s\n' "$iam_build_image" >"$credentials/image"
  if docker exec "$system_http" /release/addp-iam-bootstrap prepare >"$work/http-bootstrap-runtime-denied.log" 2>&1; then
    exit 1
  fi
  grep -Fq 'requires dedicated ADDP_DATABASE_BOOTSTRAP credentials' "$work/http-bootstrap-runtime-denied.log"
  python3 "$root/scripts/test/platform-oceanbase-system-http.py" bootstrap "$credentials" | tee "$work/http-bootstrap.json"
  sql 0 root@addp_platform '' -e "DROP USER '$bootstrap_user'@'${addresses[0]}';"
  if [[ "$meta_mode" == true ]]; then
    if [[ "$http_mode" == manager-search ]]; then
      stage=manager-search-identity
      ADDP_TEST_MYSQL_TENANT_HOST="${addresses[0]}" ADDP_TEST_MYSQL_USER="$installer_user$http_user_suffix" \
      ADDP_TEST_MYSQL_PASSWORD="$installer_password" \
      ADDP_TEST_MYSQL_MEMBER_PASSWORD="$(openssl rand -hex 24)" ADDP_TEST_MYSQL_SEARCH_OPERATOR_PASSWORD="$(openssl rand -hex 24)" \
        bash -ec '
          docker exec -e ADDP_TEST_MYSQL_TENANT_HOST -e ADDP_TEST_MYSQL_USER -e ADDP_TEST_MYSQL_PASSWORD \
            -e ADDP_TEST_MYSQL_MEMBER_PASSWORD \
            -e ADDP_TEST_MYSQL_SEARCH_OPERATOR_PASSWORD -e "ADDP_TEST_MYSQL_PORT=$1" -e "ADDP_TEST_MYSQL_TENANT_FACTS=$2/manager-facts.json" \
            "$3" "$2/oceanbase-iam-migration.test" -test.run "^TestPrepareMySQLGatewayTenant$/^$" -test.v -test.timeout 90s
          docker cp "$3:$2/manager-facts.json" "$4/manager-facts.json"
          printf "%s\n" "$ADDP_TEST_MYSQL_MEMBER_PASSWORD" >"$4/manager-reader-password"
          printf "%s\n" "$ADDP_TEST_MYSQL_SEARCH_OPERATOR_PASSWORD" >"$4/manager-operator-password"
        ' _ "$http_sql_port" "$observer_home" "${nodes[0]}" "$credentials" >"$work/manager-identity.log" 2>&1
      grep -Fq -- '--- PASS: TestPrepareMySQLGatewayTenant ' "$work/manager-identity.log"
      unset installer_password
      stage=manager-search-startup
      security_http=$(docker run -d --pull never --label "$label" --network "container:${nodes[0]}" \
        --env-file "$credentials/security.env" -v "$product:/release:ro" "$iam_build_image" /release/security)
      manager_http=$(docker run -d --pull never --label "$label" --network "container:${nodes[0]}" \
        --env-file "$credentials/manager.env" -v "$product:/release:ro" "$iam_build_image" /release/manager)
      deadline=$((SECONDS + 60))
      until docker exec "$security_http" curl -fsS http://127.0.0.1:8194/health/ready >"$work/security-ready.json" 2>/dev/null &&
            docker exec "$manager_http" curl -fsS http://127.0.0.1:8081/health/ready >"$work/manager-ready.json" 2>/dev/null; do
        if (( SECONDS >= deadline )); then
          docker logs "$security_http" >"$work/security-backend.log" 2>&1
          docker logs "$manager_http" >"$work/manager-backend.log" 2>&1
          exit 1
        fi
        sleep 1
      done
    fi
    stage=meta-startup
    meta_http=$(docker run -d --pull never --label "$label" --network "container:${nodes[0]}" \
      --env-file "$credentials/meta.env" -v "$product:/release:ro" "$iam_build_image" /release/meta)
    deadline=$((SECONDS + 60))
    until docker exec "$meta_http" curl -fsS http://127.0.0.1:8082/health/ready >"$work/meta-ready.json" 2>/dev/null; do
      if (( SECONDS >= deadline )) || [[ $(docker inspect --format '{{.State.Running}}' "$meta_http") != true ]]; then
        docker logs "$meta_http" >"$work/meta-backend.log" 2>&1
        exit 1
      fi
      sleep 1
    done
    start_scan_worker() {
      docker run -d --pull never --label "$label" --network "container:${nodes[0]}" \
        --env-file "$credentials/meta.env" -v "$product:/release:ro" "$iam_build_image" /release/meta-worker
    }
    meta_worker=$(start_scan_worker)
    source_args=()
    if [[ "$http_mode" == meta-worker-failover ]]; then
      peer_worker=$(start_scan_worker)
      source_args=(-c shared_preload_libraries=pg_stat_statements)
    fi

    stage=meta-source
    source_image=${ADDP_TEST_OCEANBASE_SOURCE_POSTGRES_IMAGE:-public.ecr.aws/docker/library/postgres:15@sha256:74e110c41804365e3915fcc09d5e7a1eff50161aaa94d5da0e58e0cd75ae509c}
    ensure_image "$source_image"
    source_password=$(openssl rand -hex 24)
    POSTGRES_PASSWORD="$(openssl rand -hex 24)" docker run -d --pull never --label "$label" --network "$network" \
      -e POSTGRES_PASSWORD -e POSTGRES_DB=metric_fixture "$source_image" "${source_args[@]}" >"$work/meta-source-id.txt"
    meta_source=$(cat "$work/meta-source-id.txt")
    source_address=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$meta_source")
    deadline=$((SECONDS + 60))
    until docker exec "$meta_source" pg_isready -h 127.0.0.1 -U postgres -d metric_fixture >"$work/meta-source-ready.log" 2>&1; do
      if (( SECONDS >= deadline )) || [[ $(docker inspect --format '{{.State.Running}}' "$meta_source") != true ]]; then
        docker logs "$meta_source" >"$work/meta-source.log" 2>&1
        exit 1
      fi
      sleep 1
    done
    source_tables=(metric_people)
    if [[ "$http_mode" == manager-search ]]; then source_tables=(hostedcursor_orders hostedcursor_shipments); fi
    {
      if [[ "$http_mode" == meta-worker-failover ]]; then
        echo 'CREATE SCHEMA observation; CREATE EXTENSION pg_stat_statements WITH SCHEMA observation;'
      fi
      printf "CREATE ROLE meta_scan_reader LOGIN PASSWORD '%s';\n" "$source_password"
      for table in "${source_tables[@]}"; do
        printf "CREATE TABLE public.%s (id bigint PRIMARY KEY, label text NOT NULL);\n" "$table"
        printf "INSERT INTO public.%s VALUES (1,'source row');\nGRANT SELECT ON public.%s TO meta_scan_reader;\n" "$table" "$table"
      done
    } | docker exec -i "$meta_source" psql -XqAt -v ON_ERROR_STOP=1 -U postgres -d metric_fixture >"$work/meta-source-seed.log" 2>&1
    printf '%s\n' "$source_password" >"$credentials/meta-source-password"
    unset source_password
    stage=meta-gateway-scan
    product_sha=${ADDP_TEST_OCEANBASE_PRODUCT_SHA:-$(git -C "$root" rev-parse HEAD)}
    [[ "$product_sha" =~ ^[0-9a-f]{40}$ ]] || exit 2
    if [[ "$http_mode" == manager-search ]]; then
      stage=manager-gateway-search
      driver=(python3 "$root/scripts/test/mysql-manager-search-online.py" --oceanbase "$credentials" "$work" "$gateway_http" "$source_address" "$product_sha")
      if [[ -n "${ADDP_TEST_OCEANBASE_MODEL3D_IMAGE:-}" ]]; then
        stage=model3d-startup
        sample="$root/business/fixtures/manager/addp_online_model_fixture.osgb"
        docker run --rm --pull never --label "$label" --network none \
          -v "$sample:/tmp/model.osgb:ro" --entrypoint /bin/sh "${ADDP_TEST_OCEANBASE_CONVERTER_IMAGE:?}" \
          -ec '/opt/addp/model3d-workflow/bin/_3dtile -f gltf -i /tmp/model.osgb -o /tmp/model.glb >&2
               sha256sum /tmp/model.glb' >"$work/converter.sha256" 2>"$work/converter.log"
        grep -qx '4fcb80967cbca8ad1fed3020ced84f9cc93fb0b284faef0ffe084ee64fa7be09  /tmp/model.glb' "$work/converter.sha256"
        grep '^MODEL3D_WORKFLOW_SERVICE_CLIENT_SECRET=' "$credentials/runtime.env" >"$credentials/model3d.env"
        model_runtime=$(docker run -d --pull never --label "$label" --network "container:${nodes[0]}" \
          --env-file "$credentials/model3d.env" -e SYSTEM_URL=http://127.0.0.1:8180 -e RUNTIME_HOST=127.0.0.1 \
          -e PORT=8101 "$ADDP_TEST_OCEANBASE_MODEL3D_IMAGE")
        # A separate, disposable business store. Never register the platform bucket as a source.
        printf 'RUSTFS_ACCESS_KEY=%s\nRUSTFS_SECRET_KEY=%s\n' "$(openssl rand -hex 12)" "$(openssl rand -hex 24)" >"$credentials/model-source.env"
        model_source=$(docker run -d --pull never --label "$label" --network "$network" \
          --env-file "$credentials/model-source.env" -e RUSTFS_VOLUMES=/data --tmpfs /data:mode=1777 "$objectstore_image")
        model_address=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$model_source")
        deadline=$((SECONDS + 60))
        until docker exec "$gateway_http" curl -fsS "http://$model_address:9000/health" >/dev/null 2>&1 &&
              docker exec "$gateway_http" curl -fsS http://127.0.0.1:8101/health >"$work/model3d-health.json" 2>/dev/null; do
          if (( SECONDS >= deadline )); then exit 1; fi
          sleep 1
        done
        wait_objectstore "$model_address" "$credentials/model-source.env" "$work/model-s3-readiness.log"
        driver+=("${nodes[0]}" "$model_runtime" "$model_address:9000")
        stage=manager-search-model3d
      fi
    else
      driver=(python3 "$root/scripts/test/platform-oceanbase-meta-scan.py" "$credentials" "$work" \
      "$gateway_http" "${nodes[0]}" "$meta_source" "$source_address" "$product_sha")
    fi
    if [[ "$http_mode" == meta-worker-failover ]]; then
      stage=meta-worker-placement
      processes=("$system_http" "$gateway_http" "$meta_http" "$meta_worker" "$peer_worker" "$odp_http")
      process_format='{{.Id}} {{.State.Running}} {{.State.Pid}} {{.State.StartedAt}} {{.RestartCount}}'
      docker inspect --format "$process_format" "${processes[@]}" >"$work/worker-before.txt"
      [[ $(grep -c ' true [1-9][0-9]* ' "$work/worker-before.txt") == 6 ]]
      task_location="SELECT DISTINCT LS_ID, SVR_IP FROM oceanbase.CDB_OB_TABLE_LOCATIONS
        WHERE TENANT_ID=$tenant AND DATABASE_NAME='common' AND TABLE_NAME='task_executions' AND ROLE='LEADER'"
      task_leader() {
        sys_sql 0 -e "SET SESSION ob_query_timeout=3000000; $task_location"
      }
      task_leader >"$work/worker-initial.tsv"
      [[ $(wc -l <"$work/worker-initial.tsv") -eq 1 ]]
      read -r task_ls task_old <"$work/worker-initial.tsv"
      [[ "$task_ls" =~ ^[0-9]+$ ]]
      # The first observer owns the application network namespace. Only a
      # replica on one of the other two nodes may be the fault target.
      if [[ "$task_old" == "${addresses[0]}" ]]; then
        task_old=${addresses[1]}
        sys_sql 0 -e "ALTER SYSTEM SWITCH REPLICA LEADER LS = $task_ls SERVER = '$task_old:2882' TENANT = addp_platform;"
      fi
      for index in 1 2; do
        if [[ "${addresses[index]}" == "$task_old" ]]; then iam_fault_node=$index; fi
      done
      [[ -n "$iam_fault_node" ]]
      printf '%s\t%s\n' "$task_ls" "$task_old" >"$work/worker-expected.tsv"
      deadline=$((SECONDS + 60))
      until task_leader >"$work/worker-before.tsv" && cmp -s "$work/worker-expected.tsv" "$work/worker-before.tsv"; do
        if (( SECONDS >= deadline )); then exit 1; fi
        sleep 1
      done
      worker_sessions() {
        sql 0 root@addp_platform '' -e "SELECT SVR_IP, PROXY_SESSID FROM oceanbase.GV\$OB_PROCESSLIST
          WHERE USER='$meta_user' AND PROXY_SESSID > 0 ORDER BY SVR_IP, PROXY_SESSID"
      }
      worker_logs() {
        docker logs "$meta_worker" >"$work/meta-worker.log" 2>&1
        docker logs "$peer_worker" >"$work/peer-worker.log" 2>&1
      }
      stage=meta-worker-renewal
      "${driver[@]}" --worker-failover >"$work/$stage.log" 2>&1 &
      http_probe_pid=$!
      deadline=$((SECONDS + 180))
      until [[ -f "$work/worker-inject" ]]; do
        if (( SECONDS >= deadline )) || ! kill -0 "$http_probe_pid" 2>/dev/null; then
          worker_logs
          exit 1
        fi
        sleep 0.1
      done
      worker_sessions >"$work/worker-sessions-before.tsv"
      [[ -s "$work/worker-sessions-before.tsv" ]]
      task_leader >"$work/worker-at-stop.tsv"
      cmp "$work/worker-expected.tsv" "$work/worker-at-stop.tsv"
      kill -0 "$http_probe_pid"
      python3 -c 'import time; print(time.monotonic_ns())' >"$work/worker-stop-ns"
      docker stop --time 0 "${nodes[iam_fault_node]}" >"$work/worker-stopped.txt"
      [[ $(docker inspect --format '{{.State.Running}}' "${nodes[iam_fault_node]}") == false ]]
      deadline=$((SECONDS + 90))
      while true; do
        if task_leader >"$work/worker-after.tsv" 2>>"$work/worker-election.log" &&
            [[ $(wc -l <"$work/worker-after.tsv") -eq 1 ]] &&
            read -r observed_ls task_new <"$work/worker-after.tsv" &&
            [[ "$observed_ls" == "$task_ls" && "$task_new" != "$task_old" ]]; then
          for index in 0 1 2; do
            if [[ "${addresses[index]}" == "$task_new" ]]; then iam_new_node=$index; fi
          done
          [[ -z "${iam_new_node:-}" ]] || break
        fi
        if (( SECONDS >= deadline )); then exit 1; fi
        sleep 0.3
      done
      python3 -c 'import time; print(time.monotonic_ns())' >"$work/worker-elected-ns"
      probe_status=0
      wait "$http_probe_pid" || probe_status=$?
      http_probe_pid=
      worker_logs
      worker_sessions >"$work/worker-sessions-after.tsv"
      awk -v stopped="$task_old" '$1!=stopped && $2>0 { found=1 } END { exit !found }' "$work/worker-sessions-after.tsv"
      docker inspect --format "$process_format" "${processes[@]}" >"$work/worker-after.txt"
      cmp "$work/worker-before.txt" "$work/worker-after.txt"
      [[ "$probe_status" == 0 ]] || exit "$probe_status"
      docker stop --time 10 "$peer_worker" >/dev/null
    elif ! "${driver[@]}" | tee "$work/$stage.log"; then
      if [[ "$http_mode" == manager-search ]]; then
        docker logs "$manager_http" >"$work/manager-backend.log" 2>&1
        docker logs "$security_http" >"$work/security-backend.log" 2>&1
      fi
      docker logs "$meta_http" >"$work/meta-backend.log" 2>&1
      docker logs "$meta_worker" >"$work/meta-worker.log" 2>&1
      docker logs "$system_http" >"$work/http-system.log" 2>&1
      exit 1
    fi
    docker stop --time 10 "$meta_worker" "$meta_http" >/dev/null
    if [[ "$http_mode" == meta-scan ]]; then
      # Exercise the same installed schema after the Gateway scan. Direct
      # endpoints keep both writers and the observer on distinct OBServers.
      stage=meta-inventory-locks
      inventory_hosts=("${addresses[@]}")
      if [[ -n "${meta_layout:-}" ]]; then
        layout_check=(python3 "$root/scripts/test/platform-oceanbase-meta-scan.py" --inventory-layout "$work" "$meta_layout")
        layout_sql="SELECT COALESCE(INDEX_NAME,TABLE_NAME),TABLET_ID,LS_ID,ZONE,SVR_IP,ROLE,REPLICA_TYPE
          FROM oceanbase.CDB_OB_TABLE_LOCATIONS WHERE TENANT_ID=$tenant AND DATABASE_NAME='meta'
          AND (TABLE_NAME IN ('meta_item','authorization_basis_revisions','data_item_changes','catalog_feed_position')
            OR INDEX_NAME IN ('uq_meta_item_fingerprint','idx_meta_item_node','idx_meta_item_engine_tenant',
                              'idx_data_item_changes_source','uq_catalog_feed_seq')) ORDER BY TABLET_ID,ZONE"
        # Physical tablet movement may finish later than ALTER TABLE.
        deadline=$((SECONDS + 120))
        while :; do
          sys_sql 0 -e "$layout_sql" >"$work/meta-layout-before.tsv"
          if "${layout_check[@]}" before >"$work/meta-endpoints.txt"; then break; else rc=$?; fi
          if [[ "$meta_layout" != grouped || "$rc" != 3 || "$SECONDS" -ge "$deadline" ]]; then exit "$rc"; fi
          sleep 2
        done
        read -r -a inventory_hosts <"$work/meta-endpoints.txt"
      fi
      docker cp "$work/service.test" "${nodes[0]}:$observer_home/service.test"
      awk '/^(ENV|TZ|ADDP_INFRA_DATABASE_PROVIDER|ADDP_MYSQL_SSLMODE|ADDP_DATABASE_RUNTIME_PASSWORD)=/' \
        "$credentials/meta.env" >"$credentials/inventory.env"
      docker exec --env-file "$credentials/inventory.env" -e ADDP_TEST_CATALOG_FEED=1 \
        -e "ADDP_TEST_CATALOG_FEED_SIZE=${ADDP_TEST_CATALOG_FEED_SIZE:-1601}" \
        -e "ADDP_DATABASE_RUNTIME_USER=$meta_user@addp_platform" -e ADDP_MYSQL_PORT=2881 \
        -e "ADDP_MYSQL_HOST=${inventory_hosts[0]}" -e "ADDP_TEST_META_PEER=${inventory_hosts[1]}" \
        -e "ADDP_TEST_META_READER=${inventory_hosts[2]}" "${nodes[0]}" "$observer_home/service.test" \
        -test.run '^TestCatalogFeedConcurrentAppend$' -test.v -test.timeout 360s >"$work/$stage.log" 2>&1
      grep -F -- '--- PASS: TestCatalogFeedConcurrentAppend/inventory ' "$work/$stage.log"
      grep -F -- '--- PASS: TestCatalogFeedConcurrentAppend ' "$work/$stage.log"
      if [[ -n "${meta_layout:-}" ]]; then
        stage=meta-layout-audit
        sys_sql 0 -e "$layout_sql" >"$work/meta-layout-after.tsv"
        cmp "$work/meta-layout-before.tsv" "$work/meta-layout-after.tsv"
        # No query text or bind values. Collect after both commits, outside the timing window.
        audit_size=${ADDP_TEST_CATALOG_FEED_SIZE:-1601}
        audit_last=$((audit_size % 800))
        [[ "$audit_last" == 0 ]] && audit_last=800
        sql 0 root@addp_platform '' -e "SELECT REQUEST_TIME,SVR_IP,TRACE_ID,SQL_ID,TX_ID,ELAPSED_TIME,
          RPC_COUNT,RETRY_CNT,RET_CODE,AFFECTED_ROWS,STMT_TYPE FROM oceanbase.GV\$OB_SQL_AUDIT
          WHERE DB_NAME='meta' AND USER_NAME='addp_meta_runtime' AND IS_EXECUTOR_RPC=0
          AND ((STMT_TYPE='UPDATE' AND AFFECTED_ROWS IN (800,$audit_last)) OR (STMT_TYPE='INSERT' AND AFFECTED_ROWS=100))
          ORDER BY REQUEST_TIME" >"$work/meta-inventory-audit.tsv"
        "${layout_check[@]}" after
      fi
    fi
  else
  verify_http() {
    if ! python3 "$root/scripts/test/platform-oceanbase-system-http.py" "$1" "$credentials" "$gateway_http" | tee -a "$work/http-oauth.jsonl"; then
      docker logs "$gateway_http" >"$work/http-gateway.log" 2>&1
      docker logs "$system_http" >"$work/http-system.log" 2>&1
      return 1
    fi
  }
  verify_http before-switch

  stage=system-http-switchover
  process_format='{{.Id}} {{.State.Running}} {{.State.Pid}} {{.State.StartedAt}} {{.RestartCount}}'
  docker inspect --format "$process_format" "$system_http" "$gateway_http" >"$work/http-process-before.txt"
  [[ $(grep -c ' true [1-9][0-9]* ' "$work/http-process-before.txt") == 2 ]]
  iam_locations="SELECT TABLE_NAME, LS_ID, SVR_IP FROM oceanbase.CDB_OB_TABLE_LOCATIONS
    WHERE TENANT_ID=$tenant AND DATABASE_NAME='system' AND ROLE='LEADER'
    AND TABLE_NAME IN ('principals','oauth_device_authorizations') ORDER BY TABLE_NAME"
  iam_leader() {
    awk '
      NR==1 && $1=="oauth_device_authorizations" { stream=$2; leader=$3 }
      NR==2 && $1=="principals" && $2==stream && $3==leader { matched=1 }
      END { if (NR==2 && matched) print stream, leader; else exit 1 }
    ' "$1"
  }
  sys_sql 0 -e "$iam_locations" >"$work/http-iam-leader-before.tsv"
  read -r iam_stream iam_old < <(iam_leader "$work/http-iam-leader-before.tsv")
  [[ "$iam_stream" =~ ^[0-9]+$ ]]
  plan_iam_switch() {
    iam_target=${1:-${addresses[1]}}
    if [[ "$iam_old" == "$iam_target" ]]; then iam_target=${addresses[2]}; fi
    sys_sql 0 -e "ALTER SYSTEM SWITCH REPLICA LEADER LS = $iam_stream SERVER = '$iam_target:2882' TENANT = addp_platform;" \
      >"$work/http-switchover.log" 2>&1
    printf 'oauth_device_authorizations\t%s\t%s\nprincipals\t%s\t%s\n' \
      "$iam_stream" "$iam_target" "$iam_stream" "$iam_target" >"$work/http-iam-leader-expected.tsv"
    deadline=$((SECONDS + 60))
    until sys_sql 0 -e "SET SESSION ob_query_timeout=5000000; $iam_locations" >"$work/http-iam-leader-after.tsv" 2>>"$work/http-switchover.log" &&
      cmp -s "$work/http-iam-leader-expected.tsv" "$work/http-iam-leader-after.tsv"; do
      if (( SECONDS >= deadline )); then echo "System IAM log stream $iam_stream did not move to $iam_target" >&2; exit 1; fi
      sleep 2
    done
  }
  if [[ "$http_mode" == failover || "$http_mode" == odp-failover ]]; then
    stage=system-http-failover
    fault_target=$iam_old
    if [[ "$http_mode" == odp-failover ]]; then
      docker inspect --format "$process_format" "$odp_http" >"$work/http-odp-before.txt"
      odp_sessions() {
        sql 0 root@addp_platform '' -e "SET SESSION ob_query_timeout=5000000;
          SELECT SVR_IP, PROXY_SESSID FROM oceanbase.GV\$OB_PROCESSLIST
          WHERE USER='$runtime_user' AND PROXY_SESSID > 0 ORDER BY SVR_IP, PROXY_SESSID"
      }
      odp_sessions >"$work/http-odp-sessions-before.tsv"
      # The stopped observer has to hold a live System session through ODP.
      fault_target=$(awk -v keep="${addresses[0]}" -v leader="$iam_old" '
        $1!=keep && !candidate { candidate=$1 }
        $1!=keep && $1==leader { candidate=leader }
        END { if (candidate) print candidate; else exit 1 }
      ' "$work/http-odp-sessions-before.tsv")
    elif [[ "$iam_old" == "${addresses[0]}" ]]; then
      fault_target=${addresses[1]}
    fi
    if [[ "$fault_target" != "$iam_old" ]]; then
      plan_iam_switch "$fault_target"
      mv "$work/http-iam-leader-before.tsv" "$work/http-iam-leader-initial.tsv"
      mv "$work/http-iam-leader-after.tsv" "$work/http-iam-leader-before.tsv"
      iam_old=$iam_target
    fi
    for index in 1 2; do
      if [[ "${addresses[index]}" == "$iam_old" ]]; then iam_fault_node=$index; fi
    done
    [[ -n "$iam_fault_node" ]]

    if [[ "$http_mode" == odp-failover ]]; then
      # Keep this pool separate from the System identity used to select the victim.
      session_log="$work/http-odp-pool.log"
      ADDP_DATABASE_RUNTIME_PASSWORD="$common_runtime_password" docker exec \
        -e ADDP_TEST_OB_ODP_SESSION=1 -e TZ=Asia/Shanghai -e ADDP_INFRA_DATABASE_PROVIDER=oceanbase \
        -e "ADDP_MYSQL_HOST=${addresses[0]}" -e "ADDP_MYSQL_PORT=$http_sql_port" -e ADDP_MYSQL_SSLMODE=disable \
        -e "ADDP_DATABASE_RUNTIME_USER=addp_common_runtime$http_user_suffix" -e ADDP_DATABASE_RUNTIME_PASSWORD \
        "${nodes[0]}" "$observer_home/oceanbase-common.test" \
        -test.run '^TestOceanBaseODPSession$' -test.v -test.timeout 300s >"$session_log" 2>&1 &
      session_probe_pid=$!
      unset common_runtime_password
      deadline=$((SECONDS + 45))
      until grep -qx ODP_SESSION_READY "$session_log" 2>/dev/null; do
        if (( SECONDS >= deadline )) || ! kill -0 "$session_probe_pid" 2>/dev/null; then
          echo "ODP pool failed to establish a reusable connection before failover" >&2
          exit 1
        fi
        sleep 0.2
      done
    fi

    python3 "$root/scripts/test/platform-oceanbase-system-http.py" observe-failover "$credentials" "$gateway_http" "$work" \
      >"$work/http-fault-sampler.log" 2>&1 &
    http_probe_pid=$!
    await_probe() {
      until [[ -s "$1" && -s "$2" ]]; do
        if (( SECONDS >= deadline )) || ! kill -0 "$http_probe_pid" 2>/dev/null; then
          cat "$work/http-fault-sampler.log" >&2
          echo "Gateway did not reach the $3 sample condition" >&2
          exit 1
        fi
        sleep 0.2
      done
    }
    record_time() {
      python3 -c 'import time; print(time.monotonic_ns())' >"$1.tmp"
      mv "$1.tmp" "$1"
    }
    deadline=$((SECONDS + 45))
    await_probe "$work/http-fault-revoked-ready" "$work/http-fault-valid-ready" ready
    # Recheck placement after the sampler has established both baselines.
    sys_sql 0 -e "$iam_locations" >"$work/http-iam-leader-at-injection.tsv"
    cmp "$work/http-iam-leader-before.tsv" "$work/http-iam-leader-at-injection.tsv"
    if [[ "$http_mode" == odp-failover ]]; then
      odp_sessions >"$work/http-odp-sessions-at-injection.tsv"
      awk -v stopped="$iam_old" '$1==stopped { found=1 } END { exit !found }' "$work/http-odp-sessions-at-injection.tsv"
    fi
    record_time "$work/http-fault-started-ns"
    docker stop --time 0 "${nodes[iam_fault_node]}" >"$work/http-fault-stopped-node.txt"
    [[ $(docker inspect --format '{{.State.Running}}' "${nodes[iam_fault_node]}") == false ]]
    record_time "$work/http-fault-stopped-ns"
    deadline=$((SECONDS + 120))
    while true; do
      if sys_sql 0 -e "SET SESSION ob_query_timeout=5000000; $iam_locations" >"$work/http-iam-leader-after.tsv" 2>>"$work/http-fault-election.log" &&
        read -r observed_stream iam_target < <(iam_leader "$work/http-iam-leader-after.tsv") &&
        [[ "$observed_stream" == "$iam_stream" && "$iam_target" != "$iam_old" ]]; then
        for index in "${!addresses[@]}"; do
          if [[ "${addresses[index]}" == "$iam_target" ]]; then iam_new_node=$index; fi
        done
        [[ -z "${iam_new_node:-}" ]] || break
      fi
      if (( SECONDS >= deadline )); then echo "No new IAM leader for log stream $iam_stream" >&2; exit 1; fi
      sleep 0.5
    done
    record_time "$work/http-fault-new-leader-ns"
    await_probe "$work/http-fault-revoked-recovered-ns" "$work/http-fault-valid-recovered-ns" recovered
    verify_http after-switch
    if [[ "$http_mode" == odp-failover ]]; then
      odp_sessions >"$work/http-odp-sessions-after.tsv"
      awk -v stopped="$iam_old" '$1!=stopped { found=1 } END { exit !found }' "$work/http-odp-sessions-after.tsv"
      docker inspect --format "$process_format" "$odp_http" >"$work/http-odp-after.txt"
      cmp "$work/http-odp-before.txt" "$work/http-odp-after.txt"
    fi
    touch "$work/http-fault-finished"
    if ! wait "$http_probe_pid"; then
      cat "$work/http-fault-sampler.log" >&2
      exit 1
    fi
    http_probe_pid=
    tail -n 1 "$work/http-fault-sampler.log" | tee "$work/http-fault-recovery.json"
    cp "$work/http-iam-leader-after.tsv" "$work/http-iam-leader-expected.tsv"
  else
    plan_iam_switch
    verify_http after-switch
  fi
  docker inspect --format "$process_format" "$system_http" "$gateway_http" >"$work/http-process-after.txt"
  cmp "$work/http-process-before.txt" "$work/http-process-after.txt"
  sys_sql 0 -e "$iam_locations" >"$work/http-iam-leader-after-oauth.tsv"
  cmp "$work/http-iam-leader-expected.tsv" "$work/http-iam-leader-after-oauth.tsv"
  if [[ "$http_mode" == odp-failover ]]; then
    docker exec "${nodes[0]}" touch "$observer_home/odp-recovered"
    if ! wait "$session_probe_pid"; then
      session_probe_pid=
      echo "ODP pool verification failed, see http-odp-pool.log" >&2
      exit 1
    fi
    session_probe_pid=
    grep -Fq -- '--- PASS: TestOceanBaseODPSession/named_locks ' "$session_log"
    grep -q '^--- PASS: TestOceanBaseODPSession ' "$session_log"
  fi
  fi
  docker stop --time 10 "$gateway_http" >/dev/null
  docker rm -fv "$gateway_http" >/dev/null
  gateway_http=
  docker rm -fv "$system_http" >/dev/null
  system_http=
  docker rm -fv "$redis_http" >/dev/null
  redis_http=
fi

if [[ $restore == 1 ]]; then
  # Only the disposable cluster owns these names, the fresh shared volume and root@sys.
  stage=restore-baseline
  [[ $(sys_sql 0 -e "SELECT COUNT(*) FROM oceanbase.DBA_OB_TENANTS WHERE TENANT_NAME='addp_drill'") == 0 ]] || exit 1
  [[ $(sys_sql 0 -e "SELECT COUNT(*) FROM oceanbase.CDB_OB_BACKUP_JOB_HISTORY WHERE TENANT_ID=$tenant") == 0 ]] || exit 1
  sys_sql 0 -e "CREATE RESOURCE POOL drill_pool UNIT='addp_unit', UNIT_NUM=1,
    ZONE_LIST=('addpz1','addpz2','addpz3')"
  # Use the exact principal, membership, role and committed version observed through Gateway.
  identity=$(python3 - "$work/http-oauth.jsonl" <<'PY_ID'
import json, sys
from pathlib import Path
events = map(json.loads, Path(sys.argv[1]).read_text().splitlines())
row, = [event for event in events if event.get("result") == "passed"]
keys = ("tenant_id", "principal_id", "membership_id", "revoked_assignment_id", "authorization_version_after", "administrator_assignment_id")
# Gateway serializes identity IDs as decimal strings. The evidence writer
# records the authorization version as a JSON number. Only emit signed BIGINTs.
values = []
for key in keys:
    value = row[key]
    if key != "authorization_version_after":
        if not (isinstance(value, str) and value.isascii() and value.isdecimal() and not value.startswith("0") and len(value) <= 19):
            raise SystemExit("Invalid Gateway identity " + key)
        value = int(value)
    if type(value) is not int or not 0 < value < 2**63:
        raise SystemExit("Invalid Gateway value " + key)
    values.append(value)
print(*values)
PY_ID
)
  read -r business principal membership revoked version admin <<<"$identity"
  iam="SET SESSION time_zone='Asia/Shanghai';
    SELECT p.id,p.authorization_version,m.id,a.id FROM principals p
    JOIN tenant_memberships m ON m.principal_id=p.id AND m.tenant_id=$business
    JOIN role_assignments a ON a.principal_id=p.id AND a.tenant_id=m.tenant_id
    JOIN roles r ON r.id=a.role_id AND r.role_key='tenant.engine_management_reader'
    WHERE p.id=$principal AND p.status='active' AND m.status='active' AND m.id=$membership
      AND a.id=$revoked AND a.status='revoked'
      AND EXISTS (SELECT 1 FROM role_assignments b JOIN roles t ON t.id=b.role_id
        WHERE b.id=$admin AND b.principal_id=p.id AND b.tenant_id=m.tenant_id AND b.status='active'
        AND b.valid_until IS NULL AND b.valid_from<=CURRENT_TIMESTAMP(6) AND m.expires_at IS NULL
        AND t.status='active' AND t.role_key='tenant.administrator')"
  sql 0 root@addp_platform '' -D system -e "$iam" >"$work/source-iam.tsv"
  printf '%s\t%s\t%s\t%s\n' "$principal" "$version" "$membership" "$revoked" | cmp - "$work/source-iam.tsv"
  revisions="SELECT table_schema FROM information_schema.tables WHERE table_name='startup_schema_revision' ORDER BY table_schema"
  sql 0 root@addp_platform '' -e "$revisions" >"$work/source-databases.tsv"
  if [[ $http_mode == all-owners ]]; then
    printf '%s\n' "${owners[@]}" | LC_ALL=C sort | cmp - "$work/source-databases.tsv"
    for layout in row column hybrid; do
      runtime_sql 0 -e "SELECT shard,id,amount FROM layout_$layout ORDER BY shard,id" >"$work/source-$layout-rows.tsv"
      printf '0\t11\t2.01\n1\t12\t2.02\n2\t13\t3.03\n3\t14\t5.04\n' | cmp - "$work/source-$layout-rows.tsv"
    done
  else
    printf 'common\ngateway\nsystem\n' | cmp - "$work/source-databases.tsv"
  fi
  revision_sql=
  while read -r db; do
    revision_sql+="SELECT '$db',owner,version,pending_version FROM \`$db\`.startup_schema_revision ORDER BY owner;"
  done <"$work/source-databases.tsv"
  sql 0 root@addp_platform '' -e "$revision_sql" >"$work/source-revisions.tsv"
  awk -F '\t' 'NR==FNR {need[$1]=1; next}
    NF!=4 || !($1 in need) || !$2 || $3!~/^[1-9][0-9]*$/ || $4!="0" {bad=1}
    {need[$1]=0} END {for (db in need) if (need[db]) bad=1; exit bad}' \
    "$work/source-databases.tsv" "$work/source-revisions.tsv"

  sql 0 root@addp_platform '' -D addp_platform -e "CREATE TABLE drill_marker (shard INT NOT NULL, id BIGINT NOT NULL, ref VARCHAR(32), payload INT, PRIMARY KEY(shard,id));
    GRANT INSERT, SELECT ON addp_platform.drill_marker TO 'addp_runtime'@'127.0.0.1'"
  runtime_sql 0 -e "INSERT INTO drill_marker SELECT * FROM index_probe"
  stage=archive
  # Native SQL returns after enqueue. Only an empty history is pending; never retry SQL errors.
  await_record() {
    local query=$1 output=$2 until_time=$((SECONDS + 1200))
    while true; do
      sys_sql 0 -e "$query" >"$work/$output.tsv"
      if [[ -s "$work/$output.tsv" ]]; then
        [[ $(wc -l <"$work/$output.tsv") -eq 1 ]] || return 1
        return 0
      fi
      if (( SECONDS >= until_time )); then echo "Timed out: $output" >&2; return 1; fi
      sleep 5
    done
  }
  sql 0 root@addp_platform '' -e "ALTER SYSTEM SET LOG_ARCHIVE_DEST='LOCATION=file:///addp-drill/log';
    ALTER SYSTEM ARCHIVELOG"
  await_record "SELECT STATUS FROM oceanbase.CDB_OB_ARCHIVELOG WHERE TENANT_ID=$tenant AND STATUS<>'BEGINNING'" archive
  grep -Fxq DOING "$work/archive.tsv"
  stage=backup
  sql 0 root@addp_platform '' -e "ALTER SYSTEM SET DATA_BACKUP_DEST='file:///addp-drill/data';
    ALTER SYSTEM BACKUP DATABASE PLUS ARCHIVELOG"
  await_record "SELECT BACKUP_SET_ID,RESULT,PLUS_ARCHIVELOG FROM oceanbase.CDB_OB_BACKUP_JOB_HISTORY
    WHERE TENANT_ID=$tenant" backup-job
  IFS=$'\t' read -r set_id result plus <"$work/backup-job.tsv"
  [[ $set_id =~ ^[1-9][0-9]*$ && $result == 0 && $plus == ON ]] || exit 1
  await_record "SELECT MIN_RESTORE_SCN FROM oceanbase.CDB_OB_BACKUP_SET_FILES
    WHERE TENANT_ID=$tenant AND BACKUP_SET_ID=$set_id AND STATUS='SUCCESS' AND FILE_STATUS='AVAILABLE'" backup-scn
  scn=$(cat "$work/backup-scn.tsv")
  [[ $scn =~ ^[1-9][0-9]*$ ]] || exit 1
  runtime_sql 1 -e "INSERT INTO drill_marker VALUES (2,3,'source_only',303)"
  sql 0 root@addp_platform '' -e "ALTER SYSTEM NOARCHIVELOG"
  stage=restore
  sys_sql 0 -e "ALTER SYSTEM RESTORE addp_drill FROM 'file:///addp-drill/data' UNTIL SCN=$scn WITH 'pool_list=drill_pool'"
  await_record "SELECT RESTORE_TENANT_ID,BACKUP_TENANT_ID,RESTORE_SCN,STATUS FROM oceanbase.CDB_OB_RESTORE_HISTORY
    WHERE TENANT_ID=1 AND RESTORE_TENANT_NAME='addp_drill' AND BACKUP_TENANT_NAME='addp_platform'
    AND BACKUP_CLUSTER_NAME='addp_disposable'" restore-history
  IFS=$'\t' read -r target source_id point status <"$work/restore-history.tsv"
  [[ $target =~ ^[1-9][0-9]*$ && $target != "$tenant" && $source_id == "$tenant" && $point == "$scn" && $status == SUCCESS ]] || exit 1
  target_view="FROM oceanbase.DBA_OB_TENANTS WHERE TENANT_ID=$target AND TENANT_NAME='addp_drill' AND STATUS='NORMAL'"
  [[ $(sys_sql 0 -e "SELECT TENANT_ROLE $target_view") == STANDBY ]] || exit 1
  stage=activate-drill
  sys_sql 0 -e "ALTER SYSTEM ACTIVATE STANDBY TENANT addp_drill"
  await_record "SELECT TENANT_ID $target_view AND TENANT_ROLE='PRIMARY'" restored-primary
  [[ $(cat "$work/restored-primary.tsv") == "$target" ]] || exit 1
  stage=readback
  check_log_streams "$target" "$work/restored-log-streams.tsv"
  for node in 0 1 2; do
    sql "$node" root@addp_drill '' -D system -e "$iam" >"$work/restored-iam-$node.tsv"
    cmp "$work/source-iam.tsv" "$work/restored-iam-$node.tsv"
    sql "$node" root@addp_drill '' -e "$revision_sql" >"$work/restored-revisions-$node.tsv"
    cmp "$work/source-revisions.tsv" "$work/restored-revisions-$node.tsv"
  done
  # Read and write through the non-admin account restored from the source backup.
  sql 1 addp_runtime@addp_drill "$runtime_password" -D addp_platform -e \
    "SELECT payload FROM index_probe FORCE INDEX (uk_probe_ref) WHERE ref='before'" >"$work/restored-index.tsv"
  printf '101\n' | cmp - "$work/restored-index.tsv"
  if [[ $http_mode == all-owners ]]; then
    for layout in row column hybrid; do
      sql 1 addp_runtime@addp_drill "$runtime_password" -D addp_platform -e \
        "SHOW CREATE TABLE layout_$layout" >"$work/restored-$layout-ddl.txt"
      cmp "$work/$layout-ddl.txt" "$work/restored-$layout-ddl.txt"
      sql 2 addp_runtime@addp_drill "$runtime_password" -D addp_platform -e \
        "SELECT COUNT(*),SUM(amount) FROM layout_$layout" >"$work/restored-$layout.tsv"
      printf '4\t12.10\n' | cmp - "$work/restored-$layout.tsv"
      sql 2 addp_runtime@addp_drill "$runtime_password" -D addp_platform -e \
        "SELECT shard,id,amount FROM layout_$layout ORDER BY shard,id" >"$work/restored-$layout-rows.tsv"
      cmp "$work/source-$layout-rows.tsv" "$work/restored-$layout-rows.tsv"
    done
  fi
  probe='SELECT ref,payload FROM drill_marker ORDER BY ref'
  sql 1 addp_runtime@addp_drill "$runtime_password" -D addp_platform -e "$probe" >"$work/restored.tsv"
  printf 'before\t101\n' | cmp - "$work/restored.tsv"
  sql 1 addp_runtime@addp_drill "$runtime_password" -D addp_platform -e "INSERT INTO drill_marker VALUES (3,4,'target_only',404)"
  sql 2 addp_runtime@addp_drill "$runtime_password" -D addp_platform -e "$probe" >"$work/restored-write.tsv"
  printf 'before\t101\ntarget_only\t404\n' | cmp - "$work/restored-write.tsv"
  runtime_sql 2 -e "$probe" >"$work/source-after.tsv"
  printf 'before\t101\nsource_only\t303\n' | cmp - "$work/source-after.tsv"
fi

stage=failover
if [[ -n "$iam_fault_node" ]]; then
  old_node=$iam_fault_node
  new_node=$iam_new_node
else
  sys_sql 0 -e "$locations" >"$work/table-and-index-replicas-before-stop.tsv"
  read -r log_stream old_address < <(awk -F '\t' '$7=="LEADER" && $9=="uk_probe_ref" { print $4, $6; exit }' "$work/table-and-index-replicas-before-stop.tsv")
  [[ "$log_stream" =~ ^[0-9]+$ ]]
  for index in "${!addresses[@]}"; do
    if [[ "${addresses[index]}" == "$old_address" ]]; then old_node=$index; else survivor=$index; fi
  done
  # Keep a single client attached to the current global index leader. Its
  # transaction must still own both writes when this existing fault fires.
  stage=inflight-transaction
  query="SELECT SVR_IP FROM oceanbase.CDB_OB_LS_LOCATIONS WHERE TENANT_ID=$tenant AND LS_ID=$log_stream AND ROLE='LEADER'"
  mkfifo "$work/transaction.in"
  exec 9<>"$work/transaction.in"
  runtime_sql "$old_node" --unbuffered --skip-reconnect <"$work/transaction.in" 9>&- \
    >"$work/inflight.tsv" 2>"$work/inflight.err" &
  tx_pid=$!
  printf '%s\n' 'SET SESSION ob_trx_timeout=60000000;' 'START TRANSACTION;' \
    'UPDATE index_probe SET payload=303 WHERE shard=0 AND id=1;' \
    "INSERT INTO index_probe VALUES (1,2,'after',404);" \
    'SELECT ref,payload FROM index_probe FORCE INDEX (uk_probe_ref) ORDER BY ref;' >&9
  printf 'after\t404\nbefore\t303\n' >"$work/expected-inflight.tsv"
  wait_for_pending_write() {
    local deadline=$((SECONDS + 15))
    until cmp -s "$work/expected-inflight.tsv" "$work/inflight.tsv"; do
      if ! kill -0 "$tx_pid" 2>/dev/null || (( SECONDS >= deadline )); then
        echo "Lost the open writer before fault injection" >&2
        return 1
      fi
      sleep 0.1
    done
  }
  wait_for_pending_write
  printf 'before\t101\n' >"$work/expected-committed.tsv"
  runtime_sql "$survivor" -e 'SELECT ref,payload FROM index_probe FORCE INDEX (uk_probe_ref) ORDER BY ref' >"$work/inflight-peer.tsv"
  cmp "$work/expected-committed.tsv" "$work/inflight-peer.tsv"
  sys_sql "$survivor" -e "$query" >"$work/inflight-leader.txt"
  if [[ $(cat "$work/inflight-leader.txt") != "$old_address" ]]; then
    echo "Index leader changed before injection" >&2
    exit 1
  fi
  printf '%s\n' "SELECT 'pending',payload FROM index_probe WHERE shard=1 AND id=2;" >&9
  printf 'pending\t404\n' >>"$work/expected-inflight.tsv"
  wait_for_pending_write
  kill -0 "$tx_pid" || exit 1
  stamp_inflight() {
    python3 -c 'import sys,time; print(sys.argv[1], time.monotonic_ns(), sep="\t")' "$1" >>"$work/inflight-timing.tsv"
  }
  stamp_inflight stop
  docker stop --time 1 "${nodes[old_node]}" >"$work/stopped-node.txt"
  [[ $(docker inspect --format '{{.State.Running}}' "${nodes[old_node]}") == false ]] || exit 1
  stamp_inflight stopped
  exec 9>&-
  if wait "$tx_pid"; then
    echo "Writer exited normally instead of being interrupted" >&2
    exit 1
  else
    echo "$?" >"$work/inflight-client-exit.txt"
  fi
  tx_pid=
  stage=failover
  deadline=$((SECONDS + 120))
  while true; do
    new_address=$(sys_sql "$survivor" -e "SET SESSION ob_query_timeout=5000000; $query" 2>>"$work/election-query-errors.log" || true)
    if [[ "$new_address" != "$old_address" ]]; then
      for index in "${!addresses[@]}"; do
        if [[ "${addresses[index]}" == "$new_address" ]]; then new_node=$index; fi
      done
      [[ -z "${new_node:-}" ]] || break
    fi
    if (( SECONDS >= deadline )); then echo "No new leader for tenant log stream $log_stream" >&2; exit 1; fi
    sleep 2
  done
  printf 'tenant_id=%s\nindex_ls_id=%s\nbefore=%s\nafter=%s\n' "$tenant" "$log_stream" "$old_address" "$new_address" >"$work/election.txt"
fi
for index in "${!addresses[@]}"; do
  if [[ "$index" != "$new_node" && "$index" != "$old_node" ]]; then reader=$index; fi
done
if [[ -z "$iam_fault_node" ]]; then
  stage=inflight-recovery
  stamp_inflight elected
  runtime_sql "$new_node" -e 'SELECT ref,payload FROM index_probe FORCE INDEX (PRIMARY) ORDER BY ref' >"$work/recovered-primary.tsv"
  runtime_sql "$reader" -e 'SELECT ref,payload FROM index_probe FORCE INDEX (uk_probe_ref) ORDER BY ref' >"$work/recovered-global.tsv"
  cmp "$work/expected-committed.tsv" "$work/recovered-primary.tsv"
  cmp "$work/expected-committed.tsv" "$work/recovered-global.tsv"
  stamp_inflight read
  # Same partition and global index, but neither key was touched by the
  # failed transaction. Use the ordinary session budget for this control.
  stage=inflight-independent-write
  runtime_sql "$new_node" -e "SELECT @@session.ob_trx_timeout, @@session.ob_query_timeout, @@session.ob_trx_lock_timeout, @@session.ob_read_consistency;
    INSERT INTO index_probe VALUES (1,3,'control',505)" >"$work/inflight-defaults.tsv"
  stamp_inflight control
  runtime_sql "$reader" -e 'SELECT ref,payload FROM index_probe FORCE INDEX (uk_probe_ref) ORDER BY ref' >"$work/control.tsv"
  printf 'before\t101\ncontrol\t505\n' | cmp - "$work/control.tsv"
  stamp_inflight confirmed
  # Strong reads can recover before the dead writer’s 60s transaction releases
  # both keys. Observe one INSERT on a disposable connection without replay.
  stage=inflight-key-reuse
  runtime_sql "$new_node" -e "SET SESSION ob_trx_timeout=90000000, ob_query_timeout=90000000, ob_trx_lock_timeout=90000000;
    SELECT @@session.ob_trx_timeout, @@session.ob_query_timeout, @@session.ob_trx_lock_timeout;
    INSERT INTO index_probe VALUES (1,2,'after',202)" >"$work/inflight-write.tsv"
  stamp_inflight written
  printf '90000000\t90000000\t90000000\n' | cmp - "$work/inflight-write.tsv"
else
  runtime_sql "$new_node" -e "INSERT INTO index_probe VALUES (1,2,'after',202)"
fi
runtime_sql "$reader" -e 'SELECT ref,payload FROM index_probe FORCE INDEX (uk_probe_ref) ORDER BY ref' >"$work/after.tsv"
printf 'after\t202\nbefore\t101\n' >"$work/expected-after.tsv"
if [[ -z "$iam_fault_node" ]]; then printf 'control\t505\n' >>"$work/expected-after.tsv"; fi
cmp "$work/expected-after.tsv" "$work/after.tsv"
if runtime_sql "$reader" -e "INSERT INTO index_probe VALUES (2,3,'after',303)" >"$work/duplicate-after.txt" 2>&1; then exit 1; fi
grep -Eq 'ERROR 1062 .*uk_probe_ref' "$work/duplicate-after.txt"
check_layouts "$reader" elected
stage=complete
