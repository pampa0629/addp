#!/usr/bin/env bash
# ADDP_ONLINE_SUITES=sql-pool-consumer-flow
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
ONLINE_SUITE=sql-pool-consumer-flow
HOSTED_FIXTURE_CONTAINERS=(addp-sql-pool-postgresql addp-sql-pool-mysql)

before_online_application_stop() {
  [ ! -f "$ADDP_ONLINE_SECRET_DIR/pool-grants.json" ] ||
    run_logged bash -c 'source "$1"; python3 -m scripts.test.sql-pool-consumer-flow-online cleanup' _ "$IDENTITY_ENV"
}

stop_online_fixture() {
  local status=0
  if [[ -n "${meta_proxy_pid:-}" ]]; then
    kill "$meta_proxy_pid" 2>/dev/null || :
    wait "$meta_proxy_pid" || [[ $? == 143 ]] || status=1
  fi
  run_logged python3 -m scripts.test.sql-pool-consumer-flow-online stop || status=1
  return "$status"
}

# Each round uses the normal gate and its own fixture, token lifetime, native
# query log and cleanup. All four rounds run on the same Hosted VM and SHA.
if [[ ${ADDP_SQL_POOL_CASE:-} == manager-preview-load-crossover && $# == 0 ]]; then
  bash "$SCRIPT_DIR/online-hosted-sql-pool-gate.sh" --check-only
  source_sha=$(git -C "$ROOT_DIR" rev-parse HEAD)
  cases=(manager-preview-load manager-preview-load-max4 manager-preview-load-max4 manager-preview-load)
  for index in "${!cases[@]}"; do
    round="round-$((index + 1))"
    checkout=$(mktemp -d "${RUNNER_TEMP:?}/addp-pool-round.XXXXXXXX")
    git clone --quiet --local --no-checkout "$ROOT_DIR" "$checkout"
    git -C "$checkout" checkout --quiet --detach "$source_sha"
    ADDP_SQL_POOL_CASE="${cases[index]}" \
      ADDP_ONLINE_ARTIFACT_DIR="${ADDP_ONLINE_ARTIFACT_DIR:?}/$round" \
      ADDP_ONLINE_SECRET_DIR="${ADDP_ONLINE_SECRET_DIR:?}-$round" bash "$checkout/scripts/test/online-hosted-sql-pool-gate.sh"
    GOWORK=off GOMODCACHE="$checkout/.gomodcache" go clean -modcache
    rm -rf -- "$checkout"
  done
  exit 0
fi

source "$ROOT_DIR/scripts/utils/hosted-online.sh"
export CONSOLE_URL=http://127.0.0.1:5170 SECURITY_URL=http://127.0.0.1:8194
export ADDP_ONLINE_TEST_RUN_ID="run-$(python3 -c 'import uuid; print(uuid.uuid4().hex)')"
infra_owned=1
hosted_start_platform_infra
fixture_owned=1
run_logged python3 -m scripts.test.sql-pool-consumer-flow-online start
application_owned=1
export ADDP_POOL_META_GATE="$ADDP_ONLINE_SECRET_DIR/meta-gate"
mkdir -m 700 "$ADDP_POOL_META_GATE"
go build -o "$ADDP_POOL_META_GATE/proxy" scripts/test/testdata/sql-pool-meta/main.go
env -i "$ADDP_POOL_META_GATE/proxy" "$ADDP_POOL_META_GATE" &
meta_proxy_pid=$!
for _ in {1..100}; do
  [[ ! -f "$ADDP_POOL_META_GATE/url" ]] || break
  kill -0 "$meta_proxy_pid" || exit 1
  sleep 0.1
done
proxy_url=$(cat "$ADDP_POOL_META_GATE/url")
targets=(-system -security -meta -manager -develop)
hosted_prepare_native_targets "${targets[@]}"
unset hosted_deploy_password
for target in "${targets[@]}"; do
  if [[ "$target" == -manager ]]; then
    # start.sh generates META_URL from the port. Set it only on the backend,
    # so the ordinary module launch continues to discover the real Meta service.
    run_daemon_launcher_logged env META_BACKEND_PORT="${proxy_url##*:}" SKIP_MODTIDY=1 \
      bash scripts/dev/start.sh --exact-process -manager
  fi
  run_daemon_launcher_logged env SKIP_MODTIDY=1 bash scripts/dev/start.sh "$target"
done
# This representative deployment records only the role and revision. Check the
# environment passed to both Security launchers without logging its values.
run_logged python3 - <<'PYRUNTIME'
import os
from pathlib import Path
from urllib.parse import urlsplit

gate = urlsplit((Path(os.environ["ADDP_POOL_META_GATE"]) / "url").read_text())
manager_pid = int(Path(".dev-pids/manager.pid").read_text())
meta_url, = (entry.split(b"=", 1)[1] for entry in Path(f"/proc/{manager_pid}/environ").read_bytes().split(b"\0")
             if entry.startswith(b"META_URL="))
actual = urlsplit(meta_url.decode())
if actual.hostname not in ("localhost", "127.0.0.1") or actual.port != gate.port:
    raise SystemExit("Manager did not start with the loopback Meta fixture")

for unit in ("security", "security-worker"):
    pid = int(Path(f".dev-pids/{unit}.pid").read_text())
    entries = Path(f"/proc/{pid}/environ").read_bytes().split(b"\0")
    env = dict(entry.split(b"=", 1) for entry in entries if b"=" in entry)
    if any(key in env for key in (b"ADDP_DATABASE_DEPLOY_USER", b"ADDP_DATABASE_DEPLOY_PASSWORD",
                                   b"hosted_deploy_password", b"POSTGRES_USER", b"POSTGRES_PASSWORD")):
        raise SystemExit(f"{unit} received installation or bootstrap credentials")
    if (env.get(b"ADDP_DATABASE_RUNTIME_USER") != b"platform_runtime"
            or env.get(b"ADDP_DATABASE_RUNTIME_PASSWORD") != os.environb[b"ADDP_DATABASE_RUNTIME_PASSWORD"]):
        raise SystemExit(f"{unit} is missing the Hosted runtime identity")
    print(f"{unit} uses the restricted Hosted runtime identity")
PYRUNTIME
PGPASSWORD="$ADDP_DATABASE_RUNTIME_PASSWORD" run_logged docker exec -e PGPASSWORD addp-postgres \
  psql -X -v ON_ERROR_STOP=1 -h 127.0.0.1 -U platform_runtime -d addp_online \
    -c 'SELECT current_user, version AS security_schema_version FROM security.startup_schema_revision WHERE singleton'
run_logged npm --prefix console/frontend exec -- playwright install --with-deps chromium
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite sql-pool-consumer-flow --wait-protection-owners manager,develop --output "$1"' _ "$IDENTITY_ENV"
(source "$IDENTITY_ENV"; run_logged python3 -m scripts.test.sql-pool-consumer-flow-online prepare)
run_logged bash scripts/dev/stop-exact-process.sh -manager
(source "$IDENTITY_ENV"; run_logged python3 -m scripts.test.sql-pool-consumer-flow-online configure-cold)
run_daemon_launcher_logged env META_BACKEND_PORT="${proxy_url##*:}" SKIP_MODTIDY=1 bash scripts/dev/start.sh --exact-process -manager
source "$IDENTITY_ENV"
unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN
# The browser allows 1440 seconds for both engines, including in-flight lifetime observations.
export ADDP_ONLINE_TEST_TIMEOUT_SECONDS=1560
run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
