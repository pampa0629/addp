#!/usr/bin/env bash
# Shared lifecycle for Redis Business, observation and core safety gates; never uses existing services.
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
export ADDP_REDIS_T2_PROJECT="addp-redis-t2-${PPID}-$$"
export BUSINESS_REDIS_ADMIN_PASSWORD="$(python3 -c 'import secrets;print(secrets.token_urlsafe(24))')"
export BUSINESS_REDIS_READER_PASSWORD="$(python3 -c 'import secrets;print(secrets.token_urlsafe(24))')"
redis_source=ecr
redis_services=(redis-infra)
redis_pin=7.2.13@sha256:37aa82f9fdff30517603b2e2c5376b34b106d353c2b508262260d3bb0d2c21ba

compose() {
    local args=(--profile redis-core-source --profile redis-observation --profile redis-cutover --profile valkey-core
                -p "$ADDP_REDIS_T2_PROJECT" -f "$ROOT_DIR/scripts/test/docker-compose.redis-t2.yml")
    if [[ "$redis_source" == hub ]]; then
        {
            printf 'services:\n'
            local service
            for service in "${redis_services[@]}"; do
                printf '  %s:\n    image: docker.io/library/redis:%s\n' "$service" "$redis_pin"
            done
        } | docker compose "${args[@]}" -f - "$@"
    else
        docker compose "${args[@]}" "$@"
    fi
}

verify_redis_images() {
    local service image
    for service in "${redis_services[@]}"; do
        image=$(compose config --images "$service") || return $?
        if [[ "$image" != "$1/redis:$redis_pin" ]]; then
            echo "$service source or digest mismatch" >&2
            return 1
        fi
    done
}

use_redis_hub() {
    verify_redis_images public.ecr.aws/docker/library || return $?
    redis_source=hub
    verify_redis_images docker.io/library || return $?
    printf 'Redis fixture uses docker.io/library/redis:%s for %s\n' "$redis_pin" "${redis_services[*]}" >&2
}

if [[ "${1:-}" == --prepare-core-images ]]; then
    source "$ROOT_DIR/scripts/test/t2-pull-image.sh"
    prepared_source=ecr
    t2_pull_image redis-cutover >&2
    t2_pull_image valkey >&2
    if [[ "${2:-}" != --cutover-only ]]; then
        t2_pull_image redis-infra use_redis_hub >&2
        prepared_source=$redis_source
        redis_source=ecr
        t2_pull_image redis-core-source >&2
    fi
    printf '%s\n' "$prepared_source"
    exit 0
fi

up() {
    if [[ "${ADDP_REDIS_CORE_IMAGES_READY:-0}" == 1 ]]; then
        compose up --pull never "$@"
    else
        compose up "$@"
    fi
}

cleanup() {
    local status=$?
    trap - EXIT INT TERM
    set +e
    compose down --volumes --remove-orphans >/dev/null 2>&1 || status=1
    local containers volumes networks
    containers=$(docker ps -a --filter "label=com.docker.compose.project=$ADDP_REDIS_T2_PROJECT" --format '{{.ID}}') || status=1
    volumes=$(docker volume ls --filter "label=com.docker.compose.project=$ADDP_REDIS_T2_PROJECT" --format '{{.Name}}') || status=1
    networks=$(docker network ls --filter "label=com.docker.compose.project=$ADDP_REDIS_T2_PROJECT" --format '{{.ID}}') || status=1
    if [ -n "$containers$volumes$networks" ]; then
        echo "Redis T2 cleanup left owned resources" >&2
        status=1
    fi
    if [ "$status" = 0 ]; then echo "Redis disposable containers, networks and volumes: zero residue"; fi
    exit "$status"
}
trap cleanup EXIT INT TERM
if [[ "${1:-}" == --valkey || "${ADDP_REDIS_CORE_T2:-0}" == 1 ]]; then
  DEVELOP_ADMISSION_REDIS_PASSWORD=$(openssl rand -hex 32)
  export DEVELOP_ADMISSION_REDIS_PASSWORD
fi
if [[ "${1:-}" == --cutover ]]; then
  shift
  up -d --wait --wait-timeout 120 redis-cutover valkey
  export ADDP_REDIS_CUTOVER_SOURCE_ID="$(compose ps -q redis-cutover)"
  export ADDP_REDIS_CUTOVER_TARGET_ID="$(compose ps -q valkey)"
  export ADDP_REDIS_CUTOVER_SOURCE_ENDPOINT="$(compose port redis-cutover 6379)"
  export ADDP_REDIS_CUTOVER_TARGET_ENDPOINT="$(compose port valkey 6379)"
  export ADDP_REDIS_CORE_PASSWORD="$BUSINESS_REDIS_ADMIN_PASSWORD"
elif [[ "${1:-}" == --valkey ]]; then
  shift
  up -d --wait --wait-timeout 120 valkey
  compose exec -T valkey sh -ec 'REDISCLI_AUTH="$REDIS_PASSWORD" valkey-cli --raw info server' | tr -d '\r' | grep -Fx 'valkey_version:8.1.9'
  export ADDP_REDIS_CORE_ENDPOINT="$(compose port valkey 6379)"
  export ADDP_REDIS_CORE_PASSWORD="$BUSINESS_REDIS_ADMIN_PASSWORD"
elif [[ "${ADDP_REDIS_CORE_T2:-0}" == 1 ]]; then
  if [[ "${ADDP_REDIS_CORE_IMAGES_READY:-0}" == 1 ]]; then
    case "${ADDP_REDIS_INFRA_PREPARED_SOURCE:?missing prepared Redis source}" in
      ecr) ;;
      hub) use_redis_hub ;;
      *) echo "Invalid prepared Redis source" >&2; exit 1 ;;
    esac
  fi
  up -d --wait --wait-timeout 120 redis-infra
  redis_source=ecr
  export ADDP_REDIS_CORE_ENDPOINT="$(compose port redis-infra 6379)"
  export ADDP_REDIS_CORE_PASSWORD="$BUSINESS_REDIS_ADMIN_PASSWORD"
else
  if [[ "${ADDP_REDIS_OBSERVATION_T2:-0}" == 1 ]]; then
    # redis-infra uses the same pinned image as redis. Prepare each digest once.
    source "$ROOT_DIR/scripts/test/t2-pull-image.sh"
    redis_services=(redis redis-infra)
    t2_pull_image redis use_redis_hub
    compose pull --policy missing valkey
    compose up --pull never -d --wait --wait-timeout 120 redis redis-infra valkey
  else
    source "$ROOT_DIR/scripts/test/t2-pull-image.sh"
    redis_services=(redis)
    t2_pull_image redis use_redis_hub
    compose up --pull never -d --wait --wait-timeout 120 redis
  fi
  compose exec -T redis sh /addp/redis/init.sh
  compose exec -T redis sh /addp/redis/init.sh
  export ADDP_REDIS_T2_ENDPOINT="$(compose port redis 6379)"
fi
if [[ "${ADDP_REDIS_CORE_SOURCE_T2:-0}" == 1 ]]; then
  up -d redis-core-source
  ADDP_REDIS_CORE_SOURCE_ID=$(compose ps -q redis-core-source)
  export ADDP_REDIS_CORE_SOURCE_ID
  (cd "$ROOT_DIR" && python3 -m scripts.test.redis-core-http-online_test --real-source-pg)
fi
"$@"
