#!/usr/bin/env bash
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
: "${ADDP_REDIS_CORE_PASSWORD:?owned Infra Redis credential required}"
work_dir=$(mktemp -d "${TMPDIR:-/tmp}/redis-core-contract.XXXXXX")
trap 'rm -rf "$work_dir"' EXIT

if [[ "${1:-}" == --cutover ]]; then
  # Compile before opening the fixed windows so build time cannot consume their TTL.
  (cd "$ROOT_DIR/gateway" && GOWORK=off go test -c ./internal/middleware -o "$work_dir/gateway")
  (cd "$ROOT_DIR/system/backend" && GOWORK=off go test -c ./internal/middleware -o "$work_dir/system")
  (cd "$ROOT_DIR/meta/backend" && GOWORK=off go test -c ./internal/service -o "$work_dir/meta")
  python3 - "$work_dir" <<'PY'
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time

work = Path(sys.argv[1])
source = os.environ["ADDP_REDIS_CUTOVER_SOURCE_ID"]
target = os.environ["ADDP_REDIS_CUTOVER_TARGET_ID"]
cases = (
    ("gateway", "TestConsumerRateLimitAgainstRedis"),
    ("system", "TestOAuthRateLimitAgainstRedis"),
    ("meta", "TestScanExecutionLockAgainstRedis"),
)

def docker(*args):
    return subprocess.check_output(["docker", *args], text=True)

def command(container, client, *args):
    return docker("exec", container, "sh", "-ec", 'REDISCLI_AUTH="$REDIS_PASSWORD" exec "$@"',
                  "cutover", client, "-e", "--json", *map(str, args))

def redis(*args):
    return json.loads(command(source, "redis-cli", *args))

def valkey(*args):
    return json.loads(command(target, "valkey-cli", *args))

def run_case(module, name, phase):
    env = {**os.environ, "ADDP_REDIS_CUTOVER_PHASE": phase,
           "ADDP_REDIS_CORE_ENDPOINT": os.environ[f"ADDP_REDIS_CUTOVER_{phase.upper()}_ENDPOINT"]}
    result = subprocess.run([work / module, "-test.v", "-test.run", f"^{name}$", "-test.timeout", "30s"],
                            env=env, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    print(result.stdout, end="", flush=True)
    assert result.returncode == 0 and re.search(rf"^--- PASS: {name} ", result.stdout, re.M), (phase, name)

def data_volume(container):
    name, = [mount["Name"] for mount in json.loads(docker("inspect", "--format", "{{json .Mounts}}", container))
             if mount["Type"] == "volume" and mount["Destination"] == "/data"]
    return name

def sample(engine, keys):
    # A single read-only invocation samples raw values, deadlines and TTLs against one server time.
    script = """
local rows = {redis.call('TIME')}
for _, key in ipairs(KEYS) do
    table.insert(rows, {redis.call('GET', key), redis.call('PEXPIRETIME', key), redis.call('PTTL', key)})
end
return rows
"""
    clock, *rows = engine("EVAL_RO", script, len(keys), *keys)
    return milliseconds(clock), rows

def milliseconds(clock):
    return int(clock[0]) * 1000 + int(clock[1]) // 1000

assert re.search(r"^redis_version:7\.4\.12\r?$", docker(
    "exec", source, "sh", "-ec", 'REDISCLI_AUTH="$REDIS_PASSWORD" exec redis-cli --raw INFO server'), re.M)
assert re.search(r"^valkey_version:8\.1\.9\r?$", docker(
    "exec", target, "sh", "-ec", 'REDISCLI_AUTH="$REDIS_PASSWORD" exec valkey-cli --raw INFO server'), re.M)
source_volume, target_volume = data_volume(source), data_volume(target)
project = os.environ["ADDP_REDIS_T2_PROJECT"]
assert (source_volume, target_volume) == (f"{project}_redis_infra_data", f"{project}_valkey_data")
assert redis("DBSIZE") == valkey("DBSIZE") == 0
for module, name in cases:
    run_case(module, name, "source")
keys = sorted(redis("KEYS", "*"))
assert len(keys) == 4 and keys[0].startswith("addp:oauth:rate:") and keys[3] == "ratelimit:api-consumer:421"
assert keys[1:3] == [f"meta:scan:lock:execution:item:tenant:1:engine:9:item:{item}" for item in (42, 43)]
assert redis("CLIENT", "PAUSE", 60_000, "WRITE") == "OK"
source_time, original = sample(redis, keys)
assert [row[0] for row in original] == ["1", "first", "expires-during-cutover", "1"]
assert all(0 < ttl and abs(expiry - source_time - ttl) <= 2 for _, expiry, ttl in original)
docker("stop", "--time", "3", source)
assert docker("inspect", "--format", "{{.State.Running}} {{.State.ExitCode}}", source).strip() == "false 0"
stopped_at = milliseconds(valkey("TIME"))
short_deadline = original[2][1]
assert source_time <= stopped_at < short_deadline, (source_time, stopped_at, short_deadline)
time.sleep((short_deadline - stopped_at + 10) / 1000)
target_time = milliseconds(valkey("TIME"))
assert target_time >= short_deadline
restore = """
local now = redis.call('TIME')
local now_ms = now[1] * 1000 + math.floor(now[2] / 1000)
if tonumber(ARGV[2]) <= now_ms then
    return 0
end
if not redis.call('SET', KEYS[1], ARGV[1], 'NX', 'PXAT', ARGV[2]) then
    return redis.error_reply('cutover target already contains the key')
end
return 1
"""
moved = [valkey("EVAL", restore, 1, key, value, deadline)
         for key, (value, deadline, _) in zip(keys, original)]
assert moved == [1, 1, 0, 1], moved
sampled_at, imported = sample(valkey, keys)
assert imported[2] == [None, -2, -2] and valkey("DBSIZE") == 3
for index in (0, 1, 3):
    value, expiry, ttl = imported[index]
    assert [value, expiry] == original[index][:2], keys[index]
    assert 0 < ttl <= original[index][2] and abs(expiry - sampled_at - ttl) <= 2, keys[index]

for module, name in cases[:2]:
    run_case(module, name, "target")
_, after_requests = sample(valkey, [keys[0], keys[3]])
for after, index in zip(after_requests, (0, 3)):
    assert after[:2] == ["3", original[index][1]] and 0 < after[2] <= imported[index][2], keys[index]
run_case(*cases[2], "target")
assert valkey("EXISTS", keys[1], keys[2]) == 0
print("Redis 7.4.12 -> Valkey 8.1.9 Redis cutover:", json.dumps({
    "source_time_ms": source_time, "source_stopped_ms": stopped_at, "target_time_ms": sampled_at,
    "source_volume": source_volume, "target_volume": target_volume,
    "keys": {role: {"original": before, "imported": after}
             for role, before, after in zip(("oauth_window", "scan_lock", "offline_expired_lock", "gateway_window"), original, imported)},
    "window_counts_after_requests": [row[0] for row in after_requests],
}, sort_keys=True))
PY
  export ADDP_REDIS_CORE_ENDPOINT="${ADDP_REDIS_CUTOVER_TARGET_ENDPOINT:?}"
  (cd "$ROOT_DIR/common" && GOWORK=off go test ./events -run '^TestDevelopAdmissionACLAgainstRedis$' -count=1 -v) 2>&1 | tee "$work_dir/events.log"
  grep -q -- '^--- PASS: TestDevelopAdmissionACLAgainstRedis ' "$work_dir/events.log"
  exit 0
fi

: "${ADDP_REDIS_CORE_ENDPOINT:?owned Infra Redis endpoint required}"
for owner in common gateway system/backend meta/backend; do
  case "$owner" in
    common) packages=(./infra/bootstrap ./modulelifecycle); required=(TestRequiredRedisAgainstRedis TestRedisReadinessAgainstRedis) ;;
    gateway) packages=(./internal/middleware); required=(TestConsumerRateLimitAgainstRedis) ;;
    system/backend) packages=(./internal/middleware); required=(TestOAuthRateLimitAgainstRedis) ;;
    meta/backend) packages=(./internal/service); required=(TestScanExecutionLockAgainstRedis) ;;
  esac
  (
    cd "$ROOT_DIR/$owner"
    GOWORK=off go test "${packages[@]}" -run 'AgainstRedis$' -count=1 -timeout=2m -v
  ) 2>&1 | tee "$work_dir/tests.log"
  if grep -q -- '--- SKIP:' "$work_dir/tests.log"; then
    echo 'Redis core gate refuses skipped tests' >&2; exit 1
  fi
  for name in "${required[@]}"; do
    grep -q -- "^--- PASS: $name " "$work_dir/tests.log" || { echo "Redis core gate did not execute $name" >&2; exit 1; }
  done
done
(cd "$ROOT_DIR/common" && GOWORK=off go test ./events -run '^Test(DevelopAdmissionACL|PlatformCacheNotifications)AgainstRedis$' -count=1 -v) 2>&1 | tee "$work_dir/events.log"
if grep -q -- '--- SKIP:' "$work_dir/events.log"; then
  echo 'Redis core gate refuses skipped events tests' >&2; exit 1
fi
for name in TestDevelopAdmissionACLAgainstRedis TestPlatformCacheNotificationsAgainstRedis; do
  grep -q -- "^--- PASS: $name " "$work_dir/events.log" || { echo "Redis core gate did not execute $name" >&2; exit 1; }
done
if [[ "${1:-}" == --client-only ]]; then
  exit 0
fi
export ADDP_REDIS_CORE_REQUIRED=1
make -C "$ROOT_DIR" test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package api --test oauth-client-credentials" 2>&1 | tee "$work_dir/iam.log"
grep -q -- 'PASS: TestIAMOAuthClientCredentialsAuthContextAgainstPostgres/Redis_core_outage_preserves_Token_and_grant_facts ' "$work_dir/iam.log" || {
  echo 'Redis core gate did not observe actual System Token/Grant invariants' >&2; exit 1;
}

# New acceptance preparation must prove the pinned identity and actual
# cross-process production Router wiring. This remains T2, never dispatches T4.
make -C "$ROOT_DIR" test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--test redis-core-wiring" 2>&1 | tee "$work_dir/wiring.log"
grep -q -- 'Redis pinned identity and cross-process System/Gateway wiring: passed; product=690754af4890f493e5ec3fe560e7a5d12ba60c9d' "$work_dir/wiring.log" || {
  echo 'Redis core gate lacks pinned cross-process wiring evidence' >&2; exit 1;
}
