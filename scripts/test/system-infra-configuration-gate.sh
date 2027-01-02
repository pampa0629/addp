#!/usr/bin/env bash
# ADDP_T2_OWNED_SERVICES=postgres,redis
# ADDP_T2_COMPOSE_FILE=scripts/test/docker-compose.system-infra-configuration-t2.yml
# ADDP_T2_INPUT_FILES=docker-compose.infra.yml docker-compose.yml scripts/infra/valkey-platform.yml scripts/infra/infra-postgresql.conf scripts/infra/redis-authentication.sh system/backend/internal/infraconfig/ system/backend/internal/api/infra_configuration.go system/backend/internal/api/infra_configuration_routes.go system/backend/internal/api/infra_configuration_test.go system/backend/internal/iam/audit_writer.go system/backend/internal/config/config.go
# Own a disposable Compose project for cluster-wide changes.
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
if [[ $# == 0 ]]; then
    work=$(mktemp -d "${TMPDIR:-/tmp}/addp-infra-configuration-cutover.XXXXXX")
    trap 'rm -rf -- "$work"' EXIT
    export ADDP_INFRA_GATE_SETTINGS_PATH="$work/cache-settings.json"
    bash "$0" redis
    bash "$0" valkey
    exit 0
fi
: "${ADDP_INFRA_GATE_SETTINGS_PATH:?isolated configuration handoff required}"
PROJECT="addp-infra-config-t2-$(python3 -c 'import uuid; print(uuid.uuid4().hex)')"
export ADDP_INFRA_GATE_PASSWORD="$(python3 -c 'import secrets; print(secrets.token_hex(24))')"
export ADDP_INFRA_GATE_MANAGER_PASSWORD="$(python3 -c 'import secrets; print(secrets.token_hex(24))')"
export ADDP_INFRA_CACHE_PROVIDER="$1"
model=(-f "$ROOT_DIR/scripts/test/docker-compose.system-infra-configuration-t2.yml")
case "$ADDP_INFRA_CACHE_PROVIDER" in
    redis) expected_version=redis_version:7.4.12 ;;
    valkey) model+=(-f "$ROOT_DIR/scripts/infra/valkey-platform.yml"); expected_version=valkey_version:8.1.9 ;;
    *) echo "Unsupported cache provider for infrastructure configuration" >&2; exit 2 ;;
esac
printf 'Infra configuration T2 cache provider: %s\n' "$ADDP_INFRA_CACHE_PROVIDER"
compose() {
    docker compose --env-file /dev/null -p "$PROJECT" "${model[@]}" "$@"
}
cleanup() {
    local status=$?
    trap - EXIT INT TERM
    set +e
    compose down --volumes --remove-orphans || status=1
    local containers volumes networks
    containers=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT") || status=1
    volumes=$(docker volume ls -q --filter "label=com.docker.compose.project=$PROJECT") || status=1
    networks=$(docker network ls -q --filter "label=com.docker.compose.project=$PROJECT") || status=1
    if [ -n "$containers$volumes$networks" ]; then
        echo "Infra configuration T2 cleanup left owned resources" >&2
        status=1
    fi
    if [ "$status" -eq 0 ]; then
        printf 'Infra configuration T2 %s cleanup: zero owned containers, volumes and networks\n' "$ADDP_INFRA_CACHE_PROVIDER"
    fi
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
compose up -d --wait --wait-timeout 100
compose exec -T redis sh -ec 'REDISCLI_AUTH="$REDIS_PASSWORD" exec redis-cli --raw INFO server' |
    tr -d '\r' | grep -Fx "$expected_version"
cache_identity() {
    docker inspect --format '{{.Id}} {{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "$(compose ps -q redis)"
}
read -r before_id before_volume <<< "$(cache_identity)"
expected_volume="$PROJECT"_redis_config_data
if [[ "$ADDP_INFRA_CACHE_PROVIDER" == valkey ]]; then expected_volume="$PROJECT"_valkey_data; fi
[[ "$before_volume" == "$expected_volume" ]]
compose exec -T postgres psql -X -v ON_ERROR_STOP=1 -U infra_test -d addp_test <<SQL
CREATE ROLE addp_infra_config LOGIN PASSWORD '$ADDP_INFRA_GATE_MANAGER_PASSWORD';
GRANT ALTER SYSTEM ON PARAMETER work_mem, maintenance_work_mem, log_min_duration_statement, log_lock_waits TO addp_infra_config;
GRANT EXECUTE ON FUNCTION pg_catalog.pg_reload_conf() TO addp_infra_config;
SQL
run_case() {
    local phase=$1 package=${2:-./internal/infraconfig} test=${3:-TestInfraConfigurationNative}
    local pg_endpoint redis_endpoint result
    pg_endpoint=$(compose port postgres 5432)
    redis_endpoint=$(compose port redis 6379)
    cd "$ROOT_DIR/system/backend"
    result=$(ADDP_INFRA_CONFIGURATION_INTEGRATION=1 ADDP_INFRA_GATE_PHASE="$phase" \
        ADDP_INFRA_GATE_PG_PORT="${pg_endpoint##*:}" ADDP_INFRA_GATE_REDIS_PORT="${redis_endpoint##*:}" \
        GOWORK=off go test "$package" -run "^$test$" -count=1 -v 2>&1) \
        || { printf '%s\n' "$result" >&2; return 1; }
    printf '%s\n' "$result"
    grep -Fq -- "--- PASS: $test " <<< "$result"
}
if [[ "$ADDP_INFRA_CACHE_PROVIDER" == redis ]]; then
    run_case apply
else
    run_case apply-database
    run_case audit-import ./internal/api TestInfraConfigurationAudit
fi
compose exec -T --user root redis chmod 0555 /data
# Verify the injection as the cache user before interpreting CONFIG REWRITE.
compose exec -T redis sh -ec 'test "$(id -u)" -ne 0 && test -r /data/infra-redis.conf && test ! -w /data' || {
    echo "Infra configuration T2 $ADDP_INFRA_CACHE_PROVIDER: read-only /data fault not established" >&2
    exit 1
}
run_case persistence-failure
compose exec -T --user root redis chmod 0755 /data
compose up -d --wait --wait-timeout 100 --force-recreate
read -r after_id after_volume <<< "$(cache_identity)"
[[ "$after_id" != "$before_id" && "$after_volume" == "$before_volume" ]]
printf 'Infra configuration T2 %s: cache container recreated with the original volume %s\n' "$ADDP_INFRA_CACHE_PROVIDER" "$after_volume"
if [[ "$ADDP_INFRA_CACHE_PROVIDER" == redis ]]; then
    run_case restart
    run_case audit-export ./internal/api TestInfraConfigurationAudit
else
    run_case restart-database
    run_case read-import ./internal/api TestInfraConfigurationAudit
    run_case audit-database ./internal/api TestInfraConfigurationAudit
fi
