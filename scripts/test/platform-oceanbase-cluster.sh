#!/usr/bin/env bash
# Exercise platform-database prerequisites in an isolated OceanBase cluster.
set -euo pipefail
umask 077

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/addp-oceanbase-platform.XXXXXXXX")
echo "OceanBase evidence: $work"
name="addp-ob-platform-${work##*.}"
label="org.addp.oceanbase-platform=$name"
image=$(docker compose --env-file /dev/null -f "$root/scripts/test/docker-compose.local-macos-ci.yml" config --images oceanbase)
observer_home=/root/platform-ob
nodes=()
addresses=()
network=
stage=image
root_password=$(openssl rand -hex 20)
runtime_password=$(openssl rand -hex 20)

cleanup() {
  local result=$? node index cleanup_status=passed
  trap - EXIT
  for index in "${!nodes[@]}"; do
    node=${nodes[index]}
    if [[ $(docker inspect --format '{{.State.Running}}' "$node") == true ]]; then
      docker exec "$node" bash -c 'for f in "$1"/log/{observer,election}.log "$1"/log_obshell/obshell.log; do
        if [[ -f "$f" ]]; then printf "\n%s\n" "$f"; tail -60 "$f"; fi
      done' _ "$observer_home" >"$work/node-$index.log" 2>&1 || true
    fi
    docker rm -fv "$node" >/dev/null || cleanup_status=failed
  done
  if [[ -n "$network" ]]; then docker network rm "$network" >/dev/null || cleanup_status=failed; fi
  docker ps -aq --filter "label=$label" >"$work/remaining-containers.txt" || cleanup_status=failed
  docker volume ls -q --filter "label=$label" >"$work/remaining-volumes.txt" || cleanup_status=failed
  docker network ls -q --filter "label=$label" >"$work/remaining-networks.txt" || cleanup_status=failed
  if [[ -s "$work/remaining-containers.txt" || -s "$work/remaining-volumes.txt" || -s "$work/remaining-networks.txt" ]]; then
    cleanup_status=failed
  fi
  printf 'image=%s\nstage=%s\nexit=%s\ncleanup=%s\n' "$image" "$stage" "$result" "$cleanup_status" | tee "$work/summary.txt"
  [[ "$cleanup_status" == passed ]] || exit 1
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
[[ "$image" =~ ^oceanbase/oceanbase-ce:4[.]4[.]2-lts@sha256:[0-9a-f]{64}$ ]]
if ! docker image inspect "$image" >/dev/null 2>&1; then docker pull "$image"; fi

stage=bootstrap
network=$(docker network create --internal --label "$label" "$name")
for zone in 1 2 3; do
  node=$(docker run --pull never --detach --label "$label" --name "$name-$zone" --network "$network" \
    --entrypoint /bin/bash "$image" -c 'exec sleep infinity')
  nodes+=("$node")
  address=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$node")
  addresses+=("$address")
  docker exec "$node" bash -ec 'mkdir "$1"; cp -al /root/demo/{bin,admin,lib} "$1/"; cd "$1";
    ./bin/obshell agent start --ip "$2" -P 2886' _ "$observer_home" "$address" >"$work/agent-$zone.log" 2>&1
done
for zone in 1 2 3; do
  docker exec "${nodes[zone-1]}" "$observer_home/bin/obshell" cluster join -s "${addresses[0]}:2886" -z "addpz$zone" \
    -p 2881 -P 2882 -o 'memory_limit=12G,system_memory=2G,log_disk_size=10G,datafile_size=8G,cpu_count=4,production_mode=false,syslog_level=WARN,enable_syslog_recycle=true,max_syslog_file_count=4' \
    >"$work/join-$zone.log" 2>&1
done
docker exec "${nodes[0]}" "$observer_home/bin/obshell" cluster init -n addp_disposable --rp "$root_password" >"$work/init.log" 2>&1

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
sys_sql 0 -e "SELECT LS_ID,ZONE,SVR_IP,ROLE,PAXOS_REPLICA_NUMBER,REPLICA_TYPE FROM oceanbase.CDB_OB_LS_LOCATIONS
  WHERE TENANT_ID=$tenant ORDER BY LS_ID,ZONE" >"$work/log-stream-replicas.tsv"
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
' "$work/servers.tsv" "$work/log-stream-replicas.tsv"

stage=index
runtime_sql 0 -e "INSERT INTO index_probe VALUES (0,1,'before',101)"
runtime_sql 1 -e "EXPLAIN SELECT payload FROM index_probe FORCE INDEX (uk_probe_ref) WHERE ref='before'" >"$work/index-plan.txt"
grep -Eq 'TABLE (GET|RANGE SCAN|FULL SCAN).*uk_probe_ref' "$work/index-plan.txt"
runtime_sql 1 -e "SELECT payload FROM index_probe FORCE INDEX (uk_probe_ref) WHERE ref='before'" | tee "$work/before.txt"
grep -qx '101' "$work/before.txt"
if runtime_sql 2 -e "INSERT INTO index_probe VALUES (1,2,'before',102)" >"$work/duplicate-before.txt" 2>&1; then exit 1; fi
grep -Eq 'ERROR 1062 .*uk_probe_ref' "$work/duplicate-before.txt"

stage=failover
read -r log_stream old_address < <(awk -F '\t' '$7=="LEADER" && $9=="uk_probe_ref" { print $4, $6; exit }' "$work/table-and-index-replicas.tsv")
[[ "$log_stream" =~ ^[0-9]+$ ]]
for index in "${!addresses[@]}"; do
  if [[ "${addresses[index]}" == "$old_address" ]]; then old_node=$index; else survivor=$index; fi
done
docker stop --time 1 "${nodes[old_node]}" >"$work/stopped-node.txt"
[[ $(docker inspect --format '{{.State.Running}}' "${nodes[old_node]}") == false ]]
query="SELECT SVR_IP FROM oceanbase.CDB_OB_LS_LOCATIONS WHERE TENANT_ID=$tenant AND LS_ID=$log_stream AND ROLE='LEADER'"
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
for index in "${!addresses[@]}"; do
  if [[ "$index" != "$new_node" && "$index" != "$old_node" ]]; then reader=$index; fi
done
runtime_sql "$new_node" -e "INSERT INTO index_probe VALUES (1,2,'after',202)"
runtime_sql "$reader" -e 'SELECT ref,payload FROM index_probe FORCE INDEX (uk_probe_ref) ORDER BY ref' >"$work/after.tsv"
printf 'after\t202\nbefore\t101\n' >"$work/expected-after.tsv"
cmp "$work/expected-after.tsv" "$work/after.tsv"
if runtime_sql "$reader" -e "INSERT INTO index_probe VALUES (2,3,'after',303)" >"$work/duplicate-after.txt" 2>&1; then exit 1; fi
grep -Eq 'ERROR 1062 .*uk_probe_ref' "$work/duplicate-after.txt"
stage=complete
