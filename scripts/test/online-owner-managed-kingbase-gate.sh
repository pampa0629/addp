#!/usr/bin/env bash
# Owner-managed Linux lifecycle for the licensed KingbaseES cross-module T4 gate.
# ADDP_ONLINE_SUITES=kingbase-consumer-flow
# ADDP_ONLINE_RUNNER=owner-managed-linux-x86_64

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "${SCRIPT_DIR}/../.." && pwd -P)
source "$ROOT_DIR/scripts/utils/node-runtime.sh"
ONLINE_SUITE=kingbase-consumer-flow
MODE=run
# shellcheck source=../lib/kingbase-official-media.sh
source "$ROOT_DIR/scripts/lib/kingbase-official-media.sh"

fail() {
  echo "Owner-managed KingbaseES Online gate failed: $*" >&2
  exit 1
}

case "${1:-}" in
  "") ;;
  --check-only) MODE=check-only ;;
  *) fail "usage: bash scripts/test/online-owner-managed-kingbase-gate.sh [--check-only]" ;;
esac
[ "$#" -le 1 ] || fail "only one option is supported"

resolve_path() {
  python3 - "$1" <<'PY'
import os
import sys
print(os.path.realpath(sys.argv[1]))
PY
}

require_external_path() {
  local label=$1
  local path=$2
  case "$path" in
    "$ROOT_DIR"|"$ROOT_DIR"/*) fail "$label must be outside the repository" ;;
  esac
}

[ "${GITHUB_ACTIONS:-}" = "true" ] || fail "GITHUB_ACTIONS must be true"
[ "${RUNNER_OS:-}" = "Linux" ] || fail "RUNNER_OS must be Linux"
[ "$(uname -s)" = "Linux" ] && [ "$(uname -m)" = "x86_64" ] || fail "KingbaseES Online requires Linux x86_64"
[ "${ADDP_ONLINE_OWNER_MANAGED:-}" = "1" ] || fail "ADDP_ONLINE_OWNER_MANAGED must be exactly 1"
[ "${ADDP_ONLINE_HOST:-}" = "1" ] || fail "ADDP_ONLINE_HOST must be exactly 1"
[ "${ONLINE_SUITE_INPUT:-$ONLINE_SUITE}" = "$ONLINE_SUITE" ] || fail "this lifecycle only owns $ONLINE_SUITE"
[ ! -e "$ROOT_DIR/.env" ] || fail "owner-managed Online forbids a repository root .env"
[ -z "$(git -C "$ROOT_DIR" status --porcelain)" ] || fail "owner-managed Online requires a clean checkout"

[ ! -L "${ADDP_ONLINE_SECRET_DIR:-}" ] || fail "linked secret directory"
for variable in ADDP_ONLINE_ARTIFACT_DIR ADDP_ONLINE_SECRET_DIR; do
  [ -n "${!variable:-}" ] || fail "$variable is required"
  case "${!variable}" in
    /*) ;;
    *) fail "$variable must be absolute" ;;
  esac
  resolved=$(resolve_path "${!variable}") || fail "cannot resolve $variable"
  printf -v "$variable" '%s' "$resolved"
  export "$variable"
  require_external_path "$variable" "$resolved"
done
[ "$ADDP_ONLINE_ARTIFACT_DIR" != "$ADDP_ONLINE_SECRET_DIR" ] || fail "artifact and secret directories must be different"

readonly ADDP_ONLINE_ARTIFACT_DIR ADDP_ONLINE_SECRET_DIR RUNNER_TEMP
private_state() {
  python3 -I "$SCRIPT_DIR/online-private.py" "$@"
}
private_state check
if [ -n "${ADDP_KINGBASE_GATE_ENV_FILE:-}" ]; then
  private_state file "$ROOT_DIR" "$ADDP_ONLINE_ARTIFACT_DIR" "$ADDP_KINGBASE_GATE_ENV_FILE"
fi
kingbase_load_owner_environment "$ROOT_DIR"
kingbase_validate_license_input "$ROOT_DIR"
for command in bash curl docker git go make node npm python3; do
  command -v "$command" >/dev/null 2>&1 || fail "missing required command: $command"
done
docker compose version >/dev/null 2>&1 || fail "docker compose is required"
[ -f "$ROOT_DIR/scripts/infra/Dockerfile.postgres" ] || fail "missing repository Infra PostgreSQL Dockerfile"

for container in addp-postgres addp-redis addp-minio addp-meilisearch addp-redpanda addp-kingbase-online-disposable; do
  docker container inspect "$container" >/dev/null 2>&1 && fail "refusing to reuse existing container: $container"
done
docker image inspect "$KINGBASE_OFFICIAL_IMAGE" >/dev/null 2>&1 && fail "refusing to reuse existing image: $KINGBASE_OFFICIAL_IMAGE"

mkdir -p "$ADDP_ONLINE_ARTIFACT_DIR"
READINESS="$ADDP_ONLINE_ARTIFACT_DIR/readiness.txt"
SUMMARY="$ADDP_ONLINE_ARTIFACT_DIR/summary.txt"
GATE_LOG="$ADDP_ONLINE_ARTIFACT_DIR/online-gate.log"
{
  printf 'schema_version=addp.online-host-readiness/v1\n'
  printf 'suite=%s\n' "$ONLINE_SUITE"
  printf 'runner=owner-managed-linux-x86_64\n'
  printf 'database=addp_online\n'
  printf 'media_sha256=%s\n' "$KINGBASE_OFFICIAL_MEDIA_SHA256"
  printf 'license_sha256=%s\n' "$ADDP_KINGBASE_LICENSE_SHA256"
  printf 'result=passed\n'
  printf 'repository_clean=true\n'
  printf 'artifact_dir_external=true\n'
  printf 'secret_dir_external=true\n'
  printf 'lifecycle=not-started\n'
} > "$READINESS"

if [ "$MODE" = "check-only" ]; then
  echo "Owner-managed KingbaseES Online readiness check passed"
  exit 0
fi

: > "$GATE_LOG"
private_identity=
infra_owned=0
application_owned=0
fixture_owned=0

run_infra_logged() {
  "$@" 2>&1 | tee -a "$GATE_LOG"
}

# Fixture, installation and test commands never provision service identities.
run_logged() (
  addp_clear_node_service_credentials || exit 1
  "$@" 2>&1 | tee -a "$GATE_LOG"
)

run_daemon_launcher_logged() {
  local previous_size command_status=0
  previous_size=$(wc -c < "$GATE_LOG")
  "$@" >> "$GATE_LOG" 2>&1 || command_status=$?
  tail -c "+$((previous_size + 1))" "$GATE_LOG"
  return "$command_status"
}

finish() {
  local status=$?
  local cleanup=passed
  trap - EXIT INT TERM
  set +e
  if [ "$application_owned" -eq 1 ]; then
    run_logged bash scripts/dev/stop.sh || cleanup=failed
  fi
  if [ "$fixture_owned" -eq 1 ]; then
    run_logged bash business/scripts/online-kingbase-consumer-fixture.sh stop || cleanup=failed
  fi
  if [ "$infra_owned" -eq 1 ]; then
    run_infra_logged bash scripts/infra/down.sh --volumes --force || cleanup=failed
  fi
  if [ -n "$private_identity" ]; then
    private_state cleanup "$private_identity" || cleanup=failed
  fi
  if [ "$cleanup" != passed ]; then
    status=1
  fi
  if [ "$status" -eq 0 ]; then result=passed; else result=failed; fi
  {
    printf 'schema_version=addp.online-host-gate/v1\n'
    printf 'suite=%s\n' "$ONLINE_SUITE"
    printf 'runner=owner-managed-linux-x86_64\n'
    printf 'database=addp_online\n'
    printf 'media_sha256=%s\n' "$KINGBASE_OFFICIAL_MEDIA_SHA256"
    printf 'license_sha256=%s\n' "$ADDP_KINGBASE_LICENSE_SHA256"
    printf 'result=%s\n' "$result"
    printf 'cleanup=%s\n' "$cleanup"
  } > "$SUMMARY"
  exit "$status"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

cd "$ROOT_DIR"
set -a
# shellcheck disable=SC1091
source "$ROOT_DIR/.env.example"
set +a
export ADDP_ONLINE_HOST=1
export ADDP_ONLINE_OWNER_MANAGED=1
export ADDP_ONLINE_TEST=1
export ONLINE_SUITE
export POSTGRES_DB=addp_online
export SERVICE_HOST=127.0.0.1
export SYSTEM_URL=http://127.0.0.1:8180
export GATEWAY_URL=http://127.0.0.1:8000
export ADDP_PUBLISHED_SERVICE_ORIGIN=http://127.0.0.1:8046
export META_URL=http://127.0.0.1:8082
export MANAGER_URL=http://127.0.0.1:8081
export TRANSFER_URL=http://127.0.0.1:8083
export DEVELOP_URL=http://127.0.0.1:8185
export SERVICE_URL=http://127.0.0.1:8086
export ADDP_ONLINE_TEST_TIMEOUT_SECONDS=900
export ADDP_KINGBASE_MEDIA_CACHE="$ADDP_ONLINE_SECRET_DIR/kingbase-media-cache"
export ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE="$ADDP_ONLINE_SECRET_DIR/kingbase-engine.json"
IDENTITY_ENV="$ADDP_ONLINE_SECRET_DIR/identity.env"
ENGINE_RESULT_ENV="$ADDP_ONLINE_SECRET_DIR/engine.env"
unset ADDP_TEST_KINGBASE_DSN ADDP_TEST_KINGBASE_HOST ADDP_TEST_KINGBASE_PORT
unset ADDP_TEST_KINGBASE_DATABASE ADDP_TEST_KINGBASE_USER ADDP_TEST_KINGBASE_PASSWORD
private_identity=$(private_state create)
readonly private_identity

infra_owned=1
run_infra_logged bash scripts/infra/up.sh
fixture_owned=1
run_logged bash business/scripts/online-kingbase-consumer-fixture.sh start
application_owned=1
for start_target in -manager -develop -service; do
  run_daemon_launcher_logged env SKIP_MODTIDY=1 bash scripts/dev/start.sh "$start_target"
done

run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite kingbase-consumer-flow --output "$1"' _ "$IDENTITY_ENV"
# shellcheck disable=SC1090
source "$IDENTITY_ENV"
run_logged python3 scripts/test/online-engine-registration.py \
  --descriptor "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE" \
  --output "$ENGINE_RESULT_ENV"
# shellcheck disable=SC1090
source "$ENGINE_RESULT_ENV"
unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN

export ADDP_ONLINE_CONSUMER_ENGINE_TYPE=kingbase
export ADDP_ONLINE_CONSUMER_NAMESPACE=public
export ADDP_ONLINE_CONSUMER_ENGINE_ID
run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
