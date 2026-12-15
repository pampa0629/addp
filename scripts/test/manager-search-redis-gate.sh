#!/usr/bin/env bash
# Run the Manager gate against disposable copies of the platform cache.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
owner=$(python3 -c 'import uuid; print(uuid.uuid4().hex)')
project="addp-manager-search-$owner"
export MANAGER_PG_TEST_OWNER="$owner" MANAGER_PG_TEST_IMAGE="addp-manager-unused:$owner"
export MANAGER_SEARCH_REDIS_PASSWORD REDIS_PASSWORD
REDIS_PASSWORD=$(openssl rand -hex 32)
MANAGER_SEARCH_REDIS_PASSWORD=$(openssl rand -hex 32)
overlay=()
compose() {
  docker compose --env-file /dev/null -p "$project" -f "$root/scripts/test/docker-compose.manager-postgres-t2.yml" ${overlay[@]+"${overlay[@]}"} "$@"
}
cleanup() {
  local result=$?
  trap - EXIT
  compose down --volumes --timeout 3 >/dev/null || result=1
  for kind in container volume network; do
    if [[ -n "$(docker "$kind" ls -q --filter "label=com.docker.compose.project=$project")" ]]; then result=1; fi
  done
  exit "$result"
}
trap cleanup EXIT
export REDIS_HOST=127.0.0.1
search_cli() {
  compose exec -T redis sh -ec 'REDISCLI_AUTH="$MANAGER_SEARCH_REDIS_PASSWORD" exec "$0" --user manager_search --raw "$@"' "$cli" "$@"
}
platform_cli() {
  compose exec -T redis sh -ec 'REDISCLI_AUTH="$REDIS_PASSWORD" exec "$0" -e --raw "$@"' "$cli" "$@"
}
for provider in valkey redis; do
  overlay=()
  if [[ $provider == valkey ]]; then
    overlay=(-f "$root/scripts/infra/valkey-platform.yml")
  fi
  cli="$provider-cli"
  compose up -d --wait --wait-timeout 60 redis
  mapping=$(compose port redis 6379)
  export REDIS_PORT="${mapping##*:}"
  [[ "$(platform_cli SET meta:scan:lock:probe owner EX 600)" == OK ]]
  [[ "$(search_cli SET manager:search:probe numeric EX 300)" == OK ]]
  [[ "$(search_cli GET manager:search:probe)" == numeric ]]
  for denied in 'GET meta:scan:lock:probe' 'SAVE' 'BGSAVE' 'CONFIG GET save'; do
    read -ra args <<< "$denied"
    [[ "$(search_cli "${args[@]}")" == NOPERM* ]] || { echo "Search cache accepted disallowed operation: ${args[0]}" >&2; exit 1; }
  done
  [[ "$(compose exec -T redis "$cli" --raw GET manager:search:probe)" == NOAUTH* ]]
  [[ "$(compose exec -T redis sh -ec 'REDISCLI_AUTH="$REDIS_PASSWORD" exec "$1" --raw GET manager:search:probe' sh "$cli")" == NOPERM* ]]
  for phase in write restore; do
    (cd "$root/manager/backend" && ADDP_SEARCH_CACHE_PHASE=$phase GOWORK=off go test ./internal/service -run '^TestSharedSearchCheckpoint$' -count=1 -v) |
      awk '{print} /^--- PASS: TestSharedSearchCheckpoint /{ok=1} END{exit !ok}'
    if [[ $phase == write ]]; then
      [[ "$(platform_cli SAVE)" == OK ]]
      compose restart redis >/dev/null
      compose up -d --wait --wait-timeout 60 redis >/dev/null
      [[ "$(platform_cli GET meta:scan:lock:probe)" == owner ]]
      [[ "$(search_cli GET manager:search:probe)" == numeric ]]
      mapping=$(compose port redis 6379)
      export REDIS_PORT="${mapping##*:}"
    fi
  done
  echo "Manager shared $provider: ACL, persistence, five-minute deadline and restart invalidation verified"
  if [[ $provider == valkey ]]; then compose down --volumes --timeout 3; fi
done
"$@"
