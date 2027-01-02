#!/bin/bash
# dev-lifecycle-and-build.sh - 开发环境生命周期锁与原子构建回归测试

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
(cd "$ROOT_DIR" && python3 -m unittest scripts/test/dev-metrics-certificates_test.py scripts/test/restart-frontend_test.py scripts/test/restart-backend_test.py)
LOCK_SCRIPT="${ROOT_DIR}/scripts/dev/lifecycle-lock.sh"
BUILD_SCRIPT="${ROOT_DIR}/scripts/dev/build-identity.sh"
PORT_SCRIPT="${ROOT_DIR}/scripts/dev/ports.sh"
TEST_ROOT=$(mktemp -d "${TMPDIR:-/tmp}/addp-dev-lifecycle-test.XXXXXX")

cleanup() {
  rm -rf "$TEST_ROOT"
}
trap cleanup EXIT

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

wait_for_path() {
  local path="$1"
  for _ in {1..500}; do
    [ -e "$path" ] && return 0
    sleep 0.02
  done
  return 1
}

test_lifecycle_lock_rejects_concurrent_owner() {
  local workspace="${TEST_ROOT}/lock-concurrent"
  mkdir -p "$workspace"

  ROOT_DIR="$workspace" bash -c 'source "$1"; addp_acquire_lifecycle_lock holder; sleep 3' _ "$LOCK_SCRIPT" &
  local holder_pid=$!
  wait_for_path "$workspace/.dev-state/lifecycle.lock/owner" || fail "lock owner metadata not created"

  local output
  if output=$(ROOT_DIR="$workspace" bash -c 'source "$1"; addp_acquire_lifecycle_lock contender' _ "$LOCK_SCRIPT" 2>&1); then
    kill "$holder_pid" 2>/dev/null || true
    fail "concurrent lock acquisition unexpectedly succeeded"
  fi
  [[ "$output" == *"拒绝并行执行 contender"* ]] || fail "concurrent error lacks operation details: $output"
  wait "$holder_pid"
  [ ! -d "$workspace/.dev-state/lifecycle.lock" ] || fail "lock directory remained after owner exit"
}

test_lifecycle_lock_allows_descendant_inheritance() {
  local workspace="${TEST_ROOT}/lock-inherit"
  mkdir -p "$workspace"

  ROOT_DIR="$workspace" LOCK_SCRIPT="$LOCK_SCRIPT" bash -c '
    source "$LOCK_SCRIPT"
    addp_acquire_lifecycle_lock parent
    bash -c '\''source "$LOCK_SCRIPT"; addp_acquire_lifecycle_lock child'\''
  '
  [ ! -d "$workspace/.dev-state/lifecycle.lock" ] || fail "inherited lock was not released by owner"
}

test_keepalive_style_cleanup_inherits_and_releases_lock() {
  local workspace="${TEST_ROOT}/lock-keepalive-cleanup"
  local child_state="${workspace}/child-state"
  mkdir -p "$workspace"

  local exit_code
  set +e
  ROOT_DIR="$workspace" LOCK_SCRIPT="$LOCK_SCRIPT" CHILD_STATE="$child_state" bash -c '
    source "$LOCK_SCRIPT"
    addp_acquire_lifecycle_lock keepalive restart -all

    cleanup() {
      local cleanup_exit_code=$?
      trap - INT TERM
      bash -c '\''
        source "$LOCK_SCRIPT"
        addp_acquire_lifecycle_lock stop
        printf "inherited=%s\nowner=%s\n" "$ADDP_LIFECYCLE_LOCK_INHERITED" "$ADDP_LIFECYCLE_OWNER_PID" > "$CHILD_STATE"
      '\''
      addp_release_lifecycle_lock || true
      exit "$cleanup_exit_code"
    }

    trap cleanup EXIT
    trap '\''exit 130'\'' INT
    trap '\''exit 143'\'' TERM
    exit 17
  '
  exit_code=$?
  set -e

  [ "$exit_code" -eq 17 ] || fail "keepalive-style cleanup changed exit code: $exit_code"
  [ -f "$child_state" ] || fail "keepalive child did not acquire inherited lock"
  grep -qx 'inherited=1' "$child_state" || fail "keepalive child did not use inherited lock: $(cat "$child_state")"
  [ ! -d "$workspace/.dev-state/lifecycle.lock" ] || fail "keepalive owner did not release lifecycle lock"
}

test_keepalive_cleanup_preserves_requested_scope() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import time

repository, temporary = map(Path, sys.argv[1:])
root = temporary / 'keepalive-scope'
dev = root / 'scripts/dev'
utils = root / 'scripts/utils'
dev.mkdir(parents=True)
utils.mkdir(parents=True)
for name in ('keepalive.sh', 'lifecycle-lock.sh'):
    shutil.copy2(repository / 'scripts/dev' / name, dev / name)
(utils / 'node-runtime.sh').write_text('addp_require_node_runtime() { return 0; }\n')
(dev / 'start.sh').write_text(
    '#!/bin/bash\n'
    'printf "%s\\n" "$*" > "$ROOT_DIR/start-args"\n'
)
# Exercise the real stop parser, delegation and lock, without any shutdown code.
stop = (repository / 'scripts/dev/stop.sh').read_text().split('# Commit the planned stop')[0]
assert 'stop_workspace_launchd_jobs' not in stop and 'addp_acquire_lifecycle_lock' in stop
(dev / 'stop.sh').write_text(stop + """
echo "$*" >> "$ROOT_DIR/stop-args"
[[ "$*" != -asset ]]
""")
shutil.copy2(repository / 'scripts/dev/ports.sh', dev / 'ports.sh')
(utils / 'colors.sh').touch()
(root / 'logs').mkdir()
# Force a reconciliation on every pass so a post-stop repair cannot hide behind the timer.
keepalive = dev / 'keepalive.sh'
keepalive.write_text(keepalive.read_text().replace('-ge 30', '-ge 0'))
(dev / 'frontend-readiness.py').write_text('raise SystemExit(1)')
repair = dev / 'repair-frontends.sh'
repair.write_text('#!/bin/bash\necho "repair $ADDP_STOPPED_FRONTENDS" >> "$ROOT_DIR/repairs"\n')
repair.chmod(0o755)
for path in (dev / 'start.sh', dev / 'stop.sh'):
    path.chmod(0o755)

env = dict(os.environ, ROOT_DIR=str(root), PATH=os.environ['PATH'])

def run_keepalive(signal_number, expected_code, *args):
    process = subprocess.Popen(
        ['bash', str(dev / 'keepalive.sh'), *args], cwd=root, env=env,
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
        start_new_session=True,
    )
    marker = root / 'start-args'
    for _ in range(100):
        if marker.exists():
            break
        time.sleep(.02)
    else:
        process.kill()
        stdout, stderr = process.communicate()
        raise AssertionError(('keepalive did not invoke start', stdout, stderr))
    os.killpg(process.pid, signal_number)
    stdout, stderr = process.communicate(timeout=5)
    if process.returncode != expected_code:
        raise AssertionError(('keepalive exit code changed', process.returncode, stdout, stderr))
    stop_args = (root / 'stop-args').read_text().strip() if (root / 'stop-args').exists() else ''
    return stop_args, stdout, stderr

scope, stdout, stderr = run_keepalive(signal.SIGINT, 130, 'start', '-knowledge')
assert scope == '', (scope, stdout, stderr)
assert not (root / '.dev-state/lifecycle.lock').exists()
assert 'SIGINT' in stdout, stdout
assert 'reason=signal-int' in (root / '.dev-state/keepalive-exit.log').read_text(), stdout
(root / 'start-args').unlink()
scope, stdout, stderr = run_keepalive(signal.SIGINT, 130, 'start')
assert scope == '', (scope, stdout, stderr)
assert not (root / '.dev-state/lifecycle.lock').exists()
assert 'SIGINT' in stdout, stdout

# A host TERM is a lease/session event, not an explicit stop request. Services
# must survive while the lock is released for a later owner to take over.
(root / 'start-args').unlink()
if (root / 'stop-args').exists():
    (root / 'stop-args').unlink()
scope, stdout, stderr = run_keepalive(signal.SIGTERM, 143, 'start', '-knowledge')
assert not (root / 'stop-args').exists(), (scope, stdout, stderr)
assert not (root / '.dev-state/lifecycle.lock').exists(), (scope, stdout, stderr)
assert '宿主 TERM' in stdout, stdout
assert 'reason=signal-term' in (root / '.dev-state/keepalive-exit.log').read_text(), stdout

# An external stop.sh must delegate to the existing keepalive owner instead of
# racing for the lifecycle lock or executing a second cleanup concurrently.
(root / 'start-args').unlink()
process = subprocess.Popen(
    ['bash', str(dev / 'keepalive.sh'), 'start', '-knowledge'], cwd=root, env=env,
    stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
    start_new_session=True,
)
marker = root / 'start-args'
for _ in range(100):
    if marker.exists():
        break
    time.sleep(.02)
else:
    process.kill()
    raise AssertionError('keepalive did not start for stop delegation')
def request(*args):
    return subprocess.run(['bash', str(dev / 'stop.sh'), *args], cwd=root, env=env,
                          capture_output=True, text=True, timeout=5)

try:
    for flag in ('-h', '--help'):
        help_result = request(flag)
        assert help_result.returncode == 0 and '用法' in help_result.stdout, help_result
    assert not (root / '.dev-state/lifecycle-requests').exists()
    assert request('-asset').returncode != 0 and process.poll() is None
    assert request('-knowledge').returncode == 0
    assert process.poll() is None and (root / '.dev-state/lifecycle.lock').exists()
    for _ in range(100):
        if 'knowledge' in (root / 'repairs').read_text(): break
        time.sleep(.02)
    else: raise AssertionError('partial stop lost the repair exclusion')
    assert 'asset' not in (root / 'repairs').read_text()
    # Detect repair after full stop in the same ordered event log.
    repair.write_text('#!/bin/bash\necho repair >> "$ROOT_DIR/stop-args"\n')
    assert request('-all').returncode == 0
    stdout, stderr = process.communicate(timeout=5)
    assert process.returncode == 0, (process.returncode, stdout, stderr)
    assert (root / 'stop-args').read_text().splitlines()[-1] == '-all', (stdout, stderr)
finally:
    if process.poll() is None:
        process.terminate()
        process.communicate(timeout=5)
assert not (root / '.dev-state/lifecycle.lock').exists(), (stdout, stderr)
assert 'reason=explicit-stop-request' in (root / '.dev-state/keepalive-exit.log').read_text(), stdout
print('PASS: keepalive preserves services on session exit, records reasons, and cleans through explicit stop requests')
PY
}

test_lifecycle_lock_reclaims_dead_owner() {
  local workspace="${TEST_ROOT}/lock-reclaim"
  mkdir -p "$workspace/.dev-state/lifecycle.lock"
  printf 'pid=99999999\noperation=keepalive\nstarted_at=2026-08-13T00:00:00Z\npid_start=missing\n' > "$workspace/.dev-state/lifecycle.lock/owner"

  ROOT_DIR="$workspace" bash -u -c 'source "$1"; addp_acquire_lifecycle_lock contender; printf "acquired=1\n" > "$ROOT_DIR/acquired"' _ "$LOCK_SCRIPT"
  [ -f "$workspace/acquired" ] || fail "dead-owner lifecycle lock was not reclaimed"
  [ ! -d "$workspace/.dev-state/lifecycle.lock" ] || fail "reclaimed lock directory remained"
  [ "$(find "$workspace/.dev-state/lifecycle-stale" -mindepth 1 -maxdepth 1 -type d | wc -l | tr -d " ")" -eq 1 ] || fail "stale lock evidence was not quarantined"
}

test_lifecycle_lock_reclaims_stale_lock() {
  local workspace="${TEST_ROOT}/lock-stale"
  mkdir -p "$workspace/.dev-state/lifecycle.lock"
  printf 'pid=99999999\noperation=stale\nstarted_at=2026-08-13T00:00:00Z\n' > "$workspace/.dev-state/lifecycle.lock/owner"

  ROOT_DIR="$workspace" bash -u -c 'source "$1"; addp_acquire_lifecycle_lock contender; printf acquired > "$ROOT_DIR/acquired"' _ "$LOCK_SCRIPT"
  [ -f "$workspace/acquired" ] || fail "stale lock was not reclaimed"
  [ ! -d "$workspace/.dev-state/lifecycle.lock" ] || fail "reclaimed stale lock remained"
  [ "$(find "$workspace/.dev-state/lifecycle-stale" -mindepth 1 -maxdepth 1 -type d | wc -l | tr -d " ")" -eq 1 ] || fail "stale lock evidence was not quarantined"
}

test_keepalive_delegation_rejects_reused_pid() {
  local workspace="${TEST_ROOT}/keepalive-pid-reuse"
  mkdir -p "$workspace/.dev-state/lifecycle.lock"
  printf 'pid=%s\noperation=keepalive\nstarted_at=2026-08-13T00:00:00Z\npid_start=stale-token\n' "$$" > "$workspace/.dev-state/lifecycle.lock/owner"

  if ROOT_DIR="$workspace" bash -c 'source "$1"; addp_delegate_keepalive_operation stop -all' _ "$LOCK_SCRIPT"; then
    fail "keepalive delegation accepted a PID-reused owner"
  fi
  [ ! -d "$workspace/.dev-state/lifecycle-requests" ] || fail "PID-reused owner created a delegated request"
}

test_atomic_build_does_not_replace_binary_on_failure() {
  local workspace="${TEST_ROOT}/build-failure"
  mkdir -p "$workspace/common/buildinfo" "$workspace/service/cmd/server" "$workspace/.dev-bins"
  printf 'module github.com/addp/common\n\ngo 1.23\n' > "$workspace/common/go.mod"
  printf 'package buildinfo\nvar BuildID, GitCommit, SourceFingerprint, BuiltAt string\n' > "$workspace/common/buildinfo/buildinfo.go"
  printf 'module example/service\n\ngo 1.23\n\nrequire github.com/addp/common v0.0.0\nreplace github.com/addp/common => ../common\n' > "$workspace/service/go.mod"
  printf 'package main\nfunc main() { doesNotCompile }\n' > "$workspace/service/cmd/server/main.go"
  printf 'old-binary' > "$workspace/.dev-bins/addp-service"

  if (cd "$workspace" && PROJECT_ROOT="$workspace" bash -c 'source "$1"; addp_atomic_go_build service service .dev-bins/addp-service ./cmd/server' _ "$BUILD_SCRIPT") >/dev/null 2>&1; then
    fail "invalid source unexpectedly built"
  fi
  [ "$(cat "$workspace/.dev-bins/addp-service")" = "old-binary" ] || fail "failed build replaced existing binary"
}

test_atomic_build_rejects_non_workspace_output() {
  local workspace="${TEST_ROOT}/build-invalid-output"
  mkdir -p "$workspace"

  local output
  if output=$(cd "$workspace" && PROJECT_ROOT="$workspace" bash -c 'source "$1"; addp_atomic_go_build service service /tmp/addp-invalid-output ./cmd/server' _ "$BUILD_SCRIPT" 2>&1); then
    fail "absolute build output unexpectedly accepted"
  fi
  [[ "$output" == *"工作区内的规范相对路径"* ]] || fail "invalid output error is not explicit: $output"
}

test_parallel_build_wait_propagates_failure() {
  local completed_marker="${TEST_ROOT}/parallel-build-completed"
  local output exit_code

  set +e
  output=$(BUILD_SCRIPT="$BUILD_SCRIPT" COMPLETED_MARKER="$completed_marker" bash -c '
    source "$BUILD_SCRIPT"
    (sleep 0.1; printf "completed\n" > "$COMPLETED_MARKER") &
    successful_pid=$!
    (exit 7) &
    failed_pid=$!
    addp_wait_for_parallel_tasks "构建" "$successful_pid" "$failed_pid"
  ' 2>&1)
  exit_code=$?
  set -e

  [ "$exit_code" -ne 0 ] || fail "parallel build failure was reported as success"
  [ -f "$completed_marker" ] || fail "parallel build wait returned before every build finished"
  [[ "$output" == *"并行构建任务失败"* ]] || fail "parallel build failure lacks an explicit diagnostic: $output"

  BUILD_SCRIPT="$BUILD_SCRIPT" bash -c '
    source "$BUILD_SCRIPT"
    (exit 0) &
    first_pid=$!
    (exit 0) &
    second_pid=$!
    addp_wait_for_parallel_tasks "构建" "$first_pid" "$second_pid"
  ' || fail "successful parallel builds were reported as failed"
}

test_source_fingerprint_excludes_workspace_build_caches() {
  local workspace="${TEST_ROOT}/fingerprint-cache-exclusion"
  mkdir -p "$workspace/service" "$workspace/.gomodcache/example" "$workspace/tools"
  printf 'package service\n' > "$workspace/service/service.go"
  printf 'module example/service\n\ngo 1.23\n' > "$workspace/service/go.mod"
  printf 'cached dependency source\n' > "$workspace/.gomodcache/example/dependency.go"
  cat > "$workspace/tools/go-list-wrapper" <<'EOF'
#!/bin/bash
workspace=$(cd "$(dirname "$0")/.." && pwd -P)
printf '%s\n' \
  "$workspace/service/service.go" \
  "$workspace/service/go.mod" \
  "$workspace/.gomodcache/example/dependency.go"
EOF
  chmod +x "$workspace/tools/go-list-wrapper"

  local before cache_changed source_changed
  before=$(cd "$workspace" && PROJECT_ROOT="$workspace" ADDP_GO_LIST_COMMAND="$workspace/tools/go-list-wrapper" bash -c 'source "$1"; addp_source_fingerprint service ./...' _ "$BUILD_SCRIPT")
  printf 'cache changed\n' >> "$workspace/.gomodcache/example/dependency.go"
  cache_changed=$(cd "$workspace" && PROJECT_ROOT="$workspace" ADDP_GO_LIST_COMMAND="$workspace/tools/go-list-wrapper" bash -c 'source "$1"; addp_source_fingerprint service ./...' _ "$BUILD_SCRIPT")
  [ "$cache_changed" = "$before" ] || fail "module cache content changed source fingerprint"

  printf '// local source changed\n' >> "$workspace/service/service.go"
  source_changed=$(cd "$workspace" && PROJECT_ROOT="$workspace" ADDP_GO_LIST_COMMAND="$workspace/tools/go-list-wrapper" bash -c 'source "$1"; addp_source_fingerprint service ./...' _ "$BUILD_SCRIPT")
  [ "$source_changed" != "$before" ] || fail "workspace source change did not change fingerprint"
}

test_atomic_build_embeds_identity_and_replaces_binary() {
  local workspace="${TEST_ROOT}/build-success"
  mkdir -p "$workspace/common/buildinfo" "$workspace/service/cmd/server" "$workspace/.dev-bins"
  printf 'module github.com/addp/common\n\ngo 1.23\n' > "$workspace/common/go.mod"
  printf 'package buildinfo\nvar BuildID = "unknown"\nvar GitCommit = "unknown"\nvar SourceFingerprint = "unknown"\nvar BuiltAt = "unknown"\n' > "$workspace/common/buildinfo/buildinfo.go"
  printf 'module example/service\n\ngo 1.23\n\nrequire github.com/addp/common v0.0.0\nreplace github.com/addp/common => ../common\n' > "$workspace/service/go.mod"
  printf 'package main\nimport (_ "embed"; "fmt"; "github.com/addp/common/buildinfo")\n//go:embed payload.txt\nvar payload string\nfunc main() { fmt.Printf("%%s|%%s|%%s|%%s", buildinfo.BuildID, buildinfo.GitCommit, buildinfo.SourceFingerprint, buildinfo.BuiltAt) }\n' > "$workspace/service/cmd/server/main.go"
  printf 'original payload\n' > "$workspace/service/cmd/server/payload.txt"
  printf 'old-binary' > "$workspace/.dev-bins/addp-service"

  (cd "$workspace" && PROJECT_ROOT="$workspace" bash -c 'source "$1"; addp_atomic_go_build service service .dev-bins/addp-service ./cmd/server' _ "$BUILD_SCRIPT")
  local identity
  identity=$($workspace/.dev-bins/addp-service)
  [[ "$identity" == *"service"*"|"*"|sha256:"*"|"* ]] || fail "build identity was not embedded: $identity"
  [ "$(cat "$workspace/.dev-bins/addp-service" 2>/dev/null || true)" != "old-binary" ] || fail "successful build did not replace binary"
  (cd "$workspace" && PROJECT_ROOT="$workspace" bash -c 'source "$1"; addp_go_build_is_current service .dev-bins/addp-service ./cmd/server' _ "$BUILD_SCRIPT") || fail "successful build was not recognized as current"
  # Execute the real start.sh build dispatch: an unchanged artifact must avoid the linker.
  python3 - "$ROOT_DIR/scripts/dev/start.sh" "$workspace/build-service.sh" <<'PYFUNC'
from pathlib import Path
import re
import sys
source = Path(sys.argv[1]).read_text()
Path(sys.argv[2]).write_text(re.search(r'^build_service\(\) \{.*?^\}', source, re.M | re.S).group(0))
PYFUNC
  (cd "$workspace" && PROJECT_ROOT="$workspace" bash -c '
    source "$1"
    source ./build-service.sh
    addp_atomic_go_build() { echo "unexpected rebuild" >&2; return 1; }
    build_service service service
  ' _ "$BUILD_SCRIPT") || fail "unchanged startup invoked a rebuild"
  local record="$workspace/.dev-bins/addp-service.fingerprint"
  mv "$record" "$record.saved"
  if (cd "$workspace" && PROJECT_ROOT="$workspace" bash -c 'source "$1"; addp_go_build_is_current service .dev-bins/addp-service ./cmd/server' _ "$BUILD_SCRIPT"); then
    fail "missing fingerprint reused a binary"
  fi
  mv "$record.saved" "$record"
  mkdir -p "$workspace/tools"
  cat > "$workspace/tools/go-version-wrapper" <<'VERSION'
#!/bin/bash
if [ "$1" = env ]; then
  go "$@" | sed 's/"GOVERSION": "[^"]*"/"GOVERSION": "go0.fixture"/'
else
  exec go "$@"
fi
VERSION
  chmod +x "$workspace/tools/go-version-wrapper"
  if (cd "$workspace" && PROJECT_ROOT="$workspace" ADDP_GO_LIST_COMMAND="$workspace/tools/go-version-wrapper" bash -c 'source "$1"; addp_go_build_is_current service .dev-bins/addp-service ./cmd/server' _ "$BUILD_SCRIPT"); then
    fail "Go toolchain change did not invalidate cached binary"
  fi
  if (cd "$workspace" && PROJECT_ROOT="$workspace" GOFLAGS=-trimpath bash -c 'source "$1"; addp_go_build_is_current service .dev-bins/addp-service ./cmd/server' _ "$BUILD_SCRIPT"); then
    fail "Go build flags did not invalidate cached binary"
  fi
  if (cd "$workspace" && PROJECT_ROOT="$workspace" bash -c 'source "$1"; addp_go_build_is_current service .dev-bins/addp-service -tags unused_fixture_tag ./cmd/server' _ "$BUILD_SCRIPT"); then
    fail "build arguments did not invalidate cached binary"
  fi
  printf '// shared dependency changed\n' >> "$workspace/common/buildinfo/buildinfo.go"
  if (cd "$workspace" && PROJECT_ROOT="$workspace" bash -c 'source "$1"; addp_go_build_is_current service .dev-bins/addp-service ./cmd/server' _ "$BUILD_SCRIPT"); then
    fail "shared dependency change did not invalidate cached binary"
  fi
  sed '$d' "$workspace/common/buildinfo/buildinfo.go" > "$workspace/common/buildinfo/restored"
  mv "$workspace/common/buildinfo/restored" "$workspace/common/buildinfo/buildinfo.go"
  printf 'changed payload\n' >> "$workspace/service/cmd/server/payload.txt"
  if (cd "$workspace" && PROJECT_ROOT="$workspace" bash -c 'source "$1"; addp_go_build_is_current service .dev-bins/addp-service ./cmd/server' _ "$BUILD_SCRIPT"); then
    fail "embedded resource change did not invalidate incremental build"
  fi
}

test_interrupted_build_removes_temporary_binary() {
  local workspace="${TEST_ROOT}/build-interrupted"
  mkdir -p "$workspace/common/buildinfo" "$workspace/service/cmd/server" "$workspace/.dev-bins" "$workspace/tools"
  printf 'module github.com/addp/common\n\ngo 1.23\n' > "$workspace/common/go.mod"
  printf 'package buildinfo\nvar BuildID, GitCommit, SourceFingerprint, BuiltAt string\n' > "$workspace/common/buildinfo/buildinfo.go"
  printf 'module example/service\n\ngo 1.23\n\nrequire github.com/addp/common v0.0.0\nreplace github.com/addp/common => ../common\n' > "$workspace/service/go.mod"
  printf 'package main\nimport "github.com/addp/common/buildinfo"\nfunc main() { _ = buildinfo.BuildID }\n' > "$workspace/service/cmd/server/main.go"
  cat > "$workspace/tools/go-wrapper" <<'EOF'
#!/bin/bash
set -e
workspace=$(cd "$(dirname "$0")/.." && pwd)
previous=""
for argument in "$@"; do
  if [ "$previous" = "-o" ]; then
    : > "$argument"
    break
  fi
  previous="$argument"
done
printf '%s\n' "$$" > "$workspace/wrapper.pid"
trap 'exit 143' TERM
while true; do sleep 1; done
EOF
  chmod +x "$workspace/tools/go-wrapper"

  PROJECT_ROOT="$workspace" ADDP_GO_COMMAND="$workspace/tools/go-wrapper" bash -c 'cd "$2"; source "$1"; addp_atomic_go_build service service .dev-bins/addp-service ./cmd/server' _ "$BUILD_SCRIPT" "$workspace" &
  local build_pid=$!
  for _ in {1..500}; do
    compgen -G "$workspace/.dev-bins/.tmp/addp-service.*" >/dev/null && break
    sleep 0.02
  done
  compgen -G "$workspace/.dev-bins/.tmp/addp-service.*" >/dev/null || {
    kill "$build_pid" 2>/dev/null || true
    wait "$build_pid" 2>/dev/null || true
    fail "interrupted build did not create temporary binary path"
  }
  if ! wait_for_path "$workspace/wrapper.pid"; then
    kill "$build_pid" 2>/dev/null || true
    wait "$build_pid" 2>/dev/null || true
    fail "interrupted build wrapper pid was not recorded"
  fi
  kill -TERM "$(cat "$workspace/wrapper.pid")" 2>/dev/null || true
  wait "$build_pid" 2>/dev/null || true
  if compgen -G "$workspace/.dev-bins/.tmp/addp-service.*" >/dev/null; then
    fail "interrupted build left a temporary binary"
  fi
}

test_atomic_build_rejects_source_change() {
  local workspace="${TEST_ROOT}/build-source-change"
  mkdir -p "$workspace/common/buildinfo" "$workspace/service/cmd/server" "$workspace/.dev-bins" "$workspace/tools"
  printf 'module github.com/addp/common\n\ngo 1.23\n' > "$workspace/common/go.mod"
  printf 'package buildinfo\nvar BuildID = "unknown"\nvar GitCommit = "unknown"\nvar SourceFingerprint = "unknown"\nvar BuiltAt = "unknown"\n' > "$workspace/common/buildinfo/buildinfo.go"
  printf 'module example/service\n\ngo 1.23\n\nrequire github.com/addp/common v0.0.0\nreplace github.com/addp/common => ../common\n' > "$workspace/service/go.mod"
  printf 'package main\nimport (_ "embed"; "github.com/addp/common/buildinfo")\n//go:embed payload.txt\nvar payload string\nfunc main() { _, _ = buildinfo.BuildID, payload }\n' > "$workspace/service/cmd/server/main.go"
  printf 'original payload\n' > "$workspace/service/cmd/server/payload.txt"
  printf 'old-binary' > "$workspace/.dev-bins/addp-service"
  cat > "$workspace/tools/go-wrapper" <<'EOF'
#!/bin/bash
set -e
go "$@"
printf 'changed during build\n' >> cmd/server/payload.txt
EOF
  chmod +x "$workspace/tools/go-wrapper"

  local output
  if output=$(cd "$workspace" && PROJECT_ROOT="$workspace" ADDP_GO_COMMAND="$workspace/tools/go-wrapper" bash -c 'source "$1"; addp_atomic_go_build service service .dev-bins/addp-service ./cmd/server' _ "$BUILD_SCRIPT" 2>&1); then
    fail "source-changing build unexpectedly succeeded"
  fi
  [[ "$output" == *"构建期间源码发生变化"* ]] || fail "source change error is not explicit: $output"
  [ "$(cat "$workspace/.dev-bins/addp-service")" = "old-binary" ] || fail "source-changing build replaced existing binary"
}

test_all_go_health_routes_use_module_lifecycle() {
  local route found=0
  while IFS= read -r -d '' route; do
    [ -f "$ROOT_DIR/$route" ] || continue
    [[ "$route" == *_test.go ]] && continue
    if grep -Fq 'RegisterHealthRoutes(router)' "$ROOT_DIR/$route"; then
      found=1
      grep -Fq 'modulelifecycle' "$ROOT_DIR/$route" || fail "health route does not use modulelifecycle: $route"
    fi
  done < <(git -C "$ROOT_DIR" ls-files -z --cached --others --exclude-standard -- '*.go')
  [ "$found" -eq 1 ] || fail "no Go health routes found"
}

test_lifecycle_lock_records_owner_identity_and_rejects_pid_reuse() {
  local workspace="${TEST_ROOT}/lock-owner-identity"
  mkdir -p "$workspace"

  ROOT_DIR="$workspace" bash -c 'source "$1"; addp_acquire_lifecycle_lock holder && touch "$ROOT_DIR/acquired"; sleep 3' _ "$LOCK_SCRIPT" &
  local holder_pid=$!
  wait_for_path "$workspace/acquired" || fail "owner metadata not created"
  grep -q '^pid_start=' "$workspace/.dev-state/lifecycle.lock/owner" || fail "owner start token missing"
  grep -q '^command=' "$workspace/.dev-state/lifecycle.lock/owner" || fail "owner command missing"
  grep -q '^workspace=' "$workspace/.dev-state/lifecycle.lock/owner" || fail "owner workspace missing"
  grep -q "^pid=${holder_pid}$" "$workspace/.dev-state/lifecycle.lock/owner" || fail "owner pid missing"

  local output
  if output=$(ROOT_DIR="$workspace" bash -c '
    source "$1"
    owner_file="$ROOT_DIR/.dev-state/lifecycle.lock/owner"
    owner_tmp="$owner_file.tmp"
    awk "{ if (\$0 ~ /^pid_start=/) print \"pid_start=PID_REUSE_FIXTURE\"; else print }" "$owner_file" > "$owner_tmp"
    mv "$owner_tmp" "$owner_file"
    addp_acquire_lifecycle_lock contender
  ' _ "$LOCK_SCRIPT" 2>&1); then
    kill "$holder_pid" 2>/dev/null || true
    wait "$holder_pid" 2>/dev/null || true
    fail "PID reuse lock unexpectedly acquired"
  fi
  kill "$holder_pid" 2>/dev/null || true
  wait "$holder_pid" 2>/dev/null || true
  [[ "$output" == *"PID 已被复用"* ]] || fail "PID reuse diagnostic missing: $output"
  [ ! -d "$workspace/.dev-state/lifecycle.lock" ] || fail "owner lock remained after holder exit"
}

test_keepalive_owner_manifest_excludes_preexisting_pids() {
  local workspace="${TEST_ROOT}/keepalive-owner-manifest"
  mkdir -p "$workspace/.dev-pids"
  sleep 30 &
  local preexisting_pid=$!
  printf '%s\n' "$preexisting_pid" > "$workspace/.dev-pids/preexisting.pid"
  ROOT_DIR="$workspace" bash -c '
    source "$1"
    addp_acquire_lifecycle_lock keepalive start -all
    sleep 30 &
    new_pid=$!
    printf "%s\n" "$new_pid" > "$ROOT_DIR/.dev-pids/new.pid"
    addp_lifecycle_record_new_pids
    ADDP_LIFECYCLE_CLEANUP_OWNED_ONLY=1
    addp_lifecycle_pid_is_owned "$new_pid"
    ! addp_lifecycle_pid_is_owned "$(cat "$ROOT_DIR/.dev-pids/preexisting.pid")"
    kill "$new_pid" 2>/dev/null || true
  ' _ "$LOCK_SCRIPT" || {
    kill "$preexisting_pid" 2>/dev/null || true
    wait "$preexisting_pid" 2>/dev/null || true
    fail "owner manifest did not isolate newly managed PID"
  }
  kill "$preexisting_pid" 2>/dev/null || true
  wait "$preexisting_pid" 2>/dev/null || true
  echo "PASS: keepalive owner manifest excludes pre-existing PIDs"
}

test_publish_module_declaration_retries_transient_failures() {
  python3 - "$ROOT_DIR" <<'PY'
import importlib.util
import os
import subprocess
import tempfile
from pathlib import Path
from unittest.mock import patch

path = Path(__import__('sys').argv[1]) / 'scripts/prod/publish-module-declarations.py'
spec = importlib.util.spec_from_file_location('publisher_retry', path)
publisher = importlib.util.module_from_spec(spec)
spec.loader.exec_module(publisher)
responses = [
    subprocess.CompletedProcess(['fixture'], 1, b'', b'HTTP 503 module_not_ready'),
    subprocess.CompletedProcess(['fixture'], 1, b'', b'temporarily_unavailable'),
    subprocess.CompletedProcess(['fixture'], 0, b'', b''),
]
with patch.dict(os.environ, {'ADDP_PUBLISH_RETRY_ATTEMPTS': '3', 'ADDP_PUBLISH_RETRY_DELAY': '0'}), \
     patch.object(publisher.subprocess, 'run', side_effect=responses) as run, \
     patch.object(publisher.time, 'sleep') as sleep:
    publisher.run_publish_command(['fixture'], input_data=b'{}')
assert run.call_count == 3, run.call_count
assert sleep.call_count == 2, sleep.call_count
with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {
    'ADDP_PUBLISH_RETRY_ATTEMPTS': '2', 'ADDP_PUBLISH_RETRY_DELAY': '0',
    'ADDP_LIFECYCLE_STATE_DIR': directory,
}), patch.object(publisher.subprocess, 'run', side_effect=[
    subprocess.CompletedProcess(['fixture', 'publish-module-declaration', 'asset'], 1, b'', b'503'),
    subprocess.CompletedProcess(['fixture', 'publish-module-declaration', 'asset'], 1, b'', b'module_not_ready'),
]), patch.object(publisher.time, 'sleep'):
    assert publisher.run_publish_command(['fixture', 'publish-module-declaration', 'asset'], input_data=b'{}') is False
    pending = Path(directory) / 'module-publish-pending/asset-publish-module-declaration.json'
    assert pending.is_file(), pending
print('PASS: transient declaration publication failures retry with bounded backoff')
PY
}

test_start_selects_module_dependency_union() {
  python3 - "$ROOT_DIR" <<'PY'
import os
from pathlib import Path
import shlex
import subprocess
import sys

root = Path(sys.argv[1])
source = (root / 'scripts/dev/start.sh').read_text()
selection = source[source.index('# 解析命令行参数'):source.index('source "${SCRIPT_DIR}/platform-database.sh"')]
helpers = ('lifecycle-lock.sh', 'worker-units.sh')
script = '\n'.join('source ' + shlex.quote(str(root / 'scripts/dev' / helper)) for helper in helpers) + '\nshow_usage() { exit 1; }\n' + selection + '''
for flag in START_SYSTEM_BACKEND START_META_BACKEND START_META_WORKER START_GATEWAY START_CONSOLE START_ASSET_BACKEND START_ASSET_FRONTEND START_QUALITY_BACKEND START_QUALITY_WORKER START_STANDARD_BACKEND START_CATALOG_BACKEND; do
    echo "$flag=${!flag}"
done
'''
env = dict(os.environ, ADDP_ONLINE_HOST='0', AI_WORKFLOW_SERVICE_CLIENT_SECRET='')
knowledge_env = dict(env, ADDP_ONLINE_HOSTED='0', ADDP_DEV_KNOWLEDGE_ENABLED='true', KNOWLEDGE_DSN='private',
                     KNOWLEDGE_SEARCH_KEY='index', KNOWLEDGE_SERVICE_CLIENT_SECRET='x'*32,
                     KNOWLEDGE_READER='', KNOWLEDGE_DOCREADER_PORT='', KNOWLEDGE_SOURCE_URL='',
                     KNOWLEDGE_SECURITY_ENABLED='', KNOWLEDGE_SECURITY_URL='')
for args, override, expected in [
    (['-knowledge'], {}, 'true'), (['-all'], {}, 'true'), (['-asset'], {}, 'false'),
    (['-knowledge'], {'ADDP_DEV_KNOWLEDGE_ENABLED': 'false'}, 'false'),
    (['-knowledge'], {'KNOWLEDGE_SECURITY_ENABLED': 'true'}, None),
    (['-all'], {'KNOWLEDGE_SECURITY_ENABLED': ' YeS ', 'KNOWLEDGE_SECURITY_URL': '  '}, None),
    (['-knowledge'], {'KNOWLEDGE_SECURITY_ENABLED': '1', 'KNOWLEDGE_SECURITY_URL': 'http://security.invalid'}, 'true'),
    (['-knowledge'], {'KNOWLEDGE_SECURITY_ENABLED': ' False '}, 'true'),
    (['-knowledge'], {'KNOWLEDGE_SECURITY_ENABLED': 'typo'}, None),
    (['-knowledge'], {'KNOWLEDGE_SOURCE_URL': 'http://system.invalid'}, None),
    (['-knowledge'], {'KNOWLEDGE_SOURCE_URL': ' ', 'KNOWLEDGE_READER': sys.executable, 'KNOWLEDGE_DOCREADER_PORT': '9000'}, None),
    (['-knowledge'], {'KNOWLEDGE_SOURCE_URL': 'http://system.invalid', 'KNOWLEDGE_READER': sys.executable,
                      'KNOWLEDGE_DOCREADER_PORT': '9000'}, 'true'),
    (['-knowledge'], {'KNOWLEDGE_SEARCH_KEY': ''}, None),
    (['-knowledge'], {'KNOWLEDGE_SERVICE_CLIENT_SECRET': ''}, None),
    (['-knowledge'], {'KNOWLEDGE_SERVICE_CLIENT_SECRET': 'x'*31}, None),
    (['-knowledge'], {'KNOWLEDGE_SERVICE_CLIENT_SECRET': 'x'*73}, None),
    (['-knowledge'], {'KNOWLEDGE_READER': sys.executable, 'KNOWLEDGE_DOCREADER_PORT': '9000'}, 'true'),
    (['-knowledge'], {'KNOWLEDGE_READER': sys.executable, 'KNOWLEDGE_DOCREADER_PORT': '65536'}, None),
]:
    check = '\necho "$START_KNOWLEDGE_BACKEND $START_KNOWLEDGE_FRONTEND $START_MANAGER_BACKEND $START_INFERENCE_BACKEND"'
    result = subprocess.run(['bash', '-c', script + check, '_', *args], env=dict(knowledge_env, **override),
                            capture_output=True, text=True)
    assert result.returncode == (1 if expected is None else 0), (args, result.stderr)
    if expected:
        flags = result.stdout.splitlines()[-1].split()
        assert flags[0] == expected, (args, flags)
        if args == ['-knowledge']:
            assert flags[1:] == ['true', 'false', 'false'], flags
for args, value, expected in [
    ([], '', 'false'), (['-all'], '  ', 'false'), (['-all'], 'x'*32, 'true'),
    (['-develop', '-inference'], 'x'*32, 'false'), (['-develop', '-ai-workflow'], 'x'*32, 'true'),
    (['-ai-workflow'], '', None), ([], ' ' + 'x'*31 + ' ', None),
]:
    check = '\necho "$START_AI_WORKFLOW"\n'
    result = subprocess.run(['bash', '-c', script + check, '_', *args],
                            env=dict(env, AI_WORKFLOW_SERVICE_CLIENT_SECRET=value), capture_output=True, text=True)
    assert result.returncode == (1 if expected is None else 0), (args, result.stderr)
    if expected is None:
        assert 'AI_WORKFLOW_SERVICE_CLIENT_SECRET' in result.stderr, result.stderr
    else:
        assert result.stdout.splitlines()[-1] == expected, (args, result.stdout)
for args in (['-asset'], ['-asset', '-quality'], ['-quality', '-asset'], ['-asset', '-meta'], ['-meta', '-asset'], ['-catalog', '-asset'], ['-asset', '-catalog'], ['-asset', '-asset'], ['-catalog']):
    result = subprocess.run(['bash', '-c', script, '_', *args], env=env, capture_output=True, text=True)
    assert result.returncode == 0, result.stderr
    flags = dict(line.split('=', 1) for line in result.stdout.splitlines())
    expected = {'START_SYSTEM_BACKEND', 'START_GATEWAY', 'START_CONSOLE'}
    if '-asset' in args: expected.update(('START_ASSET_BACKEND', 'START_ASSET_FRONTEND'))
    if '-catalog' in args: expected.add('START_CATALOG_BACKEND')
    if '-quality' in args: expected.update(('START_QUALITY_BACKEND', 'START_QUALITY_WORKER', 'START_STANDARD_BACKEND'))
    if any(arg not in ('-catalog', '-asset') for arg in args): expected.update(('START_META_BACKEND', 'START_META_WORKER'))
    assert {flag for flag, value in flags.items() if value == 'true'} == expected, (args, flags)
for args in ([], ['-all'], ['-transfer'], ['-system', '-manager'], ['-gateway'], ['-console'], ['-system']):
    check = '\nprintf "%s\\n" "$START_TRANSFER_CONTINUOUS_WORKER"\n'
    result = subprocess.run(['bash', '-c', script + check, '_', *args], env=env, capture_output=True, text=True)
    assert result.returncode == 0, (args, result.stderr)
    assert result.stdout.splitlines()[-1] == ('false' if args == ['-system'] else 'true'), (args, result.stdout)
for args in (['-all', '-asset'], ['-asset', '-all'], ['-bogus']):
    result = subprocess.run(['bash', '-c', script, '_', *args], env=env, capture_output=True, text=True)
    assert result.returncode != 0, (args, result.stdout)
print('PASS: start supports module dependency union, order-independent Meta selection, duplicates and invalid argument rejection')
PY
}

test_scoped_restart_preserves_other_services() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import threading
import time
import urllib.request

repository, temporary = map(Path, sys.argv[1:])
root = (temporary / 'scoped-restart').resolve()
dev = root / 'scripts/dev'
dev.mkdir(parents=True)
for name in ('restart.sh', 'stop.sh', 'ports.sh', 'lifecycle-lock.sh', 'node-dependencies.sh', 'jupyter-env.sh', 'worker-units.sh', 'process-metrics-launch.py'):
    shutil.copy2(repository / 'scripts/dev' / name, dev / name)
(root / 'scripts/utils').mkdir()
shutil.copy2(repository / '.node-version', root / '.node-version')
shutil.copy2(repository / 'scripts/utils/node-runtime.sh', root / 'scripts/utils/node-runtime.sh')
(root / 'scripts/utils/colors.sh').write_text('YELLOW= RED= GREEN= NC=\n')
for name in ('deployment-inventory.py','metrics-project.py','private-state.py'):
    shutil.copy2(repository / 'scripts/utils' / name, root / 'scripts/utils' / name)
(dev / 'platform-database.sh').write_text('addp_dev_select_database() { :; }\n')
(root / 'scripts/infra').mkdir()
(root / 'scripts/infra/ports.sh').write_text('addp_infra_ready() { return 0; }\naddp_infra_read_actual_ports() { :; }\n')
(root / '.dev-pids').mkdir()
(root / '.dev-state').mkdir()
secret = root / '.dev-state/transfer-continuous-worker.key'
secret.touch(mode=0o600)
secret.write_text('disposable-continuous-worker-fixture\n')
(root / 'scripts/swagger').mkdir()
for name in ('gen-swagger.sh', 'check-route-coverage.sh'):
    path = root / 'scripts/swagger' / name
    path.write_text('#!/bin/bash\n[ "${FAIL_SWAGGER:-0}" = 0 ]\n')
    path.chmod(0o755)
# The two children publish PIDs asynchronously. Only expose complete receipts to remember().
server = root / 'server.py'
server.write_text('''
import http.server, os, signal, subprocess, sys, time
from pathlib import Path
receiver = None
if sys.argv[1] == 'asset':
    receiver = subprocess.Popen([sys.executable, '-c', "import signal, sys; from pathlib import Path; signal.signal(signal.SIGTERM, lambda *args: (Path('receiver-signalled').touch(), sys.exit(3))); Path('drained-asset').write_text(sys.stdin.read())"], stdin=subprocess.PIPE)
    pending = Path('log-receiver.pid.tmp')
    pending.write_text(str(receiver.pid))
    pending.replace('log-receiver.pid')
def shutdown(*args):
    if receiver is not None:
        time.sleep(.1)
        receiver.stdin.write(b'final deregistration log')
        receiver.stdin.close()
        receiver.wait(timeout=2)
    Path('stopped-' + sys.argv[1]).write_text(str(os.getpid()))
    sys.exit(0)
signal.signal(signal.SIGTERM, shutdown)
port = int(sys.argv[2])
with http.server.HTTPServer(('127.0.0.1', port), http.server.BaseHTTPRequestHandler) as server:
    if port == 0:
        receipt = Path('listening-port-' + sys.argv[1])
        temporary_receipt = receipt.with_suffix('.tmp')
        temporary_receipt.write_text(str(server.server_port))
        temporary_receipt.replace(receipt)
    server.serve_forever()
''')
launcher = root / 'launcher.py'
launcher.write_text('''
import subprocess, sys, time
from pathlib import Path
child = subprocess.Popen([sys.executable, sys.argv[1], sys.argv[2], sys.argv[3]])
pending = Path('frontend-child.pid.tmp')
pending.write_text(str(child.pid))
pending.replace('frontend-child.pid')
while True: time.sleep(1)
''')
names = ('system', 'manager', 'asset', 'asset-frontend', 'quality', 'quality-worker-1', 'quality-worker-2', 'meta', 'meta-worker-1', 'meta-worker-2', 'transfer', 'transfer-bounded-worker-1', 'transfer-bounded-worker-2', 'transfer-continuous-worker-1', 'transfer-continuous-worker-2')
variables = {'system': 'SYSTEM_BACKEND_PORT', 'manager': 'MANAGER_BACKEND_PORT', 'asset': 'ASSET_BACKEND_PORT',
             'asset-frontend': 'ASSET_FE_PORT', 'quality': 'QUALITY_BACKEND_PORT', 'meta': 'META_BACKEND_PORT', 'transfer': 'TRANSFER_BACKEND_PORT'}
config = root / 'ports.json'
# The initial listeners allocate their own ports and keep them bound.
config.write_text(json.dumps(dict.fromkeys(variables, 0)))
start = root / 'start.py'
start.write_text('''
import json, os, subprocess, sys
from pathlib import Path
root = Path(__file__).parent
ports = json.loads((root / 'ports.json').read_text())
selected = [arg[1:] for arg in sys.argv[1:]]
for name in ('system', 'manager', 'asset', 'asset-frontend', 'quality', 'quality-worker-1', 'quality-worker-2', 'meta', 'meta-worker-1', 'meta-worker-2', 'transfer', 'transfer-bounded-worker-1', 'transfer-bounded-worker-2', 'transfer-continuous-worker-1', 'transfer-continuous-worker-2'):
    module = name.split('-')[0]
    if module not in selected: continue
    pidfile = root / '.dev-pids' / (name + '.pid')
    if pidfile.exists():
        os.kill(int(pidfile.read_text()), 0)
        continue
    command = [sys.executable, str(root / 'server.py'), name, str(ports[name])] if name in ports else [sys.executable, '-c', 'import signal; signal.pause()']
    if name == 'asset-frontend':
        command = [sys.executable, str(root / 'launcher.py'), str(root / 'server.py'), name, str(ports[name])]
    with (root / 'process-stderr.log').open('ab') as errors:
        proc = subprocess.Popen(command, cwd=root, stdout=subprocess.DEVNULL, stderr=errors)
    pidfile.write_text(str(proc.pid))
''')
(dev / 'start.sh').write_text('''#!/bin/bash
set -e
ROOT_DIR="$FIXTURE_ROOT"
source "$ROOT_DIR/scripts/dev/lifecycle-lock.sh"
addp_acquire_lifecycle_lock start "$@"
[ "${FAIL_START:-0}" = 0 ] || exit 9
python3 "$FIXTURE_ROOT/start.py" "$@"
''')
(dev / 'start.sh').chmod(0o755)
tools = root / 'tools'
tools.mkdir()
# Never touch host launchd or Docker resources from a test fixture.
for name in ('launchctl', 'docker'):
    path = tools / name
    path.write_text('#!/bin/bash\nexit 1\n')
    path.chmod(0o755)
env = {k: v for k, v in os.environ.items() if not k.startswith('ADDP_LIFECYCLE_')}
env.update(ADDP_DATABASE_RUNTIME_USER='fixture-runtime', ADDP_DATABASE_RUNTIME_PASSWORD='fixture-password',
           FIXTURE_ROOT=str(root), SERVICE_HOST='localhost', MEILISEARCH_PORT='17700', PATH=str(tools) + os.pathsep + env['PATH'])
pids = set()
monitor_stop = threading.Event()
unavailable = []
def monitor():
    while not monitor_stop.is_set():
        for name in ('system', 'manager'):
            try: urllib.request.urlopen(f'http://127.0.0.1:{ports[name]}', timeout=.5)
            except urllib.error.HTTPError: pass
            except OSError as error: unavailable.append((name, str(error)))
        monitor_stop.wait(.02)
def remember():
    for path in list((root / '.dev-pids').glob('*.pid')) + [root / 'frontend-child.pid', root / 'log-receiver.pid']:
        if path.exists(): pids.add(int(path.read_text()))
def ready():
    for name, port in ports.items():
        for _ in range(150):
            try:
                urllib.request.urlopen(f'http://127.0.0.1:{port}', timeout=.2)
            except urllib.error.HTTPError:
                break
            except OSError:
                time.sleep(.02)
            else:
                break
        else:
            raise AssertionError(f'{name} unavailable')
def snapshot():
    return {p.name: p.read_text() for p in (root / '.dev-pids').glob('*.pid')}
def require_alive(name, state, operation, result):
    pid = int(state[name + '.pid'])
    try:
        os.kill(pid, 0)
    except OSError as error:
        # Keep the survival assertion strict, but retain the missing process and
        # bounded fixture evidence instead of an anonymous ProcessLookupError.
        known = sorted(pids | {int(value) for value in state.values()})
        processes = subprocess.run(
            ['ps', '-p', ','.join(map(str, known)), '-o', 'pid=,ppid=,stat=,etime=,args='],
            capture_output=True, text=True, timeout=5,
        )
        raise AssertionError('unselected fixture process unavailable', {
            'name': name, 'pid': pid, 'errno': error.errno, 'operation': operation,
            'snapshot': state, 'processes': processes.stdout[-16384:],
            'process_stderr': (root / 'process-stderr.log').read_text()[-16384:],
            'stdout': result.stdout[-16384:], 'stderr': result.stderr[-16384:],
        }) from error
try:
    subprocess.run(['bash', str(dev / 'start.sh'), '-system', '-manager', '-asset', '-quality', '-meta', '-transfer'], env=env, check=True)
    remember()
    receipts = {name: root / ('listening-port-' + name) for name in variables}
    for _ in range(150):
        if all(path.is_file() for path in receipts.values()):
            break
        time.sleep(.02)
    else:
        missing = [name for name, path in receipts.items() if not path.is_file()]
        raise AssertionError(('fixture listeners did not bind', missing, (root / 'process-stderr.log').read_text()))
    ports = {name: int(path.read_text()) for name, path in receipts.items()}
    config.write_text(json.dumps(ports))
    (root / '.dev-state/ports.env').write_text(''.join(f'{variables[name]}={port}\n' for name, port in ports.items()))
    ready()
    (root / 'manager/frontend/node_modules/.vite').mkdir(parents=True)
    marker = root / 'manager/frontend/node_modules/.vite/keep'
    marker.write_text('keep')
    before = snapshot()
    watcher = threading.Thread(target=monitor)
    watcher.start()
    # Swagger failure and invalid parameters must leave ALL existing processes in place.
    for args, extra in ((['-all'], {'ADDP_DATABASE_RUNTIME_PASSWORD': ''}),
                        (['-system'], {'ADDP_DATABASE_RUNTIME_USER': ''}), (['-asset'], {'FAIL_SWAGGER': '1'}), (['-asset', '-all'], {}), (['-bogus'], {}),
                        (['-quality'], {'ADDP_DEV_QUALITY_WORKER_REPLICAS':'3'}),
                        (['-transfer'], {'ADDP_DEV_TRANSFER_BOUNDED_WORKER_REPLICAS':'3'}),
                        (['-transfer'], {'ADDP_DEV_TRANSFER_CONTINUOUS_WORKER_REPLICAS':'2','TRANSFER_CONTINUOUS_WORKER_INSTANCE_ID':'fixed'})):
        result = subprocess.run(['bash', str(dev / 'restart.sh'), *args], env=dict(env, **extra), capture_output=True, text=True)
        assert result.returncode != 0, result.stdout + result.stderr
        if 'ADDP_DATABASE_RUNTIME_USER' in extra or 'ADDP_DATABASE_RUNTIME_PASSWORD' in extra:
            assert 'ADDP_DATABASE_RUNTIME_PASSWORD' in result.stderr, result.stderr
            assert 'fixture-password' not in result.stderr
        assert snapshot() == before, 'preflight failure stopped existing services'
        ready()
    for args, selected in ((['-asset', '-asset'], {'asset', 'asset-frontend'}),
                           (['-quality', '-meta'], {'quality', 'quality-worker-1', 'quality-worker-2', 'meta', 'meta-worker-1', 'meta-worker-2'}),
                           (['-transfer'], {'transfer', 'transfer-bounded-worker-1', 'transfer-bounded-worker-2', 'transfer-continuous-worker-1', 'transfer-continuous-worker-2'})):
        before = snapshot()
        if 'asset' in selected:
            # A stale selected PID referencing another live module must never kill that module.
            (root / '.dev-pids/asset.pid').write_text(before['manager.pid'])
        old_child = int((root / 'frontend-child.pid').read_text())
        result = subprocess.run(['bash', str(dev / 'restart.sh'), *args], env=env, capture_output=True, text=True, timeout=30)
        remember()
        assert result.returncode == 0, result.stdout + result.stderr
        after = snapshot()
        for name in names:
            if name in selected:
                assert before[name + '.pid'] != after[name + '.pid'], f'{name} was not restarted'
            else:
                assert before[name + '.pid'] == after[name + '.pid'], f'{name} PID changed'
                require_alive(name, after, args, result)
        if 'asset' in selected:
            assert (root / 'stopped-asset-frontend').is_file(), (
                'frontend shutdown marker missing',
                {'child_pid': old_child, 'ports': ports, 'before': before, 'after': after,
                 'stdout': result.stdout, 'stderr': result.stderr,
                 'process_stderr': (root / 'process-stderr.log').read_text()},
            )
            assert (root / 'stopped-asset-frontend').read_text() == str(old_child), 'frontend listener child was not terminated'
            assert not (root / 'receiver-signalled').exists(), 'backend log receiver was terminated before EOF'
            assert (root / 'drained-asset').read_text() == 'final deregistration log', 'shutdown log was not drained'
        assert marker.read_text() == 'keep', 'unselected frontend cache removed'
        ready()
        assert not (root / '.dev-state/lifecycle.lock').exists(), 'restart leaked lifecycle lock'
    before = snapshot()
    result = subprocess.run(['bash', str(dev / 'restart.sh'), '-asset'], env=dict(env, FAIL_START='1'), capture_output=True, text=True, timeout=30)
    remember()
    assert result.returncode != 0, result.stdout + result.stderr
    after = snapshot()
    for name in names:
        if name in ('asset', 'asset-frontend'): continue
        assert after[name + '.pid'] == before[name + '.pid'], 'start failure stopped unrelated module'
        require_alive(name, after, ['-asset', 'FAIL_START=1'], result)
    assert not unavailable, ('other services were unavailable during restart', unavailable)
finally:
    monitor_stop.set()
    if 'watcher' in locals(): watcher.join()
    remember()
    for pid in pids:
        try: os.kill(pid, signal.SIGTERM)
        except ProcessLookupError: pass
print('PASS: scoped restart preserves other PIDs/HTTP/cache; selected Worker/frontend child exit; preflight failures preserve services')
PY
}

test_restart_preserves_cache_and_batches_swagger() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import os
from pathlib import Path
import shutil
import subprocess
import sys

repository, temporary = map(Path, sys.argv[1:])
runtimes = ('spark-workflow', 'geopython-workflow', 'pointcloud-workflow', 'document-workflow', 'model3d-workflow', 'ai-workflow',
            'math-workflow', 'supermap-workflow', 'jupyter', 'copilot', 'agent', 'duckdb')
cases = [(name, args, failure) for name, args, failure in (
    ('all', ['-all'], ''), ('default', [], ''),
    ('cdc-default-missing', [], 'cdc-missing'), ('cdc-all-missing', ['-all'], 'cdc-missing'),
    ('cdc-transfer-invalid-mode', ['-transfer'], 'cdc-mode'),
    ('cdc-manager-empty', ['-system', '-manager'], 'cdc-empty'),
    ('cdc-gateway-missing', ['-gateway'], 'cdc-missing'),
    ('cdc-hosted-transfer', ['-transfer'], ''),
    ('selected', ['-system', '-asset', '-meta'], ''), ('single', ['-system'], ''),
    ('mixed', ['-system', '-pointcloud-workflow', '-pointcloud-workflow'], ''),
    ('ai-missing', ['-ai-workflow'], 'ai-missing'),
    ('ai-short', ['-ai-workflow', '-system'], 'ai-short'),
    ('ai-short-all', ['-all'], 'ai-short'),
    ('runtime-union', ['-pointcloud-workflow', '-document-workflow'], ''),
    ('python-union', ['-copilot', '-agent', '-copilot'], ''),
    ('python-mixed', ['-system', '-copilot'], ''),
    ('knowledge', ['-knowledge'], ''),
    ('knowledge-missing', ['-knowledge'], 'knowledge-missing'),
    ('python-swagger-failure', ['-copilot'], 'swagger'),
    ('python-coverage-failure', ['-agent'], 'coverage'),
    ('swagger-failure', ['-all'], 'swagger'), ('swagger-failure-single', ['-system'], 'swagger'),
    ('swagger-failure-legacy-override', ['-all'], 'swagger'),
    ('coverage-failure', ['-all'], 'coverage'), ('coverage-failure-single', ['-system'], 'coverage'),
    ('coverage-failure-selected', ['-system', '-asset', '-meta'], 'coverage'),
    ('coverage-error', ['-all'], 'coverage-error'), ('coverage-error-single', ['-system'], 'coverage-error'),
    ('stop-failure-all', ['-all'], 'stop'),
)]
for runtime in runtimes:
    cases += [(runtime, ['-' + runtime], ''),
              (runtime + '-stop-failure', ['-' + runtime], 'stop'),
              (runtime + '-prepare-failure', ['-' + runtime], runtime)]
for runtime in (*runtimes[:6], 'agent', 'copilot', 'knowledge'):
    cases.append((runtime + '-prepare-failure-all', ['-all'], runtime))

for name, args, failure in cases:
    root = temporary / ('restart-' + name)
    dev = root / 'scripts/dev'
    dev.mkdir(parents=True)
    (root / 'scripts/utils').mkdir()
    shutil.copy2(repository / '.node-version', root / '.node-version')
    shutil.copy2(repository / 'scripts/utils/node-runtime.sh', root / 'scripts/utils/node-runtime.sh')
    for filename in ('restart.sh', 'lifecycle-lock.sh', 'node-dependencies.sh', 'jupyter-env.sh', 'worker-units.sh', 'process-metrics-launch.py'):
        shutil.copy2(repository / 'scripts/dev' / filename, dev / filename)
    shutil.copy2(repository / 'scripts/utils/private-state.py', root / 'scripts/utils/private-state.py')
    all_modules = args in ([], ['-all'])
    selects_transfer = all_modules or any(arg in ('-transfer', '-manager', '-gateway') for arg in args)
    if selects_transfer and failure != 'cdc-missing' and name != 'cdc-hosted-transfer':
        secret = root / '.dev-state/transfer-continuous-worker.key'
        secret.parent.mkdir()
        secret.touch(mode=0o600)
        if failure != 'cdc-empty':
            secret.write_text('disposable-continuous-worker-fixture\n')
        if failure == 'cdc-mode':
            secret.chmod(0o644)
    with (dev/'lifecycle-lock.sh').open('a') as helper:
        helper.write("""
addp_prepare_python_backend() {
  local runtime="$2"
  if printenv FIXTURE_SERVICE_CLIENT_SECRET >/dev/null; then return 17; fi
  echo "backend-prepare $runtime" >> "$FIXTURE_ROOT/events"
  [ ! -f "$FIXTURE_ROOT/$runtime.active" ] || return 8
  [ "$FAIL_PHASE" != "$runtime" ] || return 9
  echo "backend-sync $runtime" >> "$FIXTURE_ROOT/events"
}
""")
    (dev / 'platform-database.sh').write_text('addp_dev_select_database() { :; }\n')
    (dev / 'ports.sh').write_text('addp_dev_load_saved_ports() { :; }\naddp_dev_check_restart_frontends() { :; }\n')
    (root / '.env').write_text('ADDP_HOST_NODE_NAME=fixture-host-node\nADDP_HOST_NODE_IPS=192.0.2.7,2001:db8::1\n')
    infra = root / 'scripts/infra'
    infra.mkdir(parents=True)
    (infra / 'ports.sh').write_text('addp_infra_ready() { return 0; }\naddp_infra_read_actual_ports() { :; }\n')

    def script(relative, body):
        path = root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text('#!/bin/bash\nset -e\n' + body)
        path.chmod(0o755)

    # Every Runtime starts active with changed dependency inputs. Preparation must
    # reject mutation until the shared stop entry removes its active marker.
    for runtime in runtimes:
        (root / (runtime + '.active')).touch()
        function = 'addp_prepare_' + runtime.replace('-', '_')
        script('scripts/dev/' + runtime + '.sh', f'''
{function}() {{
  echo "prepare {runtime}" >> "$FIXTURE_ROOT/events"
  [ ! -f "$FIXTURE_ROOT/{runtime}.active" ] || {{ echo 'active dependency drift' >&2; return 8; }}
  [ "$FAIL_PHASE" != '{runtime}' ] || return 9
  echo "sync {runtime}" >> "$FIXTURE_ROOT/events"
}}
''')
    script('tools/pkill', 'echo "pkill $*" >> "$FIXTURE_ROOT/events"\n')
    script('tools/go', 'echo "$*" >> "$FIXTURE_ROOT/go-calls"\n')
    script('scripts/dev/stop.sh', '''
ROOT_DIR="$FIXTURE_ROOT"
source "$ROOT_DIR/scripts/dev/lifecycle-lock.sh"
addp_acquire_lifecycle_lock stop "$@"
echo "stop $*" >> "$ROOT_DIR/events"
[ "$FAIL_PHASE" != stop ] || exit 6
if [ $# -eq 0 ]; then rm -f "$ROOT_DIR/"*.active; else
  for arg in "$@"; do rm -f "$ROOT_DIR/${arg#-}.active"; done
fi
''')
    script('scripts/dev/start.sh', '''
ROOT_DIR="$FIXTURE_ROOT"
source "$ROOT_DIR/scripts/dev/lifecycle-lock.sh"
addp_acquire_lifecycle_lock start "$@"
[ "$FIXTURE_SERVICE_CLIENT_SECRET" = synthetic ]
[ -z "${ADDP_ONLINE_TEST_USER_ACCESS_TOKEN+x}${ADDP_TEST_MYSQL_DSN+x}" ]
[ "$ADDP_ONLINE_ENV_FILE" = /fixture/online.env ]
[ "$ADDP_ONLINE_SECRET_DIR" = /fixture/private ]
[ "$ADDP_HOST_NODE_NAME" = fixture-host-node ]
[ "$ADDP_HOST_NODE_IPS" = '192.0.2.7,2001:db8::1' ]
echo "start $*" >> "$ROOT_DIR/events"
if [ $# -eq 0 ]; then set -- $FIXTURE_RUNTIMES; fi
for arg in "$@"; do
  runtime="${arg#-}"
  if [ -f "$ROOT_DIR/scripts/dev/$runtime.sh" ]; then
    source "$ROOT_DIR/scripts/dev/$runtime.sh"
    "addp_prepare_${runtime//-/_}"
    echo "launch $runtime" >> "$ROOT_DIR/events"
  fi
done
''')
    script('scripts/swagger/gen-swagger.sh', '''
[ -z "${FIXTURE_SERVICE_CLIENT_SECRET+x}" ]
echo "generate $*" >> "$FIXTURE_ROOT/events"
[ "$FAIL_PHASE" != swagger ] || exit 7
echo generated >> "$FIXTURE_ROOT/events"
''')
    script('scripts/swagger/check-route-coverage.sh', '''
[ -z "${FIXTURE_SERVICE_CLIENT_SECRET+x}" ]
echo "coverage $*" >> "$FIXTURE_ROOT/events"
case "$FAIL_PHASE" in coverage) exit 1;; coverage-error) exit 2;; esac
''')
    sources = []
    for module in ('system/backend', 'asset/backend', 'meta/backend', 'common', 'gateway'):
        source = root / module / 'source.go'
        source.parent.mkdir(parents=True, exist_ok=True)
        source.write_text('package fixture\n')
        os.utime(source, (1_600_000_000, 1_600_000_000))
        sources.append(source)
    bins = root / '.dev-bins'
    bins.mkdir()
    for binary in ('system', 'asset', 'meta', 'meta-worker', 'gateway'):
        (bins / ('addp-' + binary)).write_text('old binary')
    env = {k: v for k, v in os.environ.items() if not k.startswith('ADDP_LIFECYCLE_')}
    env.pop('TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET', None)
    env['ADDP_ONLINE_HOSTED'] = '1' if name == 'cdc-hosted-transfer' else '0'
    env.update(ADDP_DEV_KNOWLEDGE_ENABLED='true' if failure == 'knowledge-missing' else 'false', KNOWLEDGE_DSN='',
               ADDP_DATABASE_RUNTIME_USER='fixture-runtime', ADDP_DATABASE_RUNTIME_PASSWORD='fixture-password',
               FIXTURE_SERVICE_CLIENT_SECRET='synthetic', ADDP_ONLINE_HOST='0', PATH=str(root / 'tools') + os.pathsep + env['PATH'], FIXTURE_ROOT=str(root),
               AI_WORKFLOW_SERVICE_CLIENT_SECRET={'ai-missing': '', 'ai-short': 'short-fixture'}.get(failure, 'x'*32),
               ADDP_ONLINE_TEST_USER_ACCESS_TOKEN='fixture', ADDP_TEST_MYSQL_DSN='fixture',
               ADDP_ONLINE_ENV_FILE='/fixture/online.env', ADDP_ONLINE_SECRET_DIR='/fixture/private',
               FIXTURE_RUNTIMES=' '.join(runtimes), FAIL_PHASE=failure,
               ALLOW_SWAGGER_FAILURE='1', SWAGGER_COVERAGE_WARN_ONLY='1',
               MEILISEARCH_PORT='17700', SERVICE_HOST='localhost')
    result = subprocess.run(['bash', str(dev / 'restart.sh'), *args], env=env,
                            text=True, capture_output=True, timeout=30)
    assert (result.returncode != 0) == bool(failure), (name, result.stdout + result.stderr)
    assert not (root / 'go-calls').exists(), 'restart must not clear the global Go cache'
    assert all(p.stat().st_mtime_ns == 1_600_000_000_000_000_000 for p in sources), 'source timestamps changed'
    if failure == 'knowledge-missing':
        assert 'KNOWLEDGE_DSN' in result.stderr and not (root / 'events').exists(), (name, result.stderr)
        continue
    if failure in ('ai-missing', 'ai-short'):
        assert 'AI_WORKFLOW_SERVICE_CLIENT_SECRET' in result.stderr, (name, result.stderr)
        assert 'short-fixture' not in result.stdout + result.stderr
        assert not (root / 'events').exists(), (name, 'restart stopped services before validating AI identity')
        assert all((root / (runtime + '.active')).exists() for runtime in runtimes)
        continue
    if failure.startswith('cdc-'):
        assert '.dev-state/transfer-continuous-worker.key' in result.stderr, (name, result.stderr)
        assert 'disposable-continuous-worker-fixture' not in result.stderr, name
        assert not (root / 'events').exists(), (name, 'stop or preparation was called')
        assert all((root / (runtime + '.active')).exists() for runtime in runtimes), name
        assert not (root / '.dev-state/lifecycle.lock').exists(), name
        continue
    events = (root / 'events').read_text().splitlines()
    selected = list(dict.fromkeys(arg[1:] for arg in args)) if not all_modules else list(runtimes)
    swagger = 'all' if all_modules else ' '.join(module for module in selected if module in ('system', 'asset', 'meta', 'transfer'))
    stop = 'stop ' + ('' if all_modules else ' '.join('-' + module for module in selected))
    expected = []
    failed = False
    def event(value, phase=''):
        global failed
        if failed: return
        expected.append(value)
        if phase and phase == failure: failed = True
    def backend(owner):
        event('backend-prepare ' + owner, owner)
        event('backend-sync ' + owner)
    def docs(target):
        event('generate ' + target, 'swagger')
        event('generated')
        event('coverage ' + target, failure if failure in ('coverage', 'coverage-error') else '')
    if all_modules:
        event(stop, 'stop')
        for owner in ('agent', 'copilot', 'knowledge'): backend(owner)
        docs('all')
    else:
        if swagger: docs(swagger)
        event(stop, 'stop')
        py = [owner for owner in selected if owner in ('agent', 'copilot', 'knowledge')]
        for owner in py: backend(owner)
        if py: docs(' '.join(py))
    event('start ' + ('' if all_modules else ' '.join('-' + module for module in selected)))
    for runtime in selected:
        if runtime not in runtimes: continue
        event('prepare ' + runtime, runtime)
        event('sync ' + runtime)
        event('launch ' + runtime)
    assert events == expected, (name, events, expected)
    stopped = any(e == stop for e in expected) and failure != 'stop'
    for runtime in runtimes:
        assert (root / (runtime + '.active')).exists() == (not (stopped and runtime in selected)), (name, runtime)
    for binary in ('system', 'asset', 'meta', 'meta-worker', 'gateway'):
        assert (bins / ('addp-' + binary)).read_text() == 'old binary'
    assert not (root / '.dev-state/lifecycle.lock').exists(), 'restart leaked its lock'
print('PASS: full/scoped restart stops before dependency sync; stop/prepare failures, deduplication, cache and unrelated runtimes')
print('PASS: invalid native CDC credentials prevent stop; Hosted and unrelated scopes proceed without a native key')
PY
}

test_stop_keeps_system_available_for_deregistration() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import os
from pathlib import Path
import shutil
import subprocess
import sys

repository, temporary = map(Path, sys.argv[1:])
registry = subprocess.check_output(
    ['bash', '-c', 'source "$1"; addp_dev_port_specs', '_', str(repository / 'scripts/dev/ports.sh')],
    text=True,
)
port_specs = [entry.split() for entry in registry.splitlines()]
assert ['gateway-published', 'GATEWAY_PUBLISHED_PORT', '8046'] in port_specs, port_specs
port_variables = {variable for _, variable, _ in port_specs}
ports_by_name = {name: port for name, _, port in port_specs}
manager_ports = [ports_by_name[name] for name in ('manager', 'manager-frontend', 'raster-mosaic-runtime')]
for mode in ('pid', 'drain', 'worker-timeout', 'continuous', 'reused', 'manager-reused', 'listeners', 'launchd', 'launchd-failure', 'scoped-launchd', 'scoped-scan-failure'):
    root = temporary / ('stop-order-' + mode)
    (root / 'scripts/dev').mkdir(parents=True)
    (root / 'scripts/utils').mkdir()
    (root / 'scripts/utils/colors.sh').write_text('YELLOW= RED= GREEN= NC=\n')
    for name in ('deployment-inventory.py','metrics-project.py'):
        shutil.copy2(repository / 'scripts/utils' / name, root / 'scripts/utils' / name)
    for name in ('stop.sh', 'ports.sh', 'lifecycle-lock.sh'):
        shutil.copy2(repository / 'scripts/dev' / name, root / 'scripts/dev' / name)
    (root / '.dev-pids').mkdir()
    for pid in (101, 102, 103, 105):
        (root / str(pid)).touch()
    if mode != 'listeners':
        for name, pid in (('system', 101), ('meta-worker', 102), ('manager', 103)):
            (root / '.dev-pids' / (name + '.pid')).write_text(str(pid))
    else:
        # Workers without listeners still use their PID file.
        (root / '.dev-pids/meta-worker.pid').write_text('102')
    if mode == 'launchd':
        (root / '.dev-pids/meta-worker.pid').unlink()
    hooks = root / 'hooks.sh'
    hooks.write_text(r'''
uname() { printf 'Darwin\n'; }
ticks=0
sleep() {
  [ "$1" = 0.5 ] || return 0
  ticks=$((ticks+1))
  if [[ "$FIXTURE_MODE" = drain || "$FIXTURE_MODE" = manager-reused ]] && [ "$ticks" = 42 ] && [ -f "$FIXTURE_ROOT/102" ]; then
    finish_module 102
  fi
}
ps() {
  [ "$1" != -axo ] || return 0
  [ -f "$FIXTURE_ROOT/$2" ] || return 1
  if [[ " $* " == *" -o lstart= "* ]]; then
    if [[ ( "$FIXTURE_MODE:$2" = reused:102 || "$FIXTURE_MODE:$2" = manager-reused:103 ) && "$ticks" -ge 10 ]]; then echo replacement; else echo original; fi
  fi
  if [[ " $* " == *" -o command= "* ]]; then
    case "$2" in
      101)
        if [ "$FIXTURE_MODE" = listeners ]; then
          printf '%s/.dev-bins/addp-system\n' "$FIXTURE_ROOT"
        else
          printf '.dev-bins/addp-system\n'
        fi ;;
      102)
        if [ "$FIXTURE_MODE" = continuous ]; then printf './.dev-bins/addp-transfer-continuous-worker\n'
        else printf '%s/.dev-bins/addp-meta-worker\n' "$FIXTURE_ROOT"; fi ;;
      105) printf './.dev-bins/addp-manager --fixture\n' ;;
      202) printf '/other-workspace/server\n' ;;
      *) printf '%s/.dev-bins/addp-manager\n' "$FIXTURE_ROOT" ;;
    esac
  fi
}
lsof() {
  if [[ " $* " == *" -d cwd "* ]]; then
    if [ "$4" = 202 ]; then printf 'n/other-workspace\n'; else printf 'n%s\n' "$FIXTURE_ROOT"; fi
  else
    echo "$*" >> "$FIXTURE_ROOT/scans"
    if [ "$FIXTURE_MODE" = scoped-scan-failure ]; then
      echo 'fixture listener query failed' >&2
      return 2
    fi
    if [ "$FIXTURE_MODE" = scoped-launchd ]; then
      printf 'p103\np202\np303\n'
      return
    fi
    # Duplicate owned listeners, a foreign listener and an exited listener.
    printf 'p101\np103\np105\np105\np202\np303\n'
  fi
}
finish_module() {
  [ -f "$FIXTURE_ROOT/101" ] || echo unavailable >> "$FIXTURE_ROOT/failures"
  echo "deregister $1" >> "$FIXTURE_ROOT/events"
  rm -f "$FIXTURE_ROOT/$1"
}
kill() {
  local pid="${@: -1}"
  echo "signal $*" >> "$FIXTURE_ROOT/events"
  if [[ "$pid" = 103 && "$1" = -TERM ]]; then echo "manager-term $ticks" >> "$FIXTURE_ROOT/events"; fi
  if [[ "$1" = -KILL ]]; then echo "force $pid $ticks" >> "$FIXTURE_ROOT/events"; fi
  if [[ "$pid" = 102 && "$1" = -TERM ]]; then
    case "$FIXTURE_MODE" in drain|worker-timeout|continuous|reused|manager-reused) return 0 ;; esac
  fi
  if [ "$pid" = 101 ]; then
    for dependent in 102 103 105; do
      [ ! -f "$FIXTURE_ROOT/$dependent" ] || echo premature >> "$FIXTURE_ROOT/failures"
    done
    [ -f "$FIXTURE_ROOT/runtime-stopped" ] || echo runtime-premature >> "$FIXTURE_ROOT/failures"
    rm -f "$FIXTURE_ROOT/101"
  elif [ "$pid" = 103 ] && [ "$1" != '-KILL' ]; then
    # A module can exceed the grace period; it must be forced before System.
    echo slow >> "$FIXTURE_ROOT/events"
  elif [ "$1" = '-KILL' ]; then
    rm -f "$FIXTURE_ROOT/$pid"
  else
    finish_module "$pid"
  fi
}
launchctl() {
  case "$1" in
    list)
      case "$FIXTURE_MODE" in launchd*|scoped-launchd) printf '101 0 com.addp.codex.system\n102 0 com.addp.codex.worker\n103 0 com.addp.codex.manager\n202 0 com.addp.codex.foreign\n';; esac ;;
    print)
      case "$2" in
        *.system) [ -f "$FIXTURE_ROOT/101" ] && printf '%s/.dev-bins/addp-system\n' "$FIXTURE_ROOT" ;;
        *.worker) [ -f "$FIXTURE_ROOT/102" ] && printf '%s/.dev-bins/addp-meta-worker\n' "$FIXTURE_ROOT" ;;
        *.manager) [ -f "$FIXTURE_ROOT/103" ] && printf '%s/.dev-bins/addp-manager\n' "$FIXTURE_ROOT" ;;
        *.foreign) printf '/other-workspace/server\n' ;;
      esac ;;
    bootout)
      echo "bootout $2" >> "$FIXTURE_ROOT/events"
      case "$2" in
        *.system) kill 101 ;;
        *.worker) [ "$FIXTURE_MODE" != launchd-failure ] || return 1 ;;
        *.manager) kill 103 ;;
        *) echo foreign >> "$FIXTURE_ROOT/failures" ;;
      esac ;;
  esac
}
docker() {
  [ "$FIXTURE_MODE" != scoped-launchd ] || echo docker-unselected >> "$FIXTURE_ROOT/failures"
  case "$1" in
    inspect)
      [ "${@: -1}" = supermap-workflow-engine ] || return 1
      printf 'addp-runtimes|supermap-workflow-engine|%s\n' "$FIXTURE_ROOT" ;;
    stop)
      [ -f "$FIXTURE_ROOT/101" ] || echo container-unavailable >> "$FIXTURE_ROOT/failures"
      echo "docker $*" >> "$FIXTURE_ROOT/events"
      touch "$FIXTURE_ROOT/runtime-stopped" ;;
    rm)
      [ -f "$FIXTURE_ROOT/runtime-stopped" ] || echo container-force >> "$FIXTURE_ROOT/failures"
      echo "docker $*" >> "$FIXTURE_ROOT/events" ;;
  esac
}
''')
    (root / '202').touch()
    env = {k: v for k, v in os.environ.items() if not k.startswith('ADDP_LIFECYCLE_') and k not in port_variables}
    env.update(BASH_ENV=str(hooks), FIXTURE_ROOT=str(root), FIXTURE_MODE=mode)
    args = ['-manager'] if mode.startswith('scoped-') else []
    result = subprocess.run(['bash', str(root / 'scripts/dev/stop.sh'), *args],
                            env=env, capture_output=True, text=True, timeout=15)
    assert (result.returncode != 0) == (mode in ('launchd-failure', 'scoped-scan-failure', 'reused', 'manager-reused')), result.stdout + result.stderr
    assert not (root / 'failures').exists(), (mode, (root / 'failures').read_text(), result.stdout)
    if mode == 'scoped-scan-failure':
        assert not (root / 'events').exists(), 'listener scan failure stopped services'
        for name in ('system', 'meta-worker', 'manager'): assert (root / '.dev-pids' / (name + '.pid')).exists()
        assert not (root / '.dev-state/lifecycle.lock').exists()
        continue
    events = (root / 'events').read_text().splitlines()
    if mode == 'launchd-failure':
        assert not any('codex.manager' in event or 'codex.system' in event or event.startswith('signal ') for event in events), events
        assert (root / '.dev-pids/meta-worker.pid').exists()
        continue
    if mode == 'manager-reused':
        assert 'deregister 102' in events and 'signal -TERM 103' not in events and (root / '103').exists(), events
        assert (root / '.dev-pids/manager.pid').exists() and 'signal -TERM 101' not in events, events
        continue
    if mode == 'reused':
        assert 'signal -TERM 103' not in events and 'signal -TERM 105' not in events, events
        assert 'signal -KILL 102' not in events and (root / '102').exists(), events
        assert (root / '.dev-pids/meta-worker.pid').exists(), events
        assert 'signal -TERM 101' not in events and '拒绝强制停止' in result.stderr, events
        continue
    if mode == 'scoped-launchd':
        for pid in (101, 102, 105): assert (root / str(pid)).exists(), ('unselected process stopped', pid, events)
        for name in ('system', 'meta-worker'): assert (root / '.dev-pids' / (name + '.pid')).exists()
        assert not (root / '.dev-pids/manager.pid').exists()
        assert [event for event in events if event.startswith('bootout ')] == ['bootout gui/' + str(os.getuid()) + '/com.addp.codex.manager'], events
    else:
        assert 'deregister 105' in events, events
        if mode == 'continuous':
            assert 'force 102 20' in events, events
        elif mode == 'worker-timeout':
            assert 'force 102 60' in events, events
        else:
            assert 'deregister 102' in events and 'signal -KILL 102' not in events, events
        if mode != 'continuous':
            drained = events.index('force 102 60' if mode == 'worker-timeout' else 'deregister 102')
            assert drained < events.index('signal -TERM 103') and drained < events.index('signal -TERM 105'), events
            if mode == 'launchd':
                assert drained < events.index('bootout gui/' + str(os.getuid()) + '/com.addp.codex.manager'), events
        if mode in ('drain', 'worker-timeout', 'continuous'):
            start = {'drain': 42, 'worker-timeout': 60, 'continuous': 0}[mode]
            assert f'manager-term {start}' in events and f'force 103 {start + 10}' in events, events
    assert any(event == 'signal -KILL 103' for event in events), events
    assert sum('105' in event and event.startswith('signal ') for event in events) == (0 if mode == 'scoped-launchd' else 1), events
    assert (root / '202').exists(), 'foreign listener was terminated'
    scans = (root / 'scans').read_text().splitlines()
    assert len(scans) == 1 and '-sTCP:LISTEN' in scans[0] and '-Fp' in scans[0], scans
    expected_ports = manager_ports if mode == 'scoped-launchd' else list(ports_by_name.values())
    assert [arg for arg in scans[0].split() if arg.startswith('-iTCP:')] == ['-iTCP:' + ','.join(expected_ports)], scans
    assert not (root / '.dev-state/lifecycle.lock').exists(), 'stop leaked lifecycle lock'
print('PASS: System stops last; deregistration, bounded TERM/KILL, Runtime, launchd and foreign listeners')
PY
}


test_start_reuses_healthy_core_infra() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
from pathlib import Path
import os
import subprocess
import sys

root, temporary = map(Path, sys.argv[1:])
source = (root / 'scripts/dev/start.sh').read_text()
start = source.index('\n# 1. 启动基础设施\n')
end = source.index('\nif [ "${ADDP_ONLINE_HOST:-0}" != 1 ]', start)
phase = source[start:end]
for logs, metrics in [('false', 'false'), ('true', 'false'), ('false', 'true'), ('true', 'true')]:
    for mode in ['healthy', 'observability-down', 'invalid-logs', 'invalid-metrics', 'cold', 'core-failed']:
        workspace = temporary / f'infra-reuse-{logs}-{metrics}-{mode}'
        scripts = workspace / 'scripts/infra'
        scripts.mkdir(parents=True)
        calls = workspace / 'infra-up-calls'
        (scripts / 'ports.sh').write_text(f'''
source "{root}/scripts/utils/observability-env.sh"
addp_infra_ready() {{
  if [ "${{1:-all}}" = core ]; then
    [[ "$MODE" != cold && "$MODE" != core-failed ]]
  else
    [[ "$MODE" != observability-down ]] || {{ ! addp_runtime_logs_enabled && ! addp_metrics_enabled; }}
  fi
}}
addp_runtime_log_preflight() {{ ! addp_runtime_logs_enabled || [[ "$MODE" != invalid-logs ]]; }}
addp_metrics_preflight() {{ ! addp_metrics_enabled || [[ "$MODE" != invalid-metrics ]]; }}
''')
        (scripts / 'up.sh').write_text('''#!/bin/bash
[[ "$ADDP_ONLINE_ENV_FILE" == /fixture/online.env && -z "${ADDP_ONLINE_SECRET_DIR+x}" ]] || exit 1
printf 'up\n' >> "$ROOT_DIR/infra-up-calls"
[[ "$MODE" != core-failed ]]
''')
        environment = {**os.environ, 'ROOT_DIR': str(workspace), 'MODE': mode, 'START_ALL': 'false',
                       'ADDP_OBSERVABILITY_LOGS_ENABLED': logs,
                       'ADDP_OBSERVABILITY_METRICS_ENABLED': metrics}
        result = subprocess.run(['bash', '-c', 'set -euo pipefail\nYELLOW= GREEN= RED= NC=\nexport -n ADDP_ONLINE_ENV_FILE=/fixture/online.env ADDP_ONLINE_SECRET_DIR=/fixture/private\n' + phase +
                                 '\nprintf "optional_result=%s\\n" "$infra_optional_result"\nprintf "optional_failures=%s\\n" "${infra_optional_failures[*]-}"\n'],
                                env=environment, cwd=workspace, capture_output=True, text=True, timeout=5)
        assert calls.exists() == (mode in ['cold', 'core-failed']), (logs, metrics, mode, result.stdout, result.stderr)
        assert result.returncode == (1 if mode == 'core-failed' else 0), (mode, result.stdout, result.stderr)
        if mode != 'core-failed':
            expected = int((mode == 'observability-down' and 'true' in (logs, metrics)) or
                           (mode == 'invalid-logs' and logs == 'true') or
                           (mode == 'invalid-metrics' and metrics == 'true'))
            assert f'optional_result={expected}' in result.stdout, (mode, result.stdout, result.stderr)
            reason = ('日志配置预检' if mode == 'invalid-logs' and logs == 'true' else
                      '指标配置预检' if mode == 'invalid-metrics' and metrics == 'true' else
                      '可选Infra容器健康检查' if mode == 'observability-down' and 'true' in (logs, metrics) else '')
            assert f'optional_failures={reason}\n' in result.stdout, (mode, result.stdout, result.stderr)
print('PASS: healthy core Infra is reused across observability selections and failures; cold startup stays explicit')
PY
}

test_start_loads_runtime_ownership_in_all_profiles() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
from pathlib import Path
import os
import subprocess
import sys

root, temporary = map(Path, sys.argv[1:])
source = (root / 'scripts/dev/start.sh').read_text()
start = source.index('\nADDP_INFRA_PORT_SCOPE=core addp_infra_read_actual_ports\n')
end = source.index('\n# 2. 启动 System Backend', start)
phase = source[start:end]
for online, hosted in [('0', '0'), ('1', '0'), ('1', '1')]:
    workspace = temporary / f'start-ownership-{online}-{hosted}'
    workspace.mkdir()
    environment = {**os.environ, 'ROOT_DIR': str(workspace), 'SCRIPT_DIR': str(root / 'scripts/dev'), 'START_ALL': 'false',
                   'ADDP_ONLINE_HOST': online, 'ADDP_ONLINE_HOSTED': hosted,
                   'POINTCLOUD_WORKFLOW_PORT': '18102', 'ADDP_DEV_PORTS_RESOLVED': ''}
    script = '''
set -euo pipefail
addp_infra_read_actual_ports() { POSTGRES_PORT=25432 REDIS_PORT=26379 MINIO_API_PORT=29000; }
addp_runtime_logs_enabled() { return 0; }
generate_service_urls() { :; }
lsof() { return 1; }
docker() { return 1; }
'''
    script += phase + '''
for helper in addp_dev_remove_owned_container addp_dev_owned_listener addp_dev_resolve_ports; do
  declare -F "$helper" >/dev/null || { echo "missing lifecycle helper: $helper" >&2; exit 1; }
done
addp_dev_remove_owned_container pointcloud-workflow-engine
docker() {
  case "$1" in
    inspect) printf 'addp-runtimes|pointcloud-workflow-engine|%s\\n' "$ROOT_DIR" ;;
    rm) touch "$ROOT_DIR/removed-container" ;;
    *) return 2 ;;
  esac
}
addp_dev_remove_owned_container pointcloud-workflow-engine
[ -f "$ROOT_DIR/removed-container" ]
if [ "$ADDP_ONLINE_HOST" = 1 ]; then
  [ "$POINTCLOUD_WORKFLOW_PORT" = 18102 ]
  [ ! -e "$ROOT_DIR/.dev-state/ports.env" ]
else
  [ "$ADDP_DEV_PORTS_RESOLVED" = 1 ]
  [ -f "$ROOT_DIR/.dev-state/ports.env" ]
fi
'''
    result = subprocess.run(['bash', '-c', script], env=environment, cwd=workspace,
                            capture_output=True, text=True, timeout=15)
    assert result.returncode == 0, (online, hosted, result.stdout, result.stderr)
print('PASS: startup loads Runtime ownership helpers in local and Online profiles without resolving Online ports')
PY
}

test_dev_port_resolution() {
  local workspace="${TEST_ROOT}/dev-ports"
  mkdir -p "$workspace"
  ROOT_DIR="$workspace" PORT_SCRIPT="$PORT_SCRIPT" bash -c '
    set -e
    source "$PORT_SCRIPT"
    addp_dev_port_busy() { [ "$1" = 8000 ] || [ "$1" = 5170 ]; }
    addp_dev_owned_listener() { return 1; }
    addp_dev_resolve_ports >/dev/null
    [ "$GATEWAY_PORT" = 18000 ]
    [ "$CONSOLE_FE_PORT" = 15170 ]
    [ "$PUBLIC_API_URL" = http://localhost:18000 ]
    [ "$CONSOLE_URL" = http://localhost:15170 ]
    [ "$VITE_ADDP_CONSOLE_ORIGIN" = http://localhost:15170 ]
    [[ "$VITE_ADDP_FRONTEND_PORTS" == *"console:15170"* ]]
    [[ "$ALLOWED_ORIGINS" == *"http://localhost:15170"* ]]
    grep -qx "GATEWAY_PORT=18000" "$ROOT_DIR/.dev-state/ports.env"
    # Core and optional Infra mappings are already persisted by start.sh.
    state="$ROOT_DIR/.dev-state/ports.env"
    cat > "$ROOT_DIR/infra.env" <<EOF
POSTGRES_PORT=25432
MEILISEARCH_PORT=17700
MINIO_API_PORT=19000
MINIO_CONSOLE_PORT=19001
INFRA_KAFKA_PORT=19092
REDIS_PORT=26379
FALKORDB_PORT=16479
KAFKA_CONNECT_PORT=18083
KAFKA_CONNECT_JOLOKIA_PORT=18778
PROMETHEUS_PORT=19090
ALLOY_PORT=12345
TRACE_OTLP_PORT=14318
TRACE_QUERY_PORT=14320
EOF
    cat "$ROOT_DIR/infra.env" >> "$state"
    echo "SYSTEM_BACKEND_PORT=28180" >> "$state"
    addp_dev_owned_listener() { [ "$1:$2" = gateway:18000 ]; }
    for pass in 1 2; do
      SYSTEM_BACKEND_PORT=18180 POSTGRES_PORT=15432
      addp_dev_resolve_ports >/dev/null
      [ "$GATEWAY_PORT" = 18000 ]
      [ "$(grep -c "^SYSTEM_BACKEND_PORT=" "$state")" = 1 ]
      grep -qx "SYSTEM_BACKEND_PORT=18180" "$state"
      grep -Fxf "$ROOT_DIR/infra.env" "$state" > "$ROOT_DIR/preserved"
      cmp "$ROOT_DIR/infra.env" "$ROOT_DIR/preserved"
      ( unset POSTGRES_PORT; source "$state"; [ "${POSTGRES_PORT:?}" = 25432 ] )
    done
    cp "$state" "$ROOT_DIR/before-error"
    SYSTEM_BACKEND_PORT=invalid
    if addp_dev_resolve_ports >/dev/null 2>&1; then exit 1; fi
    cmp "$ROOT_DIR/before-error" "$state"
    docker() {
      if [ "$1" = inspect ] && [ "$2" = --format ]; then
        printf "%s\n" "$container_labels"
      elif [ "$1" = rm ]; then
        touch "$ROOT_DIR/removed-container"
      fi
    }
    container_labels="foreign|geopython-workflow-engine|$ROOT_DIR"
    if addp_dev_remove_owned_container geopython-workflow-engine 2>/dev/null; then exit 1; fi
    [ ! -e "$ROOT_DIR/removed-container" ]
    container_labels="addp-runtimes|geopython-workflow-engine|$ROOT_DIR"
    addp_dev_remove_owned_container geopython-workflow-engine
    [ -e "$ROOT_DIR/removed-container" ]
  ' || fail "development port resolution did not propagate or preserve the selected port"
}

test_dev_real_listener_collision() {
  local workspace="${TEST_ROOT}/dev-real-listener-collision"
  mkdir -p "$workspace"
  python3 - "$PORT_SCRIPT" "$workspace" <<'PY'
import os
from pathlib import Path
import socket
import subprocess
import sys

port_script, workspace = sys.argv[1:]
listeners = []
for _ in range(2):
    listener = socket.socket()
    listener.bind(("127.0.0.1", 0))
    listener.listen()
    listeners.append(listener)
gateway_busy, console_busy = (listener.getsockname()[1] for listener in listeners)
environment = dict(os.environ, ROOT_DIR=workspace, PORT_SCRIPT=port_script,
                   GATEWAY_PORT=str(gateway_busy), CONSOLE_FE_PORT=str(console_busy),
                   SERVICE_HOST="localhost", ALLOWED_ORIGINS="")
script = '''
set -euo pipefail
source "$PORT_SCRIPT"
addp_dev_port_specs() {
  printf 'gateway GATEWAY_PORT 8000\\nconsole-frontend CONSOLE_FE_PORT 5170\\n'
}
addp_dev_resolve_ports >/dev/null
printf '%s\\n' "$GATEWAY_PORT" "$CONSOLE_FE_PORT" "$PUBLIC_API_URL" "$CONSOLE_URL" "$VITE_ADDP_FRONTEND_PORTS" "$ALLOWED_ORIGINS"
'''
result = subprocess.run(["bash", "-c", script], env=environment,
                        capture_output=True, text=True, timeout=15)
assert result.returncode == 0, result.stdout + result.stderr
gateway, console, api_url, console_url, frontend_ports, origins = result.stdout.splitlines()
assert 18000 <= int(gateway) < 18100 and int(gateway) != gateway_busy, result.stdout
assert 15170 <= int(console) < 15270 and int(console) != console_busy, result.stdout
assert api_url == f"http://localhost:{gateway}", api_url
assert console_url == f"http://localhost:{console}", console_url
assert frontend_ports == f"console:{console}", frontend_ports
assert f"http://localhost:{console}" in origins.split(","), origins
state = (Path(workspace) / ".dev-state/ports.env").read_text()
assert f"GATEWAY_PORT={gateway}\n" in state, state
assert f"CONSOLE_FE_PORT={console}\n" in state, state
for listener in listeners:
    listener.close()
print("PASS: real TCP listeners trigger free Gateway and Vite ports with propagated origins")
PY
}

test_dev_owned_listener_matches_recorded_pid() {
  local workspace="${TEST_ROOT}/dev-owned-listener"
  mkdir -p "$workspace/.dev-pids"
  ROOT_DIR="$workspace" PORT_SCRIPT="$PORT_SCRIPT" bash -c '
    set -e
    source "$PORT_SCRIPT"
    printf "%s\n" "$$" > "$ROOT_DIR/.dev-pids/system.pid"
    lsof() { printf "%s\n" "$$"; }
    addp_dev_owned_listener system 8180
  ' || fail "development port ownership did not match the recorded listener PID"
}

test_dev_runtime_owned_listeners_match_pidfiles() {
  local workspace="${TEST_ROOT}/dev-runtime-owned-listeners"
  mkdir -p "$workspace/.dev-pids" "$workspace/.dev-state"
  ROOT_DIR="$workspace" PORT_SCRIPT="$PORT_SCRIPT" bash -c '
    set -euo pipefail
    source "$PORT_SCRIPT"
    lsof() { printf "%s\n" "$$"; }
    fixture_jupyter_port=8097
    docker() {
      case "$*" in
        *com.docker.compose.project.working_dir*) echo "addp-runtimes|jupyter-engine|$ROOT_DIR" ;;
        *State.Running*) echo true ;;
        *HostConfig.NetworkMode*) echo addp-network ;;
        "port jupyter-engine 8097/tcp") echo "127.0.0.1:$fixture_jupyter_port" ;;
        *) return 1 ;;
      esac
    }
    ! addp_dev_owned_listener jupyter-api-server 18097 || exit 1
    checked=0
    while read -r name variable preferred; do
      case "$variable" in
        MATH_WORKFLOW_PORT) pidfile=math-workflow-engine ;;
        JUPYTER_API_PORT) pidfile=jupyter-api-server ;;
        MODEL3D_WORKFLOW_PORT) pidfile=model3d-workflow-engine ;;
        SPARK_WORKFLOW_PORT) pidfile=spark-workflow-engine ;;
        GEOPYTHON_WORKFLOW_PORT) pidfile=geopython-workflow-engine ;;
        *) continue ;;
      esac
      printf "%s\n" "$$" > "$ROOT_DIR/.dev-pids/${pidfile}.pid"
      addp_dev_owned_listener "$name" "$preferred"
      printf "%s=%s\n" "$variable" "$((preferred + 10000))" >> "$ROOT_DIR/.dev-state/ports.env"
      checked=$((checked + 1))
    done < <(addp_dev_port_specs)
    [ "$checked" -eq 5 ]
    fixture_jupyter_port=18097
    addp_dev_load_saved_ports
    [ "$MATH_WORKFLOW_PORT" -eq 18089 ]
    [ "$JUPYTER_API_PORT" -eq 18097 ]
    [ "$MODEL3D_WORKFLOW_PORT" -eq 18101 ]
  ' || fail "runtime port ownership did not match the recorded processes or Jupyter container"
}

test_geopython_native_lifecycle() {
  ROOT_DIR="$ROOT_DIR" TEST_ROOT="$TEST_ROOT" python3 - <<'PY_GEO'
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
root = Path(os.environ['ROOT_DIR'])
work = Path(os.environ['TEST_ROOT']) / 'geopython-native'
runtime = work / 'engines/geopython-workflow'
(runtime / 'venv/bin').mkdir(parents=True)
python = runtime / 'venv/bin/python'
python.write_text('#!' + sys.executable + '''
import json, os, sys
from pathlib import Path
work = Path(os.environ['ROOT_DIR'])
if len(sys.argv)>2 and sys.argv[1]=='-c':
    if 'sys.version_info' in sys.argv[2]: sys.exit(int(os.environ.get('FAIL_PYTHON','0')))
    if 'import api_server' in sys.argv[2]: sys.exit(int(os.environ.get('FAIL_IMPORT','0')))
if sys.argv[1:3]==['-m','pip']:
    with (work / 'pip-trace').open('a') as trace:
        trace.write(json.dumps(sys.argv[3:]) + '\\n')
    if os.environ.get('FAIL_GDAL')=='1': sys.exit(1)
    if '--force-reinstall' in sys.argv and os.environ.get('KEEP_BROKEN_BINDING')!='1':
        (work / 'binding-state').write_text('healthy')
    sys.exit(0)
if sys.argv[1]=='-':
    sys.exit(int(os.environ.get('FAIL_DRIVERS','0')) or int((work / 'binding-state').read_text()!='healthy'))
os.execv(sys.executable,[sys.executable]+sys.argv[1:])
''')
python.chmod(0o755)
(work / 'binding-state').write_text('healthy')
(work / 'osgeo').mkdir()
(work / 'osgeo/__init__.py').write_text('''
import os
from pathlib import Path
state = Path(os.environ['ROOT_DIR'], 'binding-state').read_text()
if state == 'missing': raise ModuleNotFoundError("No module named 'osgeo'")
if state == 'unloadable': raise ImportError('Library not loaded: @rpath/libgdal.32.dylib')
if state == 'missing-array': raise ImportError("cannot import name '_gdal_array'")
class gdal:
    @staticmethod
    def VersionInfo(key): return '3.6.2' if state == 'mismatch' else '3.12.1'
ogr = osr = gdal_array = object()
''')
(runtime / 'api_server.py').write_text('''
import http.server, os, sys
assert os.environ['WORKFLOW_BIND_HOST']=='127.0.0.1'
assert os.environ['RUNTIME_HOST']=='localhost'
assert 'GEOPYTHON_WORKFLOW_LOOPBACK_HOST' not in os.environ
if os.environ.get('FAIL_START')=='1': sys.exit(1)
http.server.HTTPServer(('127.0.0.1',int(os.environ['PORT'])),http.server.SimpleHTTPRequestHandler).serve_forever()
''')
(runtime / 'health').write_text('ok')
with socket.socket() as sock:
    sock.bind(('127.0.0.1',0)); port=str(sock.getsockname()[1])
launcher='''
set -euo pipefail
source "$SOURCE_ROOT/scripts/dev/ports.sh"
source "$SOURCE_ROOT/scripts/dev/geopython-workflow.sh"
addp_geopython_native_environment() { unset GEOPYTHON_WORKFLOW_LOOPBACK_HOST; }
addp_prepare_gdal_arrow_dependencies() {
  [ "$1" = "$ROOT_DIR/engines/geopython-workflow" ] && [ "$3" = "$ROOT_DIR/common-python" ] || return 2
  echo sync >> "$ROOT_DIR/trace"
  [ "${FAIL_SYNC:-0}" = 0 ] || return 1
  addp_prepare_gdal_binding "$1/venv/bin/python" GeoPython
}
addp_with_python_dependency_lock() { shift; "$@"; }
gdal-config() { echo 3.12.1; }
addp_prepare_geopython_workflow
addp_launch_geopython_workflow
pid=$(cat "$ROOT_DIR/.dev-pids/geopython-workflow-engine.pid")
trap 'kill -TERM "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true' EXIT
addp_dev_owned_listener geopython-workflow-engine "$GEOPYTHON_WORKFLOW_PORT"
'''
env=dict(os.environ,SOURCE_ROOT=str(root),ROOT_DIR=str(work),GEOPYTHON_WORKFLOW_PORT=port,
         GEOPYTHON_WORKFLOW_LOOPBACK_HOST='container-only.invalid',PYTHONPATH=str(work))
# The user's Conda-first shell must select the same GDAL toolchain as a clean shell.
brew_root = work / 'homebrew'
conda = work / 'conda'
for folder in ('gdal/bin', 'gdal/share/gdal', 'pkgconf/bin', 'proj/lib/pkgconfig', 'proj/share/proj', 'mdbtools/lib/odbc'):
    (brew_root / folder).mkdir(parents=True)
(conda / 'bin').mkdir(parents=True)
(brew_root / 'proj/share/proj/proj.db').touch()
(brew_root / 'proj/lib/pkgconfig/proj.pc').touch()
(brew_root / 'mdbtools/lib/odbc/libmdbodbc.dylib').touch()
tools = {
    brew_root / 'gdal/bin/gdal-config': 'case "$1" in --version) echo 3.12.1;; --datadir) echo "$FAKE_BREW_ROOT/gdal/share/gdal";; esac',
    brew_root / 'pkgconf/bin/pkg-config': '[ "$*" = "--variable=datadir $FAKE_BREW_ROOT/proj/lib/pkgconfig/proj.pc" ] || exit 2; echo "$FAKE_BREW_ROOT/proj/share/proj"',
    conda / 'bin/gdal-config': 'echo conda >> "$ROOT_DIR/conda-trace"; case "$1" in --version) echo 3.6.2;; --datadir) echo "$FAKE_BREW_ROOT/gdal/share/gdal";; esac',
    conda / 'bin/pkg-config': 'echo conda >> "$ROOT_DIR/conda-trace"; echo "$FAKE_BREW_ROOT/proj/share/proj"',
}
for path, body in tools.items():
    path.write_text('#!/bin/bash\nset -eu\n' + body + '\n'); path.chmod(0o755)
native_probe = '''
set -euo pipefail
source "$SOURCE_ROOT/scripts/dev/geopython-workflow.sh"
uname() { echo Darwin; }
brew() { [ "$1" = --prefix ]; printf '%s/%s\\n' "$FAKE_BREW_ROOT" "$2"; }
addp_geopython_netcdf_checker() { :; }
addp_geopython_grib_checker() { :; }
addp_geopython_native_environment
printf '%s\\n' "$(gdal-config --version)" "$GDAL_DATA" "$PROJ_DATA" "$ODBCSYSINI"
[ -z "${GDAL_DRIVER_PATH:-}${PROJ_LIB:-}${GEOPYTHON_WORKFLOW_LOOPBACK_HOST:-}" ]
'''
native_env = dict(env, FAKE_BREW_ROOT=str(brew_root), PATH=str(conda / 'bin') + ':' + os.environ['PATH'],
                  GDAL_DRIVER_PATH='conda-drivers', GDAL_DATA='conda-data', PROJ_DATA='conda-proj', PROJ_LIB='conda-proj',
                  PKG_CONFIG_PATH=str(conda), PKG_CONFIG_LIBDIR=str(conda))
result = subprocess.run(['bash', '-c', native_probe], env=native_env, capture_output=True, text=True)
assert result.returncode == 0, (result.stdout, result.stderr)
assert result.stdout.splitlines() == ['3.12.1', str(brew_root / 'gdal/share/gdal'), str(brew_root / 'proj/share/proj'), str(work / '.dev-state/geopython-odbc')], result.stdout
assert not (work / 'conda-trace').exists(), 'native GDAL must not use Conda tools'
(brew_root / 'gdal/bin/gdal-config').unlink()
result = subprocess.run(['bash', '-c', native_probe], env=native_env, capture_output=True, text=True)
assert result.returncode != 0, 'missing Homebrew GDAL must fail instead of falling back to Conda'
assert not (work / 'conda-trace').exists(), 'missing Homebrew GDAL used Conda fallback'
result=subprocess.run(['bash','-c',launcher],env=env,capture_output=True,text=True,timeout=15)
assert result.returncode==0,(result.stdout,result.stderr)
assert (work/'trace').read_text().splitlines()==['sync']
pip_trace = work / 'pip-trace'
assert [json.loads(line) for line in pip_trace.read_text().splitlines()] == [['check']], 'healthy binding must not be reinstalled'
# A same-version broken ABI cannot be repaired by pip's "already satisfied" path.
for state in ('missing', 'unloadable', 'mismatch', 'missing-array'):
    (work / 'binding-state').write_text(state)
    pip_trace.unlink()
    result=subprocess.run(['bash','-c',launcher],env=env,capture_output=True,text=True,timeout=15)
    assert result.returncode==0,(state,result.stdout,result.stderr)
    calls=[json.loads(line) for line in pip_trace.read_text().splitlines()]
    assert calls == [['install', '--no-deps', 'setuptools>=67', 'wheel'], ['install', '--force-reinstall', '--no-cache-dir', '--no-binary=GDAL', '--no-build-isolation', '--no-deps', 'GDAL==3.12.1'], ['check']], (state,calls)
    assert (work / 'binding-state').read_text()=='healthy',state
# Rebuild success is insufficient when the resulting binding still cannot load.
(work / 'binding-state').write_text('unloadable')
(work/'.dev-pids/geopython-workflow-engine.pid').unlink(missing_ok=True)
result=subprocess.run(['bash','-c',launcher],env=dict(env,KEEP_BROKEN_BINDING='1'),capture_output=True,text=True,timeout=15)
assert result.returncode!=0,(result.stdout,result.stderr)
assert not (work/'.dev-pids/geopython-workflow-engine.pid').exists()
for name in ('FAIL_SYNC','FAIL_PYTHON','FAIL_IMPORT','FAIL_GDAL','FAIL_DRIVERS','FAIL_START'):
    (work / 'binding-state').write_text('unloadable' if name=='FAIL_GDAL' else 'healthy')
    pip_trace.unlink(missing_ok=True)
    (work/'.dev-pids/geopython-workflow-engine.pid').unlink(missing_ok=True)
    result=subprocess.run(['bash','-c',launcher],env=dict(env,**{name:'1'}),capture_output=True,text=True,timeout=15)
    assert result.returncode!=0,(name,result)
    assert not (work/'.dev-pids/geopython-workflow-engine.pid').exists(),name
    if name=='FAIL_DRIVERS':
        assert [json.loads(line) for line in pip_trace.read_text().splitlines()] == [['check']], 'missing native capabilities cannot be repaired by reinstalling bindings'
with socket.socket() as sock:
    sock.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
    sock.bind(('127.0.0.1',int(port)));sock.listen()
    result=subprocess.run(['bash','-c',launcher],env=env,capture_output=True,text=True,timeout=15)
    assert result.returncode!=0 and '外部监听者' in result.stderr,result.stderr
    assert not (work/'.dev-pids/geopython-workflow-engine.pid').exists()
print('PASS: native GeoPython GDAL source repair/reuse, failed repair rejection, PID/HTTP ownership and foreign port rejection')
PY_GEO
}

test_spark_native_lifecycle() {
  ROOT_DIR="$ROOT_DIR" TEST_ROOT="$TEST_ROOT" python3 - <<'PY_SPARK'
import os
from pathlib import Path
import socket
import subprocess
import sys
root = Path(os.environ['ROOT_DIR'])
work = Path(os.environ['TEST_ROOT']) / 'spark-native'
runtime = work / 'engines/spark-workflow'
(runtime / 'venv/bin').mkdir(parents=True)
java = work / 'jdk/bin'
java.mkdir(parents=True)
(java / 'java').write_text('''#!/bin/bash
if [ "${1:-}" = -XshowSettings:properties ]; then
  [ "${FAIL_JAVA_PROXY_PROBE:-0}" = 0 ] || exit 1
  echo "    http.nonProxyHosts = ${TEST_JAVA_NON_PROXY-external.internal|*.existing.example}" >&2
fi
echo 'openjdk version "11.0.32"' >&2
''')
(java / 'java').chmod(0o755)
python = runtime / 'venv/bin/python'
python.write_text('#!' + sys.executable + '''
import os, sys
if len(sys.argv)>2 and sys.argv[1].endswith('query_jdbc.py'):
    sys.exit(int(os.environ.get('FAIL_QUERY_BUILD', '0')))
if len(sys.argv)>2 and sys.argv[1]=='-c':
    if 'sys.version_info' in sys.argv[2]: sys.exit(int(os.environ.get('FAIL_PYTHON', '0')))
    if 'import api_server' in sys.argv[2]: sys.exit(int(os.environ.get('FAIL_IMPORT', '0')))
os.execv(sys.executable, [sys.executable]+sys.argv[1:])
''')
python.chmod(0o755)
(runtime / 'api_server.py').write_text('''
import http.server, os, shlex, sys
assert os.environ['WORKFLOW_BIND_HOST']=='127.0.0.1'
assert os.environ['SPARK_WORKFLOW_SHARED_HOST']=='127.0.0.1'
assert os.environ['JAVA_HOME']==os.environ['EXPECTED_JAVA']
options = shlex.split(os.environ['_JAVA_OPTIONS'])
non_proxy = [v.split('=',1)[1] for v in options if v.startswith('-Dhttp.nonProxyHosts=')]
assert len(non_proxy)==1
assert set(non_proxy[0].split('|')) == {'external.internal', '*.existing.example', 'localhost', '127.*', '[::1]', 'host.docker.internal'}
assert '-Daddp.test=preserved value' in options
for name in ('NO_PROXY', 'no_proxy'):
    assert set(os.environ[name].split(',')) == {'prior.example', 'lower.example', 'localhost', '127.0.0.1', '::1', 'host.docker.internal'}
if os.environ.get('FAIL_START')=='1': sys.exit(1)
http.server.HTTPServer(('127.0.0.1',int(os.environ['PORT'])), http.server.SimpleHTTPRequestHandler).serve_forever()
''')
(runtime / 'health').write_text('ok')
with socket.socket() as sock:
    sock.bind(('127.0.0.1', 0)); port = str(sock.getsockname()[1])
launcher = '''
set -euo pipefail
source "$SOURCE_ROOT/scripts/dev/lifecycle-lock.sh"
source "$SOURCE_ROOT/scripts/dev/ports.sh"
source "$SOURCE_ROOT/scripts/dev/spark-workflow.sh"
addp_sync_python_dependencies() {
  [ "$1" = "$ROOT_DIR" ] && [ "$2" = "$ROOT_DIR/engines/spark-workflow" ] || return 2
  echo sync >> "$ROOT_DIR/trace"
  [ "${FAIL_SYNC:-0}" = 0 ]
}
addp_start_spark_workflow
pid=$(cat "$ROOT_DIR/.dev-pids/spark-workflow-engine.pid")
trap 'kill -TERM "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true' EXIT
addp_dev_owned_listener spark-workflow-engine "$SPARK_WORKFLOW_PORT"
'''
env = dict(os.environ, SOURCE_ROOT=str(root), ROOT_DIR=str(work), JAVA_HOME=str(java.parent),
           EXPECTED_JAVA=str(java.parent), SPARK_WORKFLOW_SHARED_HOST='127.0.0.1', SPARK_WORKFLOW_PORT=port, SPARK_MODE='',
           _JAVA_OPTIONS='"-Daddp.test=preserved value" -Dhttp.nonProxyHosts=old.example',
           NO_PROXY='prior.example,localhost', no_proxy='lower.example')
result = subprocess.run(['bash', '-c', launcher], env=env, capture_output=True, text=True, timeout=15)
assert result.returncode == 0, (result.stdout,result.stderr)
assert (work / 'trace').read_text().splitlines()==['sync']
assert (work / '.dev-pids/spark-workflow-engine.pid').read_text().strip().isdigit()
for flags in ({'FAIL_SYNC':'1'}, {'FAIL_PYTHON':'1'}, {'FAIL_QUERY_BUILD':'1'}, {'FAIL_IMPORT':'1'}, {'SPARK_MODE':'local'},
              {'SPARK_WORKFLOW_SHARED_HOST':'invalid.addp.example'}, {'FAIL_START':'1'}, {'FAIL_JAVA_PROXY_PROBE':'1'}):
    (work / '.dev-pids/spark-workflow-engine.pid').unlink(missing_ok=True)
    result=subprocess.run(['bash','-c',launcher],env=dict(env,**flags),capture_output=True,text=True,timeout=15)
    assert result.returncode != 0, (flags,result)
    assert not (work / '.dev-pids/spark-workflow-engine.pid').exists(), flags
# Repeated preparation must keep one JVM property and preserve existing options.
network_script = '''
set -euo pipefail
source "$SOURCE_ROOT/scripts/dev/spark-workflow.sh"
addp_spark_configure_network
first=$_JAVA_OPTIONS
addp_spark_configure_network
[ "$first" = "$_JAVA_OPTIONS" ]
"$ROOT_DIR/engines/spark-workflow/venv/bin/python" -c 'import os, shlex; v=shlex.split(os.environ["_JAVA_OPTIONS"]); assert len([o for o in v if o.startswith("-Dhttp.nonProxyHosts=")])==1; assert "-Daddp.test=preserved value" in v'
'''
for inherited in ('external.internal|*.existing.example', 'localhost|host.docker.internal', ''):
    result=subprocess.run(['bash','-c',network_script],env=dict(env,TEST_JAVA_NON_PROXY=inherited),capture_output=True,text=True,timeout=15)
    assert result.returncode==0,(inherited,result.stdout,result.stderr)
# An unrelated HTTP listener must fail before launching a replacement.
with socket.socket() as sock:
    sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    sock.bind(('127.0.0.1',int(port))); sock.listen()
    result=subprocess.run(['bash','-c',launcher],env=env,capture_output=True,text=True,timeout=15)
    assert result.returncode != 0 and '外部监听者' in result.stderr, result.stderr
    assert not (work / '.dev-pids/spark-workflow-engine.pid').exists()
# Shared host defaults and explicit override retain one address contract.
for kernel, hosted, explicit, expected in [('Darwin','0','','host.docker.internal'),('Linux','1','','127.0.0.1'),
                                           ('Linux','0','','192.0.2.8'),('Darwin','0','shared.example','shared.example')]:
    script='source "$SOURCE_ROOT/scripts/dev/spark-workflow.sh"; uname() { echo "$KERNEL"; }; ip() { echo "1.1.1.1 dev eth0 src 192.0.2.8"; }; addp_spark_shared_host'
    result=subprocess.run(['bash','-c',script],env=dict(env,KERNEL=kernel,ADDP_ONLINE_HOSTED=hosted,SPARK_WORKFLOW_SHARED_HOST=explicit),capture_output=True,text=True)
    assert result.returncode==0 and result.stdout.strip()==expected,result
helper=(root/'scripts/dev/spark-workflow.sh').read_text()
assert 'docker run' not in helper and 'docker build' not in helper and 'make build-images' not in helper
assert 'addp_sync_python_dependencies' in helper and 'exec "$runtime_dir/venv/bin/python" api_server.py' in helper
assert 'addp_start_spark_workflow' in (root/'scripts/dev/start.sh').read_text()
restart=(root/'scripts/dev/restart.sh').read_text()
assert 'addp_prepare_spark_workflow' not in restart
assert 'exec env SKIP_MODTIDY=1' in restart
assert 'supermap-workflow spark-workflow;' not in (root/'scripts/dev/stop.sh').read_text()
print('PASS: native Spark PID/HTTP ownership, dependency/import/DNS failures and one shared address')
PY_SPARK
}

test_hosted_runtime_owned_listener() {
  local workspace="${TEST_ROOT}/hosted-runtime-owned-listener"
  mkdir -p "$workspace"
  ROOT_DIR="$workspace" PORT_SCRIPT="$PORT_SCRIPT" LOCK_SCRIPT="$LOCK_SCRIPT" bash -c '
    set -euo pipefail
    source "$PORT_SCRIPT"
    export ADDP_ONLINE_HOSTED=1
    source "$LOCK_SCRIPT"
    mock_mode=host mock_port=18102 mock_bind=127.0.0.1 mock_foreign=0 mock_labels=owned
    uname() { printf "%s\n" Linux; }
    docker() {
      if [ "$1" = port ]; then printf "%s\n" "8102/tcp -> 0.0.0.0:18102"; return; fi
      case "$3" in
        *Config.Labels*)
          if [ "$mock_labels" = owned ]; then printf "addp-runtimes|supermap-workflow-engine|%s\n" "$ROOT_DIR";
          else printf "foreign|supermap-workflow-engine|%s\n" "$ROOT_DIR"; fi ;;
        *State.Running*) printf "%s\n" true ;;
        *NetworkMode*) printf "%s\n" "$mock_mode" ;;
        *State.Pid*) printf "%s\n" "$$" ;;
        *Config.Env*) printf "PORT=%s\nWORKFLOW_BIND_HOST=%s\n" "$mock_port" "$mock_bind" ;;
        *) return 2 ;;
      esac
    }
    lsof() { if [ "$mock_foreign" = 1 ]; then printf "%s\n" 1; else printf "%s\n" "$$"; fi; }
    sudo() { [ "$1" = -n ] && [ "$2" = lsof ] || return 2; shift; "$@"; }
    addp_dev_owned_listener supermap-workflow 18102
    mock_port=8102
    if addp_dev_owned_listener supermap-workflow 18102; then exit 11; fi
    mock_port=18102 mock_bind=0.0.0.0
    if addp_dev_owned_listener supermap-workflow 18102; then exit 12; fi
    mock_bind=127.0.0.1 mock_foreign=1
    if addp_dev_owned_listener supermap-workflow 18102; then exit 13; fi
    mock_foreign=0 mock_labels=foreign
    if addp_dev_owned_listener supermap-workflow 18102; then exit 14; fi
    mock_labels=owned ADDP_ONLINE_HOSTED=0
    if addp_dev_owned_listener supermap-workflow 18102; then exit 15; fi
    mock_mode=bridge
    addp_dev_owned_listener supermap-workflow 18102
  ' || fail "Hosted Runtime ownership must match network, binding, port, labels and listener PID"
}

test_runtime_host_port_advertisement() {
  python3 - "$ROOT_DIR" <<'PYTEST'
from pathlib import Path
import sys
root = Path(sys.argv[1])
helper = (root / 'scripts/dev/document-workflow.sh').read_text()
assert 'WORKFLOW_BIND_HOST=127.0.0.1' in helper
assert 'RUNTIME_PUBLIC_PORT' in helper and 'DOCUMENT_OBJECT_STORE_LOOPBACK_HOST' in helper
assert 'docker run' not in helper and 'docker build' not in helper
assert 'addp_prepare_document_workflow' in (root / 'scripts/dev/start.sh').read_text()
assert 'addp_prepare_document_workflow' not in (root / 'scripts/dev/restart.sh').read_text()
supermap = (root / 'scripts/dev/supermap-workflow.sh').read_text()
assert 'ADDP_DEV_PORTS_RESOLVED' in supermap
print('PASS: Document native ports and SuperMap container ownership')
PYTEST
}

test_compose_public_port_policy() {
  bash -n "$ROOT_DIR/scripts/local/start.sh" "$ROOT_DIR/scripts/local/stop.sh" "$ROOT_DIR/scripts/local/status.sh" \
    "$ROOT_DIR/scripts/prod/start.sh" "$ROOT_DIR/scripts/prod/health-check.sh" \
    "$ROOT_DIR/scripts/prod/deploy.sh" "$ROOT_DIR/scripts/prod/stop.sh" || fail "Compose lifecycle shell syntax is invalid"
  python3 - "$ROOT_DIR" <<'PY'
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

root = Path(sys.argv[1])
compose = (root / 'docker-compose.yml').read_text()
runtimes = (root / 'docker-compose.runtimes.yml').read_text()
assert re.search(r'(?m)^name: addp-platform$', compose)
assert re.search(r'(?m)^name: addp-runtimes$', runtimes)
assert re.search(r'(?m)^    external: true$', runtimes)
published = []
for block in re.split(r'(?=^  [a-z0-9-]+:\n)', compose, flags=re.M):
    service = re.match(r'^  ([a-z0-9-]+):\n', block)
    if service and re.search(r'(?m)^    ports:\s*$', block):
        published.append(service.group(1))
assert published == ['nginx'], published
assert not re.search(r'(?m)^    ports:\s*$', runtimes), 'Runtime must not publish host ports'
for variable in ('PUBLIC_API_URL', 'CONSOLE_URL', 'MONITOR_CONSOLE_BASE_URL'):
    assert f'{variable}=${{ADDP_PUBLIC_ORIGIN:-http://localhost:${{NGINX_PORT:-80}}}}' in compose, variable
for folder in ('local', 'prod'):
    start = (root / 'scripts' / folder / 'start.sh').read_text()
    stop = (root / 'scripts' / folder / 'stop.sh').read_text()
    if folder == 'prod':
        phases = (
            'release-images.py verify',
            'bash scripts/infra/up.sh',
            'bash scripts/prod/wait-infra.sh',
            'publish-module-declarations.py --bootstrap-compose',
            'platform_compose up ',
            'if [[ -n "${ADDP_GEOPYTHON_METRICS_ENDPOINT:-}" ]]; then',
            'runtime_compose up ',
            '\nconnect_business_network\n',
        )
        positions = [start.index(phase) for phase in phases]
        assert positions == sorted(positions), 'production Compose startup order changed'
        selection = re.search(r'^RUNTIME_COMPOSE_FILES=\(.*\)$', start, re.M).group()
        runtime_compose = re.search(r'^runtime_compose\(\) \{.*\}$', start, re.M).group()
        runtime_phase = start[positions[5]:positions[7]]
        harness = '\n'.join((
            'set -euo pipefail',
            'infra_result=0',
            'docker() { printf "%s\\0" "$@"; }',
            selection,
            runtime_compose,
            runtime_phase,
            'exit "$infra_result"',
        ))
        with tempfile.TemporaryDirectory(prefix='addp-prod-runtime-compose-') as temp:
            release_dir = Path(temp).resolve() / 'release'
            tls_dir = Path(temp).resolve() / 'tls'
            tls_dir.mkdir()
            base = ['compose', '-f', 'docker-compose.runtimes.yml']
            overlay = ['-f', 'scripts/prod/geopython-metrics.yml']
            invocation = ['-f', str(release_dir / 'runtimes-images.yml'), 'up', '-d',
                          '--no-build', '--pull', 'never', '--wait', '--wait-timeout', '180']
            for mode, endpoint, listen in (
                ('disabled', '', ''),
                ('enabled', 'https://127.0.0.1:19437/metrics', '127.0.0.1:19437'),
                ('invalid', 'https://127.0.0.1:19437/metrics', '0.0.0.0:19437'),
            ):
                env = dict(
                    PATH=os.environ['PATH'], ADDP_RELEASE_DIR=str(release_dir),
                    ADDP_GEOPYTHON_METRICS_ENDPOINT=endpoint, ADDP_GEOPYTHON_METRICS_LISTEN=listen,
                    ADDP_GEOPYTHON_METRICS_CONTAINER_PORT='9543', ADDP_GEOPYTHON_METRICS_TLS_DIR=str(tls_dir),
                )
                result = subprocess.run(['bash', '-c', harness], cwd=root, env=env,
                                        capture_output=True, text=True, timeout=10)
                assert result.returncode == (1 if mode == 'invalid' else 0), (mode, result.stderr)
                args = result.stdout.removesuffix('\0').split('\0')
                assert args == base + (overlay if mode == 'enabled' else []) + invocation, (mode, args)
    else:
        assert "docker compose -f docker-compose.runtimes.yml --profile supermap-workflow up" in start, folder
    command = 'docker compose -f docker-compose.runtimes.yml'
    if folder == 'prod':
        command += ' --env-file .env'
    assert command + " --profile '*' down" in stop, folder
print('PASS: platform and Runtime Compose projects preserve one public origin and lifecycle')
PY
}

test_local_stop_rejects_volume_deletion() {
  local fixture
  fixture=$(mktemp -d)
  cat > "$fixture/docker" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$ADDP_STOP_MOCK_LOG"
EOF
  chmod +x "$fixture/docker"
  if PATH="$fixture:$PATH" ADDP_STOP_MOCK_LOG="$fixture/docker.log" \
    bash "$ROOT_DIR/scripts/local/stop.sh" --all --volumes > "$fixture/output" 2>&1; then
    rm -rf "$fixture"
    fail "local stop accepted volume deletion"
  fi
  if [ -e "$fixture/docker.log" ]; then
    rm -rf "$fixture"
    fail "local stop contacted Docker before rejecting volume deletion"
  fi
  if PATH="$fixture:$PATH" ADDP_STOP_MOCK_LOG="$fixture/docker.log" \
    bash "$ROOT_DIR/scripts/prod/stop.sh" --volumes > "$fixture/output" 2>&1; then
    rm -rf "$fixture"
    fail "production stop accepted an unsupported volume option"
  fi
  if [ -e "$fixture/docker.log" ]; then
    rm -rf "$fixture"
    fail "production stop contacted Docker before rejecting the volume option"
  fi
  python3 - "$ROOT_DIR/scripts/local/stop.sh" <<'PY'
from pathlib import Path
import sys

source = Path(sys.argv[1]).read_text()
assert 'bash "$SCRIPT_DIR/../infra/down.sh"' in source
assert 'docker compose -f docker-compose.infra.yml down' not in source
assert ' down -v' not in source
PY
  rm -rf "$fixture"
  echo "PASS: local stop rejects volume deletion before Docker and delegates Infra stop"
}

test_prod_compose_init_health() {
  python3 - "$ROOT_DIR" <<'PY'
from pathlib import Path
import re
import subprocess
import sys

source = (Path(sys.argv[1]) / 'scripts/prod/health-check.sh').read_text()
function = re.search(r'^check_service\(\) \{.*?^\}', source, re.M | re.S)
assert function, 'production Compose health checker is missing'
compose = re.search(r'^compose\(\) \{.*?^\}', source, re.M | re.S)
assert compose, 'production Compose selection helper is missing'
harness = compose.group() + '\n' + function.group() + '''
docker() {
  if [ "$1" = compose ]; then printf '%s\\n' fixture-container; return; fi
  if [ "$3" = '{{.State.ExitCode}}' ]; then printf '%s\\n' "$fixture_exit_code"; return; fi
  printf '%s\\n' exited
}
failed=0
fixture_exit_code=0
check_service docker-compose.infra.yml redpanda-init
[ "$failed" -eq 0 ] || exit 1
failed=0
fixture_exit_code=1
check_service docker-compose.infra.yml redpanda-init
[ "$failed" -eq 1 ] || exit 1
'''
result = subprocess.run(['bash'], input=harness, text=True, capture_output=True)
assert result.returncode == 0, (result.stdout, result.stderr)
print('PASS: completed Infra initializer succeeds only with exit code zero')
PY
}

test_parallel_runtime_startup() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import os
from pathlib import Path
import re
import subprocess
import sys

root, temp = map(Path, sys.argv[1:])
source = (root / 'scripts/dev/start.sh').read_text()
start = source.index('start_selected_runtimes() {')
end = source.index('\nstart_selected_runtimes\n', start)
phase = source[start:end]
assert source.index('✓ 后端就绪检查通过，选定 Worker 进程存活') < start < end < source.index('# 6. 启动 Gateway')
rows = re.findall(r'"(\w+)\|(START_\w+)\|(\w+)\|([\w-]+)"', phase)
assert sorted(name for name, *_ in rows) == sorted((
    'duckdb', 'geopython', 'math', 'model3d', 'pointcloud', 'document', 'ai',
    'supermap', 'spark', 'jupyter', 'copilot', 'agent', 'knowledge',
))
assert {name for name, *_ in rows} == set(re.findall(r'^start_runtime_(\w+)\(\) \(', source, re.M))
for mode in ('all', 'selected', 'none', 'failure', 'optional-failure'):
    workspace = temp / ('runtime-' + mode)
    (workspace / '.dev-pids').mkdir(parents=True)
    enabled = [row[0] for row in rows] if mode in ('all', 'failure', 'optional-failure') else (['math', 'jupyter'] if mode == 'selected' else [])
    script = 'set -eu\nsource "$BUILD_SCRIPT"\ncd "$ROOT_DIR"\nPORT=parent\n'
    script += '''fixture_task() {
  local name="$1" pidfile="$2" own_port="$1-port"
  [ "$PORT" = parent ]
  [ "$PWD" = "$ROOT_DIR" ]
  export PORT="$own_port"
  mkdir "$ROOT_DIR/$name.started"
  cd "$ROOT_DIR/$name.started"
  # All selected tasks must enter before any can complete; serial execution times out.
  for attempt in {1..150}; do
    count=$(find "$ROOT_DIR" -maxdepth 1 -name '*.started' | wc -l | tr -d ' ')
    [ "$count" -eq "$EXPECTED_COUNT" ] && break
    sleep 0.02
  done
  [ "$count" -eq "$EXPECTED_COUNT" ]
  [ "$PORT" = "$own_port" ]
  if [ "$MODE" = failure ] && [ "$name" = knowledge ]; then
    false
    touch "$ROOT_DIR/failure-was-masked"
  fi
  if [ "$MODE" = optional-failure ] && [ "$name" = jupyter ]; then
    false
    touch "$ROOT_DIR/failure-was-masked"
  fi
  if [ "$MODE" = failure ]; then sleep 0.1; fi
  printf '%s\\n' "$name-service-id" > "$ROOT_DIR/.dev-pids/$pidfile.pid"
  touch "$ROOT_DIR/$name.done"
}
'''
    for name, flag, pidvar, pidfile in rows:
        script += f'{flag}={str(name in enabled).lower()}\n{pidvar}=stale\n'
        script += f'start_runtime_{name}() ( fixture_task {name} {pidfile}; )\n'
    script += phase + '\nstart_selected_runtimes\ntouch "$ROOT_DIR/gateway-started"\n'
    script += '[ "$PORT" = parent ]\n[ "$PWD" = "$ROOT_DIR" ]\n'
    failed_runtime = {'knowledge'} if mode == 'failure' else ({'jupyter'} if mode == 'optional-failure' else set())
    for name, flag, pidvar, pidfile in rows:
        expected = name + '-service-id' if name in enabled and name not in failed_runtime else ''
        script += f'[ "${pidvar}" = "{expected}" ]\n'
    result = subprocess.run(['bash', '-c', script], env=dict(os.environ,
        ROOT_DIR=str(workspace), BUILD_SCRIPT=str(root/'scripts/dev/build-identity.sh'),
        EXPECTED_COUNT=str(len(enabled)), MODE=mode), capture_output=True, text=True, timeout=15)
    assert (result.returncode != 0) == (mode == 'failure'), result.stdout + result.stderr
    assert not (workspace/'failure-was-masked').exists(), 'set -e disabled inside startup function'
    assert (workspace/'gateway-started').exists() == (mode != 'failure')
    done = {p.name.removesuffix('.done') for p in workspace.glob('*.done')}
    assert done == set(enabled) - failed_runtime, (mode, done)
    if mode == 'optional-failure':
        assert 'jupyter\texit=' in (workspace/'.dev-state/runtime-failures').read_text()
print('PASS: runtime concurrency, selection, isolation, service IDs and failure barrier')
PY
}

test_jupyter_launcher_dependency_retry() {
  python3 - "$ROOT_DIR" <<'PY'
import os
from pathlib import Path
import subprocess
import sys

root = Path(sys.argv[1])
source = (root / 'scripts/dev/start.sh').read_text()
start = source.index('start_jupyter_engine_compose() (')
end = source.index('\n)\n\nstart_runtime_jupyter', start) + 2
function = source[start:end]

def run(health, success_at, expected_exit=0, expected_calls=None):
    if expected_calls is None:
        expected_calls = success_at
    harness = f'''set -eu
calls_file=$(mktemp)
trap 'rm -f "$calls_file"' EXIT
docker() {{
  if [ "$1" = compose ]; then
    printf x >> "$calls_file"
    [ "$(wc -c < "$calls_file")" -ge {success_at} ] || return 1
    return 0
  fi
  if [ "$1" = inspect ]; then
    printf '%s\\n' "{health}"
    return 0
  fi
  return 1
}}
sleep() {{ :; }}
{function}
if start_jupyter_engine_compose jupyter-dev; then
  status=0
else
  status=$?
fi
[ "$status" -eq {expected_exit} ]
[ "$(wc -c < "$calls_file")" -eq {expected_calls} ]
'''
    result = subprocess.run(['bash', '-c', harness], text=True, capture_output=True)
    assert result.returncode == 0, (result.stdout, result.stderr)

run('starting', 3)
run('unhealthy', 3)
run('', 99, expected_exit=1, expected_calls=1)
print('PASS: Jupyter launcher retry is bounded and limited to transient health states')
PY
}

test_python_dependency_install_lock() {
  local workspace="${TEST_ROOT}/python-install"
  mkdir -p "$workspace"
  cat > "$workspace/install.sh" <<'INSTALL'
#!/bin/bash
set -eu
mkdir "$1/installing"
trap 'rmdir "$1/installing"' EXIT
[ "$2" = "argument with spaces" ]
sleep 0.05
echo complete >> "$1/completed"
INSTALL
  ROOT_DIR="$workspace" LOCK_SCRIPT="$LOCK_SCRIPT" bash -c '
    set -eu
    source "$LOCK_SCRIPT"
    pids=()
    for task in 1 2 3 4; do
      addp_with_python_dependency_lock "$ROOT_DIR" bash "$ROOT_DIR/install.sh" "$ROOT_DIR" "argument with spaces" &
      pids+=("$!")
    done
    failed=0
    for pid in "${pids[@]}"; do wait "$pid" || failed=1; done
    [ "$failed" -eq 0 ]
    if addp_with_python_dependency_lock "$ROOT_DIR" bash -c "exit 17"; then
      exit 1
    else
      [ "$?" -eq 17 ]
    fi
    addp_with_python_dependency_lock "$ROOT_DIR" bash "$ROOT_DIR/install.sh" "$ROOT_DIR" "argument with spaces"
    [ "$(wc -l < "$ROOT_DIR/completed" | tr -d " ")" -eq 5 ]
  ' || fail "Python install lock failed mutual exclusion, argument preservation or failure release"
  echo "PASS: Python dependency installs serialize and release on failure"
}

test_model3d_python_dependency_sync() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import json
import os
from pathlib import Path
import subprocess
import sys

root, temporary = map(Path, sys.argv[1:])
source = (root/'scripts/dev/start.sh').read_text()
assert 'source \"$ROOT_DIR/scripts/dev/model3d-workflow.sh\"' in source
workspace = temporary/'model3d workspace with spaces'
engine = workspace/'engines/model3d-workflow'
engine.mkdir(parents=True)
(engine/'node_modules/@mkkellogg/gaussian-splats-3d').mkdir(parents=True)
helper = workspace/'scripts/dev/model3d-workflow.sh'
helper.parent.mkdir(parents=True)
helper.write_text((root/'scripts/dev/model3d-workflow.sh').read_text())
common = workspace/'common-python'
(common/'addp_common').mkdir(parents=True)
(common/'pyproject.toml').write_text('[project]\nname = "addp-common"\n')
(common/'README.md').write_text('Shared runtime package')
(common/'addp_common/__init__.py').write_text('__version__ = "1.0.0"\n')
site = workspace/'site'
site.mkdir()
metadata = site/'fixture-1.0.dist-info'
metadata.mkdir()
(metadata/'METADATA').write_text('Name: fixture\nVersion: 1.0\n')
requirements = engine/'requirements.txt'
requirements.write_text('Flask==3.0.0\nPillow==12.3.0\n')
fake_python = workspace/'fake-python'
fake_python.write_text('''#!/usr/bin/env python3
import json, os, pathlib, shutil, sys
root = pathlib.Path(os.environ['ROOT_DIR'])
args = sys.argv[1:]
with (root/'calls.jsonl').open('a') as stream:
    stream.write(json.dumps(args)+'\\n')
if args[:2] == ['-m', 'venv']:
    target = pathlib.Path(args[2])/'bin/python'
    target.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(root/'fake-python', target)
elif args[:3] == ['-m', 'pip', 'install']:
    if os.environ.get('FAIL_INSTALL') == '1': sys.exit(17)
    requirement = pathlib.Path(args[args.index('-r')+1])
    (root/'installed.txt').write_text(requirement.read_text())
    if os.environ.get('CHANGE_INPUT') == '1':
        (root/'common-python/README.md').write_text('changed during install')
    if os.environ.get('SLOW_INSTALL') == '1':
        import time
        time.sleep(0.2)
elif args[:3] == ['-m', 'pip', 'check']:
    if os.environ.get('FAIL_CHECK') == '1': sys.exit(19)
elif args[:1] == ['-']:
    os.execv(sys.executable, [sys.executable] + args)
elif args and args[0].endswith(('native_setup.py', 'blender_setup.py', 'skp_dependency.py')):
    pass
elif args == ['--version']:
    print('Python 3.12')
elif args[:1] == ['-c']:
    pass # 旧入口的 Flask/common import 成功，但不代表 Pillow 已安装。
else:
    raise SystemExit('unexpected Python invocation: '+str(args))
''')
fake_python.chmod(0o755)
runner = f'''
set -eu
cd "$ROOT_DIR"
source "{root}/scripts/dev/lifecycle-lock.sh"
source "{root}/scripts/dev/model3d-workflow.sh"
addp_dev_port_busy() {{ return 1; }}
docker() {{ return 1; }}
addp_model3d_native_environment() {{ :; }}
addp_model3d_python_current() {{ :; }}
python3.12() {{ "$ROOT_DIR/fake-python" "$@"; }}
export -f python3.12
addp_prepare_model3d_workflow
printf 'ready\n' > "$ROOT_DIR/prepared"
'''
environment = dict(os.environ, ROOT_DIR=str(workspace), PYTHONPATH=str(site), PIP_INDEX_URL='https://index.example/simple', PIP_TRUSTED_HOST='index.example')
calls = workspace/'calls.jsonl'
prepared = workspace/'prepared'

def run(**flags):
    calls.unlink(missing_ok=True)
    prepared.unlink(missing_ok=True)
    result = subprocess.run(['bash', '-c', runner], env=dict(environment, **flags), capture_output=True, text=True)
    arguments = [json.loads(line) for line in calls.read_text().splitlines()] if calls.exists() else []
    return result, arguments

# 新虚拟环境走标准创建和同步；含空格路径、镜像参数保持一个实参。
result, arguments = run()
assert result.returncode == 0 and prepared.exists(), result.stdout+result.stderr
assert any(args[:2] == ['-m', 'venv'] for args in arguments), arguments
assert [args[1] for args in arguments if args and args[0].endswith('skp_dependency.py')] == ['prepare', 'verify'], arguments
installs = [args for args in arguments if args[:3] == ['-m', 'pip', 'install']]
assert len(installs) == 1, arguments
assert installs[0] == ['-m', 'pip', 'install', '-r', str(requirements), '-e', str(workspace/'common-python'), '-i', environment['PIP_INDEX_URL'], '--trusted-host', environment['PIP_TRUSTED_HOST']], installs

fingerprint = engine/'venv/.addp-dependency-fingerprint'
# 后续启动与重启的准备入口均复用成功记录，不能再次安装。
result, arguments = run()
assert result.returncode == 0 and prepared.exists(), result.stdout+result.stderr
assert not any(args[:3] == ['-m', 'pip', 'install'] for args in arguments), 'unchanged dependencies reinstalled'
assert '依赖未变化，跳过安装' in result.stdout, result.stdout
assert fingerprint.is_file(), 'successful sync did not persist fingerprint'

# 共享包声明、源码、增删包文件与已安装版本或来源变化均失效。
for path, contents in (
    (common/'pyproject.toml', '[project]\nname = "addp-common"\nversion = "1.1.0"\n'),
    (common/'addp_common/__init__.py', '__version__ = "1.1.0"\n'),
    (common/'addp_common/new_module.py', 'VALUE = 1\n'),
    (common/'README.md', 'Updated build metadata'),
    (metadata/'METADATA', 'Name: fixture\nVersion: 2.0\n'),
    (metadata/'direct_url.json', '{"url": "file:///other-source", "dir_info": {"editable": true}}'),
):
    path.write_text(contents)
    result, arguments = run()
    assert result.returncode == 0 and prepared.exists(), result.stdout+result.stderr
    assert sum(args[:3] == ['-m', 'pip', 'install'] for args in arguments) == 1, path
(common/'addp_common/new_module.py').unlink()
result, arguments = run()
assert result.returncode == 0 and any(args[:3] == ['-m', 'pip', 'install'] for args in arguments), arguments
# 元数据丢失及恢复都应改变指纹。不能忽略缺失的分发包或复用损坏前的记录。
installed = fingerprint.read_text()
(metadata/'METADATA').unlink()
result, arguments = run()
assert result.returncode == 0, result.stdout+result.stderr
assert sum(args[:3] == ['-m', 'pip', 'install'] for args in arguments) == 1, arguments
assert fingerprint.read_text() != installed
(metadata/'METADATA').write_text('Name: fixture\nVersion: 2.0\n')
result, arguments = run()
assert result.returncode == 0, result.stdout+result.stderr
assert sum(args[:3] == ['-m', 'pip', 'install'] for args in arguments) == 1, arguments
assert fingerprint.read_text() == installed

# requirements 的引用文件也属于输入，不能只检查顶层文件。
nested = engine/'extra.txt'
nested.write_text('Flask==3.0.0\n')
requirements.write_text('-r extra.txt\nPillow==12.3.0\n')
for value in ('Flask==3.0.0\n', 'Flask==3.1.0\n'):
    nested.write_text(value)
    result, arguments = run()
    assert result.returncode == 0 and any(args[:3] == ['-m', 'pip', 'install'] for args in arguments), arguments

# editable 安装元数据、缓存和本地构建产物不是依赖源码输入。
for relative in ('addp_common.egg-info/PKG-INFO', 'addp_common/__pycache__/cached.pyc', 'build/output.txt', 'venv/generated.txt'):
    path = common/relative
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text('generated during installation')
result, arguments = run()
assert result.returncode == 0 and not any(args[:3] == ['-m', 'pip', 'install'] for args in arguments), arguments

# 指纹相同但 pip check 失败，不能跳过安装或留下成功记录。
result, arguments = run(FAIL_CHECK='1')
assert result.returncode != 0 and any(args[:3] == ['-m', 'pip', 'install'] for args in arguments), arguments
assert not fingerprint.exists(), 'unhealthy cached environment kept successful record'
result, arguments = run()
assert result.returncode == 0 and fingerprint.exists(), result.stdout+result.stderr

# 安装期间输入变化不能发布混合快照。
fingerprint.unlink()
result, arguments = run(CHANGE_INPUT='1')
assert result.returncode != 0 and not fingerprint.exists(), result.stdout+result.stderr
assert '依赖输入在安装期间变化' in result.stderr, result.stderr

# 同一 venv 并发请求须在锁内重查，只安装一次。
calls.unlink()
sync = f'source "{root}/scripts/dev/lifecycle-lock.sh"; addp_sync_python_dependencies "$ROOT_DIR" "{engine}" Model3D "$ROOT_DIR/common-python"'
processes = [subprocess.Popen(['bash', '-c', sync], env=dict(environment, SLOW_INSTALL='1'),
                             stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True) for _ in range(4)]
for process in processes:
    stdout, stderr = process.communicate(timeout=20)
    assert process.returncode == 0, stdout+stderr
arguments = [json.loads(line) for line in calls.read_text().splitlines()]
assert sum(args[:3] == ['-m', 'pip', 'install'] for args in arguments) == 1, arguments
assert fingerprint.exists()

# 已有 venv 且旧 import 检查通过，也必须同步新增或升级的 Pillow 声明。
requirements.write_text('Flask==3.0.0\nPillow==12.4.0\n')
(workspace/'installed.txt').write_text('Flask==3.0.0\n')
result, arguments = run()
assert result.returncode == 0 and prepared.exists(), result.stdout+result.stderr
assert (workspace/'installed.txt').read_text() == requirements.read_text(), 'existing venv skipped changed dependency declarations'
assert not any(args[:2] == ['-m', 'venv'] for args in arguments), arguments
assert ['-m', 'pip', 'check'] in arguments, arguments

fingerprint.unlink(missing_ok=True)
result, arguments = run(FAIL_INSTALL='1')
assert result.returncode != 0 and not prepared.exists(), result.stdout+result.stderr
assert not any(args[:3] == ['-m', 'pip', 'check'] for args in arguments), arguments
assert not fingerprint.exists(), 'failed install left valid cache'
result, arguments = run(FAIL_CHECK='1')
assert result.returncode != 0 and not prepared.exists(), result.stdout+result.stderr

assert not fingerprint.exists(), 'failed check left valid cache'

# 局部与全量重启均交回标准 start 入口，依赖准备发生在停止之后。
restart_source = (root/'scripts/dev/restart.sh').read_text()
assert 'addp_prepare_model3d_workflow' not in restart_source
assert 'exec env SKIP_MODTIDY=1' in restart_source
PY
}

test_python_backend_dependency_sync() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import json, os, shutil, subprocess, sys
from pathlib import Path
root, temporary = map(Path, sys.argv[1:])
work = temporary / 'backend dependencies with spaces'
(work / 'scripts/dev').mkdir(parents=True)
shutil.copy2(root/'scripts/dev/lifecycle-lock.sh', work/'scripts/dev/lifecycle-lock.sh')
common = work/'common-python'; (common/'addp_common').mkdir(parents=True)
(common/'pyproject.toml').write_text('[project]\nname="addp-common"\n')
(common/'addp_common/__init__.py').write_text('')
site=work/'site'; site.mkdir()
metadata=site/'addp_common-1.0.dist-info'; metadata.mkdir()
(metadata/'METADATA').write_text('Name: addp-common\nVersion: 1.0\n')
fake=work/'python'
fake.write_text('''#!/usr/bin/env python3
import os,sys,json,time,shutil
from pathlib import Path
root=Path(os.environ['FIXTURE_ROOT'])
with (root/'calls').open('a') as f:f.write(json.dumps(sys.argv[1:])+'\\n')
args=sys.argv[1:]
if args[:2]==['-m','venv']:
 target=Path(args[2])/'bin/python'
 target.parent.mkdir(parents=True)
 shutil.copy2(root/'python',target)
elif args[:3]==['-m','pip','install']:
 assert Path.cwd().resolve()==Path(args[args.index('-r')+1]).parent.resolve()
 assert '-e' in args and str(root/'common-python') in args
 if os.environ.get('FAIL_INSTALL'):sys.exit(17)
 if os.environ.get('SLOW_INSTALL'):time.sleep(.25)
 (root/'installed').write_text('new shared dependency')
elif args[:3]==['-m','pip','check']:
 if os.environ.get('FAIL_CHECK'):sys.exit(19)
elif args[:1]==['-']:os.execv(sys.executable,[sys.executable]+args)
elif args[:1]==['-c']:pass # 旧 FastAPI/LangChain 导入成功，无法证明共享依赖完整。
else:raise SystemExit('unexpected invocation '+str(args))
''');fake.chmod(0o755)
shutil.copy2(fake,work/'python3.12')
for owner in ('agent','copilot','knowledge'):
 runtime=work/owner/'backend'; runtime.mkdir(parents=True)
 if owner!='knowledge':
  (runtime/'venv/bin').mkdir(parents=True)
  shutil.copy2(fake,runtime/'venv/bin/python')
 (runtime/'requirements.txt').write_text('-e ../../common-python\nnew-shared-dependency==1.0\n')
runner='source "$1/scripts/dev/lifecycle-lock.sh"; addp_prepare_python_backend "$1" "$2"'
env=dict(os.environ,FIXTURE_ROOT=str(work),PYTHONPATH=str(site),PATH=str(work)+os.pathsep+os.environ['PATH'])
def run(owner='copilot',**flags):
 (work/'calls').unlink(missing_ok=True)
 p=subprocess.run(['bash','-ec',runner,'_',str(work),owner],env=dict(env,**flags),text=True,capture_output=True)
 calls=[json.loads(s) for s in (work/'calls').read_text().splitlines()]
 return p,calls
for owner in ('agent','copilot','knowledge'):
 p,calls=run(owner);assert p.returncode==0,p.stdout+p.stderr
 assert sum(c[:2]==['-m','venv'] for c in calls)==int(owner=='knowledge'),calls
 assert sum(c[:3]==['-m','pip','install'] for c in calls)==1,calls
 assert (work/'installed').exists()
 p,calls=run(owner);assert p.returncode==0,p.stdout+p.stderr
 assert not any(c[:2]==['-m','venv'] or c[:3]==['-m','pip','install'] for c in calls),calls
# 共享输入新增依赖以及实际安装元数据变化都使旧环境失效。
for path,value in ((common/'pyproject.toml','[project]\nname="addp-common"\ndependencies=["new-trace-dependency"]\n'),
                   (metadata/'METADATA','Name: addp-common\nVersion: 1.0\nRequires-Dist: new-trace-dependency\n')):
 path.write_text(value)
 p,calls=run();assert p.returncode==0 and any(c[:3]==['-m','pip','install'] for c in calls),p.stdout+p.stderr
mark=work/'copilot/backend/venv/.addp-dependency-fingerprint'
for flag in ('FAIL_INSTALL','FAIL_CHECK'):
 mark.unlink(missing_ok=True)
 p,calls=run(**{flag:'1'});assert p.returncode!=0 and not mark.exists(),(flag,p.stdout,p.stderr)
# 同一环境并发准备在共享锁内二次检查，只安装一次。
(work/'calls').unlink()
processes=[subprocess.Popen(['bash','-ec',runner,'_',str(work),'copilot'],env=dict(env,SLOW_INSTALL='1'),stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True) for _ in range(3)]
for p in processes:
 out,err=p.communicate(timeout=20);assert p.returncode==0,out+err
calls=[json.loads(s) for s in (work/'calls').read_text().splitlines()]
assert sum(c[:3]==['-m','pip','install'] for c in calls)==1,calls
assert mark.exists()
# 普通 start 必须先判断实际运行状态，未选或活动服务不进入准备。
source=(root/'scripts/dev/start.sh').read_text()
for owner in ('agent','copilot'):
 block=source.split('start_runtime_'+owner+'() (',1)[1].split('\n)\n',1)[0]
 assert block.index('if check_service_running') < block.index('addp_prepare_python_backend'),owner
 assert 'NEED_INSTALL' not in block,owner
print('PASS: Python Backend declaration/environment fingerprints, cwd, missing shared dependency, failure invalidation and shared install lock')
PY
}

test_frontend_dependencies_precede_health_wait() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import os
from pathlib import Path
import subprocess
import sys
import time

root, temporary = map(Path, sys.argv[1:])
source = (root/'scripts/dev/start.sh').read_text()
launch = source[source.index('# 并发启动所有前端\nfor config'):source.index('  end_start_listener_batch', source.index('# 并发启动所有前端\nfor config'))]
for mode in ('success', 'failure', 'running'):
    workspace = temporary/('frontend-dependencies-'+mode)
    (workspace/'fixture/frontend').mkdir(parents=True)
    (workspace/'logs').mkdir()
    (workspace/'.dev-pids').mkdir()
    (workspace/'.dev-pids/fixture-frontend.pid').write_text('111\n')
    script = r'''
set -eu
cd "$CASE_ROOT"
source "$NODE_RUNTIME"
ROOT_DIR="$CASE_ROOT"
source "$(dirname "$NODE_RUNTIME")/../dev/ports.sh"
export NEXT_SERVICE_CLIENT_SECRET=fixture gateway_service_client_secret=fixture GATEWAY_PORT=23456
FRONTEND_BIND_HOST=127.0.0.1
FRONTEND_CONFIGS=("fixture:8180:fixture/frontend:/")
FRONTEND_PID_FILE="$CASE_ROOT/pids"
check_service_running() { [ "$MODE" != running ]; }
ensure_node_modules() {
  touch "$CASE_ROOT/install-started"
  until [ -f "$CASE_ROOT/release-install" ]; do sleep 0.02; done
  [ "$MODE" != failure ] || return 19
  touch "$CASE_ROOT/install-completed"
}
npm() { touch "$CASE_ROOT/server-started"; }
''' + launch + '\ntouch "$CASE_ROOT/health-started"\nwait\n'
    process = subprocess.Popen(['bash', '-c', script], env=dict(os.environ, CASE_ROOT=str(workspace), MODE=mode, NODE_RUNTIME=str(root / "scripts/utils/node-runtime.sh")), stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    try:
        if mode != 'running':
            deadline = time.monotonic()+5
            while not (workspace/'install-started').exists() and time.monotonic()<deadline:
                time.sleep(0.02)
            assert (workspace/'install-started').exists(), mode
            time.sleep(0.1)
            assert not (workspace/'health-started').exists(), 'HTTP timeout began while npm ci was still running'
            assert not (workspace/'server-started').exists(), 'Vite started before dependencies completed'
    finally:
        (workspace/'release-install').touch()
        stdout, stderr = process.communicate(timeout=5)
    assert process.returncode == (19 if mode == 'failure' else 0), (mode, stdout, stderr)
    assert (workspace/'health-started').exists() == (mode != 'failure'), mode
    assert (workspace/'server-started').exists() == (mode == 'success'), mode
    assert (workspace/'install-completed').exists() == (mode == 'success'), mode
    if mode == 'running':
        assert not (workspace/'install-started').exists(), 'reused frontend installed dependencies'
print('PASS: frontend dependency preparation precedes HTTP wait; failed installs stop startup; running frontend is reused')
PY
}

test_frontend_background_stdin_is_detached() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import json
import os
from pathlib import Path
import pty
import signal
import subprocess
import sys
import time

root, temporary = map(Path, sys.argv[1:])
source = (root / 'scripts/dev/start.sh').read_text()
start = source.index('# 并发启动所有前端\nfor config')
launch = source[start:source.index('  end_start_listener_batch', start)]
for job_control in (False, True):
    workspace = temporary / ('frontend-stdin-' + str(job_control))
    (workspace / 'fixture/frontend').mkdir(parents=True)
    (workspace / 'logs').mkdir()
    probe = workspace / 'probe.py'
    probe.write_text('''import json, os
from pathlib import Path
assert 'NEXT_SERVICE_CLIENT_SECRET' not in os.environ
assert 'gateway_service_client_secret' not in os.environ
assert os.environ['GATEWAY_PORT'] == '23456'
is_tty = os.isatty(0)
# Never read from a TTY: the regression records the hazardous descriptor
# without stopping on SIGTTIN or consuming the operator's terminal input.
eof = None if is_tty else os.read(0, 1) == b''
Path(os.environ['CASE_ROOT'], 'stdin.json').write_text(json.dumps({'tty': is_tty, 'eof': eof}))
''')
    script = r'''
set -eu
cd "$CASE_ROOT"
source "$NODE_RUNTIME"
ROOT_DIR="$CASE_ROOT"
source "$(dirname "$NODE_RUNTIME")/../dev/ports.sh"
export NEXT_SERVICE_CLIENT_SECRET=fixture gateway_service_client_secret=fixture GATEWAY_PORT=23456
FRONTEND_BIND_HOST=127.0.0.1
FRONTEND_CONFIGS=("fixture:8180:fixture/frontend:/")
FRONTEND_PID_FILE="$CASE_ROOT/pids"
check_service_running() { return 0; }
ensure_node_modules() { :; }
npm() { "$PROBE_PYTHON" "$CASE_ROOT/probe.py"; }
''' + ('set -m\n' if job_control else '') + launch + '\nwait\n'
    pid, master = pty.fork()
    if pid == 0:
        # A dedicated controlling terminal; no personal services or terminal.
        log = os.open(workspace / 'launcher.log', os.O_WRONLY | os.O_CREAT, 0o600)
        os.dup2(log, 1); os.dup2(log, 2); os.close(log)
        os.execve('/bin/bash', ['bash', '-c', script],
                  dict(os.environ, CASE_ROOT=str(workspace), PROBE_PYTHON=sys.executable, NODE_RUNTIME=str(root / "scripts/utils/node-runtime.sh")))
    try:
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            done, status = os.waitpid(pid, os.WNOHANG)
            if done:
                break
            time.sleep(.01)
        else:
            os.kill(pid, signal.SIGKILL)
            os.waitpid(pid, 0)
            raise AssertionError('isolated frontend launcher timed out')
        assert os.waitstatus_to_exitcode(status) == 0, (workspace / 'launcher.log').read_text()
        actual = json.loads((workspace / 'stdin.json').read_text())
        assert actual == {'tty': False, 'eof': True}, (job_control, actual)
    finally:
        os.close(master)
print('PASS: real frontend launcher detaches stdin under a controlling TTY, with and without job control')
PY
}

test_frontend_bind_host_is_separate_from_service_host() {
  python3 - "$ROOT_DIR" <<'PY'
import sys
from pathlib import Path

source = (Path(sys.argv[1]) / 'scripts/dev/start.sh').read_text()
assert 'FRONTEND_BIND_HOST="${FRONTEND_BIND_HOST:-127.0.0.1}"' in source
assert 'FRONTEND_HEALTH_HOST="${FRONTEND_HEALTH_HOST:-127.0.0.1}"' in source
assert 'npm run dev -- --host "$FRONTEND_BIND_HOST"' in source
assert 'curl -fsS "http://${FRONTEND_HEALTH_HOST}:${port}${health_path}"' in source
assert 'npm run dev -- --host "${SERVICE_HOST:-0.0.0.0}"' not in source
print('PASS: frontend bind and health addresses are explicit and independent of SERVICE_HOST')
PY
}

test_start_batches_listening_ports() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import os
from pathlib import Path
import subprocess
import sys
root, temporary = map(Path, sys.argv[1:])
source = (root/'scripts/dev/start.sh').read_text()
marker = '# 批量阶段共用监听快照' if '# 批量阶段共用监听快照' in source else '# 检查服务是否已在运行'
helpers = source[source.index(marker):source.index('# 编译函数:')].rsplit('# ============================================================',1)[0]
base = r'''
set -eu
YELLOW= RED= NC=
cd "$CASE_ROOT"
lsof() {
  echo "$*" >> calls
  case "$MODE" in
    error) echo 'lsof: failed to scan' >&2; return 1 ;;
    malformed) echo 'not a listener record' ;;
    occupied|parse) printf 'p101\nf1\nn*:8180\nf2\nn[::1]:8180\np102\nf3\nn127.0.0.1:5170\n' ;;
    stale) if [ "$(wc -l < calls | tr -d ' ')" -eq 1 ]; then printf 'p101\nf1\nn*:8180\n'; else return 1; fi ;;
    *) return 1 ;;
  esac
}
ps() {
  case "$2" in
    111) return 0 ;;
    101) echo /Applications/foreign-service ;;
    102) echo /workspace/.dev-bins/addp-other ;;
    *) return 1 ;;
  esac
}
kill() { [ "$1" = -0 ] && [ "$2" = 111 ]; }
'''
for mode in ('empty', 'occupied', 'stale', 'error', 'managed', 'managed-mismatch', 'owned', 'worker', 'dead-process', 'malformed', 'parse'):
    workspace=temporary/('start-ports-'+mode)
    (workspace/'.dev-pids').mkdir(parents=True)
    script=base+helpers+'\n'
    if mode=='managed':
        (workspace/'.dev-pids/managed.pid').write_text('111\n')
        script+='if check_service_running managed 8180; then exit 7; fi\ntouch completed\n'
    elif mode=='managed-mismatch':
        (workspace/'.dev-pids/managed.pid').write_text('111\n')
        script+='addp_dev_owned_listener() { return 1; }\ncheck_service_running managed 8180\ntouch completed\n'
    elif mode=='owned':
        script+='addp_dev_owned_listener() { [ "$1:$2" = "geopython-workflow-engine:18099" ]; }\n'
        script+='if check_service_running geopython-workflow-engine 18099; then exit 7; fi\ntouch completed\n'
    elif mode=='parse':
        script+='scan_start_listeners > parsed\ntouch completed\n'
    elif mode=='worker':
        script+='check_service_running worker\ntouch completed\n'
    elif mode=='dead-process':
        script+='require_started_process alive 111\nrequire_started_process dead 999\ntouch completed\n'
    else:
        script+='if declare -F begin_start_listener_batch >/dev/null; then begin_start_listener_batch; fi\n'
        if mode=='empty':
            script+='for port in 8180 8081 5170 5173 29101 29102; do check_service_running fixture "$port"; done\ntouch batched\n'
            script+='[ "$(wc -l < calls | tr -d " ")" -eq 1 ]\nend_start_listener_batch\ncheck_service_running single 8180\n'
        else:
            script+='check_service_running fixture 8180\n'
        script+='touch completed\n'
    result=subprocess.run(['bash','-c',script],env=dict(os.environ,CASE_ROOT=str(workspace),MODE=mode),capture_output=True,text=True,timeout=10)
    failed=mode in ('occupied','error','dead-process','malformed','managed-mismatch')
    assert (result.returncode!=0)==failed, (mode,result.stdout,result.stderr)
    assert (workspace/'completed').exists()!=failed, mode
    calls=(workspace/'calls').read_text().splitlines() if (workspace/'calls').exists() else []
    assert len(calls)=={'empty':2,'occupied':2,'stale':2,'error':1,'malformed':1,'parse':1}.get(mode,0), (mode,calls)
    for call in calls:
        assert {'-nP','-a','-sTCP:LISTEN','-Fpn'}<=set(call.split()), call
    if mode=='occupied':
        assert '101' in result.stderr and '未受管' in result.stderr
    if mode=='error': assert '无法查询' in result.stderr
    if mode=='parse': assert (workspace/'parsed').read_text().splitlines()==['5170 102','8180 101']
# Exercise the actual frontend health loop: another server answers 200, but our child exits.
workspace=temporary/'frontend-bind-race'
workspace.mkdir()
(workspace/'pids').write_text('fixture:111\n')
health=source[source.index('# 并发等待所有前端的健康检查'):source.index('echo -e "${GREEN}✓ 本次前端清单全部就绪')]
script=base+helpers+r'''
GREEN=
FRONTEND_HEALTH_HOST=127.0.0.1
FRONTEND_CONFIGS=("fixture:8180:unused:/check")
FRONTEND_PID_FILE="$CASE_ROOT/pids"
kill() {
  echo probe >> process-probes
  [ "$(wc -l < process-probes | tr -d ' ')" -eq 1 ]
}
curl() { [ "$2" = "http://127.0.0.1:8180/check" ] || exit 1; touch foreign-http-success; return 0; }
'''+health+'\ntouch completed\n'
result=subprocess.run(['bash','-c',script],env=dict(os.environ,CASE_ROOT=str(workspace),MODE='race'),capture_output=True,text=True,timeout=10)
assert result.returncode!=0 and not (workspace/'completed').exists(), result.stdout+result.stderr
assert (workspace/'foreign-http-success').exists(), 'did not exercise foreign HTTP success'
assert '不能报告就绪' in result.stderr
assert source.count('  begin_start_listener_batch\n')==2, 'backend/frontend must each take a fresh snapshot'
assert source.count('  end_start_listener_batch\n')==2, 'snapshots must end with their launch batch'
assert '--strictPort' in source
assert 'require_started_process "$name" "$pid"' in source
print('PASS: batched startup scans, IPv4/IPv6, stale listeners, managed PIDs, scan errors and dead-process rejection')
PY
}

test_swagger_incremental_generation() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import concurrent.futures
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

root = Path(sys.argv[1])
fixture = Path(sys.argv[2]) / 'swagger-cache'
fixture.mkdir()
script = fixture / 'scripts/swagger/gen-swagger.sh'
script.parent.mkdir(parents=True)
shutil.copy2(root / 'scripts/swagger/gen-swagger.sh', script)
tools = fixture / 'tools'
tools.mkdir()
for module in ('system', 'manager', 'common', 'external'):
    directory = fixture / module / 'backend'
    (directory / 'cmd/server').mkdir(parents=True)
    (directory / 'cmd/server/main.go').write_text('package main\n')
    (directory / 'go.mod').write_text('module example/' + module + '\n')
    (directory / 'go.sum').write_text('dependency v1 hash\n')
(fixture / 'go.work').write_text('workspace\n')
(fixture / 'go.work.sum').write_text('workspace checksums\n')

def tool(name, body):
    path = tools / name
    path.write_text('#!' + sys.executable + '\n' + body)
    path.chmod(0o755)

tool('go', '''import json, os
from pathlib import Path
import sys
root = Path.cwd()
if sys.argv[1:3] == ['version', '-m']:
    print('\\tmod\\tgithub.com/swaggo/swag\\tv1.16.6')
elif sys.argv[1] == 'env':
    print(json.dumps({'GOWORK': str(root / 'go.work'), 'GOFLAGS': os.environ.get('GOFLAGS', '')}))
else:
    for name in ('system', 'manager', 'common'):
        print(json.dumps({'Path': name, 'Main': True, 'Dir': str(root / name / 'backend')}))
    print(json.dumps({'Path': 'external', 'Replace': {'Path': '../external', 'Dir': str(root / 'external/backend')}}))
''')
tool('swag', '''from pathlib import Path
import os, time, sys
if sys.argv[1:] == ['--version']:
    print('swag version v1.16.6')
    sys.exit(0)
root = Path.cwd().parents[1]
with (root / 'calls').open('a') as stream:
    stream.write(Path.cwd().parent.name + '\\n')
time.sleep(float(os.environ.get('SWAG_DELAY', '0')))
output = Path(sys.argv[sys.argv.index('-o')+1])
output.mkdir(exist_ok=True)
prefix = sys.argv[sys.argv.index('--instanceName')+1] + '_' if '--instanceName' in sys.argv else ''
for name in ('docs.go', 'swagger.json', 'swagger.yaml'):
    (output / (prefix + name)).write_text('generated ' + name)
if os.environ.get('SWAG_MUTATE'):
    Path('cmd/server/main.go').write_text('changed while generating')
if os.environ.get('SWAG_FAIL'):
    sys.exit(9)
''')
env = dict(os.environ, PATH=str(tools) + os.pathsep + os.environ['PATH'])

def run(*modules, success=True, **extra):
    result = subprocess.run(['bash', str(script), *modules], cwd=fixture, env=dict(env, **extra), text=True, capture_output=True)
    assert (result.returncode == 0) == success, (result.returncode, result.stdout, result.stderr)
    return result

def calls():
    return len((fixture / 'calls').read_text().splitlines())

run('system', 'manager')
assert calls() == 2
run('system', 'manager')
assert calls() == 2, 'unchanged modules regenerated'
(fixture / 'system/backend/cmd/server/main.go').touch()
run('system')
assert calls() == 2, 'mtime-only changes invalidated content cache'
# Inputs include own annotations, shared types, local replacements, dependencies and tool.
for path in [fixture / p for p in (
    'system/backend/cmd/server/main.go', 'common/backend/cmd/server/main.go',
    'external/backend/cmd/server/main.go', 'external/backend/docs/docs.go',
    'common/backend/.types/model.go', 'system/backend/go.mod',
    'common/backend/go.sum', 'go.work', 'go.work.sum', 'system/backend/.swaggo',
    'system/backend/unimported_handler.go', 'tools/swag', 'scripts/swagger/gen-swagger.sh',
)]:
    previous = calls()
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text((path.read_text() if path.exists() else '') + '\n# changed\n')
    run('system')
    assert calls() == previous + 1, path
handler = fixture / 'system/backend/unimported_handler.go'
handler.unlink()
previous = calls()
run('system')
assert calls() == previous + 1, 'deleted source did not invalidate'
previous = calls()
run('system', GOFLAGS='-tags=swagger')
assert calls() == previous + 1, 'Go environment not included'
run('system')
for name in ('docs.go', 'swagger.json', 'swagger.yaml'):
    path = fixture / 'system/backend/docs' / name
    for change in ('edit', 'delete'):
        previous = calls()
        path.write_text('tampered') if change == 'edit' else path.unlink()
        run('system')
        assert calls() == previous + 1, (name, change)
manifest = fixture / '.dev-state/swagger/manifest.json'
for malformed in ('{', '[]', '{"system": 7}'):
    manifest.write_text(malformed)
    previous = calls()
    run('system')
    assert calls() == previous + 1
# Failed/interrupted generation never publishes a valid record.
(fixture / 'system/backend/docs/docs.go').unlink()
run('system', success=False, SWAG_FAIL='1')
assert not list((fixture / 'system/backend/docs').glob('system_*'))
assert 'system' not in json.loads(manifest.read_text())
previous = calls()
run('system')
assert calls() == previous + 1
(fixture / 'system/backend/docs/docs.go').unlink()
run('system', success=False, SWAG_MUTATE='1')
assert 'system' not in json.loads(manifest.read_text())
run('system')
# Two concurrent invocations only generate once and publish a complete manifest.
manifest.unlink()
previous = calls()
with concurrent.futures.ThreadPoolExecutor(2) as pool:
    futures = [pool.submit(run, 'system', SWAG_DELAY='0.2') for _ in range(2)]
    for future in futures:
        future.result()
assert calls() == previous + 1
# FastAPI reflects environment changes on every export, even with unchanged source.
directory = fixture / 'agent/backend'
directory.mkdir(parents=True)
(directory / 'venv/bin').mkdir(parents=True)
(directory / 'venv/bin/python').symlink_to(sys.executable)
(directory / 'main.py').write_text('import os\nclass App:\n def openapi(self): return {"value": os.environ["SCHEMA_VALUE"]}\napp = App()\n')
run('agent', SCHEMA_VALUE='first')
run('agent', SCHEMA_VALUE='second')
assert json.loads((directory / 'openapi.json').read_text()) == {'value': 'second'}
# A concurrent external edit of a reused document must never be blessed.
(directory / 'main.py').write_text('from pathlib import Path\nPath("../../system/backend/docs/swagger.json").write_text("edited during export")\nclass App:\n def openapi(self): return {}\napp = App()\n')
run('system', 'agent', success=False)
print('PASS: Swagger cache reuse, content/tool/dependency/output invalidation, failures, concurrent generation and live FastAPI export')
PY
}

test_worker_backend_readiness_order() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
from pathlib import Path
import os, re, subprocess
root, fixture = Path(__import__('sys').argv[1]), Path(__import__('sys').argv[2]) / 'worker-order'
fixture.mkdir()
source=(root/'scripts/dev/start.sh').read_text()
helper=source[source.index('report_backend_startup_failure()'):source.index('# 编译 Server 二进制')]
helper+=source[source.index('start_module_workers() ('):source.index('BACKEND_STARTS=()')]
for directory in ('.dev-bins','.dev-pids','logs','scripts/dev'):(fixture/directory).mkdir(parents=True)
__import__('shutil').copyfile(root/'scripts/dev/process-metrics-launch.py', fixture/'scripts/dev/process-metrics-launch.py')
for name in ('fast-worker','slow-worker','failed-worker','delayed-worker'):
 path=fixture/'.dev-bins'/('addp-'+name)
 path.write_text('#!/bin/bash\ntouch "'+name+'-started"\n')
 path.chmod(0o755)
launcher=fixture/'.dev-bins/addp-runtime-log'
# Use the installed interpreter for both temporary scripts. Bash takes
# "launch" as its script path, preserving the launcher's argument checks.
launcher.symlink_to('/bin/bash')
(fixture/'launch').write_text('[ "$1" = --module ] || exit 12\n[ "$3" = --role ] && [ "$4" = worker ] || exit 13\n[ "$5" = -- ] || exit 14\nshift 5\nexec /bin/bash "$@"\n')
# Fast module must launch before the unrelated slow Backend becomes ready.
body='source '+__import__('shlex').quote(str(root/'scripts/dev/worker-units.sh'))+'\nPROJECT_ROOT='+__import__('shlex').quote(str(fixture))+'''\nset -e
MAX_WAIT=60
require_started_process() { kill -0 "$2" 2>/dev/null; }
check_service_running() { return 0; }
curl() { case "$*" in *:1111/*) return 0;; *:2222/*) [ -f slow-ready ];; *) return 1;; esac; }
wait_for_marker() {
  local marker="$1" i
  for i in {1..500}; do [ -f "$marker" ] && return 0; sleep 0.01; done
  printf 'Worker fixture marker not observed: %s\\n' "$marker" >&2
  return 1
}
'''+helper+'''
trap 'for path in .dev-pids/*.pid; do [ ! -f "$path" ] || kill "$(cat "$path")" 2>/dev/null || true; done' EXIT
start_module_workers slow "$$" 2222 slow-worker &
slow=$!
start_module_workers fast "$$" 1111 fast-worker &
fast=$!
wait "$fast"
wait_for_marker fast-worker-started
[ ! -f slow-worker-started ]
touch slow-ready
wait "$slow"
wait_for_marker slow-worker-started
if start_module_workers failed dead 3333 failed-worker; then exit 7; fi
[ ! -f failed-worker-started ]
# Instant connection refusals until second 33 reproduce the full-start incident.
unset SECONDS
SECONDS=0
MAX_WAIT=60
sleep() { SECONDS=$((SECONDS + $1)); }
curl() { [ "$SECONDS" -ge 33 ]; }
start_module_workers delayed "$$" 4444 delayed-worker
unset -f sleep
wait_for_marker delayed-worker-started
sleep() { SECONDS=$((SECONDS + $1)); }
# Backend remains alive but never ready: bounded timeout also prevents Worker launch.
MAX_WAIT=2
curl() { return 1; }
if start_module_workers failed "$$" 3333 failed-worker; then exit 8; fi
[ ! -f failed-worker-started ]
'''
environment = dict(os.environ, ADDP_DEV_PROCESS_METRICS_PLAN='', ADDP_PROCESS_METRICS_DEPLOYMENTS='')
result=subprocess.run(['bash','-c',body],cwd=fixture,env=environment,text=True,capture_output=True,timeout=30)
assert result.returncode==0,(result.returncode,result.stdout,result.stderr,
 {path.name:path.read_text() for path in (fixture/'logs').glob('*.log')})
# Guard ownership and indirect initialization paths at the production entry points.
workers=['security/backend/cmd/worker/main.go','meta/backend/cmd/worker/main.go','quality/backend/cmd/worker/main.go','transfer/backend/cmd/worker/main.go','transfer/backend/cmd/continuous-worker/main.go']
for name in workers:
 content=(root/name).read_text()
 assert not re.search(r'\.(?:Migrate|AutoMigrate|EnsureStore|InitDatabase|PrepareSchema|PrepareDatabase|OpenPlatformInstallation)\(',content),name
 if name == 'security/backend/cmd/worker/main.go':
  assert 'repository.OpenRuntime(cfg.PlatformDatabase())' in content,name
  database=(root/'security/backend/internal/repository/startup_schema.go').read_text()
  runtime=database.split('func OpenRuntime(',1)[1].split('\n}',1)[0]
  for check in ('bootstrap.OpenPlatformRuntime(cfg, "security"', 'schema.Require(db, "security", SchemaVersion)',
                'schema.Require(db, "common", schema.CommonVersion)'):
   assert check in runtime,name
  assert not re.search(r'\b(?:Migrate|MigrateMySQL|AutoMigrate|PrepareDatabase|OpenPlatformInstallation)\(',runtime),name
 elif name == 'meta/backend/cmd/worker/main.go':
  assert 'metaRepo.OpenRuntimeDatabase(cfg)' in content,name
  database=(root/'meta/backend/internal/repository/database.go').read_text()
  runtime=database.split('func OpenRuntimeDatabase(',1)[1].split('\n}',1)[0]
  assert 'RequireRuntime(db)' in runtime and not re.search(r'(?:Migrate|PreparePostgres|PrepareMySQL)\(',runtime),name
  revision=(root/'meta/backend/internal/repository/startup_schema.go').read_text()
  for check in ('schema.Require(db, "common", schema.CommonVersion)', 'schema.Require(db, "meta", SchemaVersion)'):
   assert check in revision,name
 elif name.startswith('transfer/'):
  assert 'repository.OpenDatabase(cfg.PlatformDatabase())' in content,name
  database=(root/'transfer/backend/internal/repository/platform_database.go').read_text()
  runtime=database.split('func OpenDatabase(',1)[1].split('\n}',1)[0]
  for check in ('bootstrap.OpenPlatformRuntime(config, "transfer"', 'schema.Require(db, "common", schema.CommonVersion)',
                'schema.Require(db, "transfer", SchemaVersion)'):
   assert check in runtime,name
  assert not re.search(r'\b(?:Migrate|MigrateMySQL|AutoMigrate|EnsureStore|PrepareDatabase|OpenPlatformInstallation)\(',runtime),name
 else:
  assert 'schema.Require(' in content,name
# Common has two installation entry points: PostgreSQL System startup and the
# explicit MySQL deployment command. Runtime MySQL consumers only read revisions.
common_installers = {
 root/'system/backend/internal/repository/database.go',
 root/'system/backend/cmd/server/mysql_install.go',
}
for path in root.glob('*/backend/**/*.go'):
 if path.name.endswith('_test.go'):continue
 text=path.read_text()
 if 'schema.InitializeCommon(' in text: assert path in common_installers,path
 assert not re.search(r'(?i)(?:common)?(?:execution|runtimehealth)\.EnsureStore\(', text), path
compose=(root/'docker-compose.yml').read_text()
assert 'DB_SCHEMA=metadata' not in compose, 'retired Meta schema in deployment'
for worker,module in [('meta-worker','meta'),('quality-worker','quality'),('security-worker','security'),('transfer-bounded-worker','transfer')]:
 block=re.search(r'^  '+worker+r':.*?(?=^  [a-zA-Z][\w-]*:|\Z)',compose,re.M|re.S).group()
 assert module+'-backend:\n        condition: service_healthy' in block,worker
print('PASS: per-module Worker ordering, independent progress, dead/timeout Backend rejection and migration ownership')
PY
}

test_build_only_stopped_processes() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
import os
from pathlib import Path
import re
import subprocess
import sys

root, temporary = map(Path, sys.argv[1:])
source = (root/'scripts/dev/start.sh').read_text()
start = source.index('if [ "$START_MANAGER_BACKEND" = true ] ||')
end = source.index('\n# ============================================================\n# Phase 2:', start)
phase = source[start:end]
helper = re.search(r'^build_if_service_stopped\(\) \{.*?^\}', source, re.M | re.S)
helper = helper.group(0) if helper else ''
services = ('duckdb', 'manager', 'meta', 'transfer', 'orchestrator', 'develop',
            'service', 'monitor', 'standard', 'model', 'quality', 'security',
            'asset', 'catalog', 'ontology', 'workbench', 'portal', 'graph', 'inference')
workers = ('meta-worker-1', 'quality-worker-1', 'security-worker',
           'transfer-bounded-worker-1', 'transfer-continuous-worker-1')
all_names = set(services + workers)
base = r'''
set -eu
QUALITY_WORKER_UNITS=(quality-worker-1)
META_WORKER_UNITS=(meta-worker-1)
TRANSFER_BOUNDED_WORKER_UNITS=(transfer-bounded-worker-1)
TRANSFER_CONTINUOUS_WORKER_UNITS=(transfer-continuous-worker-1)
YELLOW= GREEN= RED= NC=
cd "$CASE_ROOT"
source "$BUILD_SCRIPT"
check_service_running() {
  printf 'check|%s|%s\n' "$1" "${2:-}" >> events
  [ "$1" != "$CONFLICT" ] || exit 23
  case " $RUNNING " in *" $1 "*) return 1 ;; esac
  return 0
}
record_build() {
  printf 'build|%s\n' "$1" >> events
  [ "$1" != "$FAILED_BUILD" ]
}
build_service() { record_build "$1"; }
build_worker() { record_build "$1-worker"; }
build_transfer_bounded_worker() { record_build transfer-bounded-worker; }
build_transfer_continuous_worker() { record_build transfer-continuous-worker; }
'''
cases = (
    ('all-running', all_names, all_names, set(), '', ''),
    ('all-stopped', all_names, set(), all_names, '', ''),
    ('missing-worker', {'meta', 'meta-worker-1'}, {'meta'}, {'meta-worker-1'}, '', ''),
    ('missing-backend', {'meta', 'meta-worker-1'}, {'meta-worker-1'}, {'meta'}, '', ''),
    ('port-conflict', {'meta', 'meta-worker-1'}, {'meta-worker-1'}, set(), 'meta', ''),
    ('build-failure', {'meta', 'meta-worker-1'}, set(), {'meta', 'meta-worker-1'}, '', 'meta'),
    ('quality-second-missing', {'quality','quality-worker-1','quality-worker-2'}, {'quality','quality-worker-1'}, {'quality-worker-2'}, '', ''),
    ('bounded-second-missing', {'transfer','transfer-bounded-worker-1','transfer-bounded-worker-2'}, {'transfer','transfer-bounded-worker-1'}, {'transfer-bounded-worker-2'}, '', ''),
    ('continuous-second-missing', {'transfer','transfer-continuous-worker-1','transfer-continuous-worker-2'}, {'transfer','transfer-continuous-worker-1'}, {'transfer-continuous-worker-2'}, '', ''),

)
for mode, selected, running, expected, conflict, failed_build in cases:
    workspace = temporary/('build-process-state-'+mode)
    workspace.mkdir()
    flags = []
    for flag in sorted(set(re.findall(r'\$([A-Z_]+)', phase))):
        if not flag.startswith('START_'):
            continue
        name = flag.removeprefix('START_').removesuffix('_BACKEND').lower().replace('_', '-')
        unit_name = name+'-1' if name in ('quality-worker', 'meta-worker', 'transfer-bounded-worker', 'transfer-continuous-worker') else name
        flags.append(f'{flag}={"true" if unit_name in selected else "false"}')
    ports = {name: str(20000 + index) for index, name in enumerate(sorted(set(
        re.findall(r'\$\{?([A-Z_]+PORT)', source))))}
    unit_setup = ''.join(f'\nTRANSFER_{family.upper()}_WORKER_UNITS=(transfer-{family}-worker-1 transfer-{family}-worker-2)\n'
                         for family in ('bounded','continuous') if f'transfer-{family}-worker-2' in selected)
    if 'quality-worker-2' in selected:
        unit_setup += '\nQUALITY_WORKER_UNITS=(quality-worker-1 quality-worker-2)\n'
    script = base+unit_setup+'\n'+'\n'.join(flags)+'\n'+helper+'\n'+phase+'\ntouch completed\n'
    result = subprocess.run(['bash', '-c', script], env=dict(
        os.environ, **ports, CASE_ROOT=str(workspace), BUILD_SCRIPT=str(root/'scripts/dev/build-identity.sh'),
        RUNNING=' '.join(sorted(running)), CONFLICT=conflict, FAILED_BUILD=failed_build),
        capture_output=True, text=True, timeout=10)
    events = [line.split('|') for line in (workspace/'events').read_text().splitlines()]
    builds = [event[1] for event in events if event[0] == 'build']
    assert sorted(builds) == sorted(n[:-2] if n.endswith(('-worker-1','-worker-2')) else n for n in expected), (mode, builds, expected, result.stdout, result.stderr)
    assert (result.returncode != 0) == bool(conflict or failed_build), (mode, result.stdout, result.stderr)
    assert (workspace/'completed').exists() == (not conflict and not failed_build), mode
    checks = {event[1]: event[2] for event in events if event[0] == 'check'}
    assert set(checks) == selected, (mode, checks, selected)
    for name in selected:
        expected_port = '' if name in workers or name.endswith('-worker-2') else ports[name.upper()+'_BACKEND_PORT' if name != 'duckdb' else 'DUCKDB_RUNTIME_PORT']
        assert checks[name] == expected_port, (mode, name, checks[name], expected_port)
print('PASS: running backends/workers skip builds; missing processes build independently; conflicts and build failures stop startup')
PY
}

test_frontend_defaults_match_port_registry() {
  python3 - "$ROOT_DIR" <<'PY'
from pathlib import Path
import os, re, subprocess, sys
root = Path(sys.argv[1])
registry = subprocess.check_output(['bash', '-c', 'source "$1"; addp_dev_port_specs', '_', str(root/'scripts/dev/ports.sh')], text=True)
expected = {variable: preferred for _, variable, preferred in map(str.split, registry.splitlines()) if variable.endswith('_FE_PORT')}
source = (root/'scripts/dev/start.sh').read_text()
assignments = '\n'.join(re.findall(r'^(?:export )?[A-Z_]+_FE_PORT=.*$', source, re.M))
# Hosted deliberately skips local port discovery, so defaults must be complete
# even when no frontend port has been inherited from a developer's .env.
for overridden in (False, True):
    env = {key: value for key, value in os.environ.items() if key not in expected}
    if overridden:
        env.update({key: str(int(value)+1000) for key, value in expected.items()})
    script = 'set -eu\n'+assignments+'\n'+'\n'.join(f'printf "%s\\n" "${{{key}}}"' for key in expected)
    result = subprocess.run(['bash', '-c', script], env=env, capture_output=True, text=True)
    assert result.returncode == 0, result.stderr
    actual = dict(zip(expected, result.stdout.splitlines(), strict=True))
    wanted = {key: env[key] if overridden else value for key, value in expected.items()}
    assert actual == wanted, (actual, wanted)
print('PASS: every frontend has its registered default in Hosted and preserves explicit overrides')
PY
}

test_python_backend_build_identity() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
from pathlib import Path
import json, os, re, shutil, subprocess, sys
root, scratch = map(Path, sys.argv[1:])
work = scratch/'python-build-identity'
for module in ('agent', 'copilot', 'knowledge'):
    backend = work/module/'backend'
    (backend/'venv/bin').mkdir(parents=True)
    (backend/'venv/bin/python').symlink_to(sys.executable)
    (backend/'main.py').write_text('VALUE = 1\n')
    (backend/'requirements.txt').write_text('-r extra.txt\n')
    (backend/'extra.txt').write_text('example==1.0\n')
(work/'common-python/addp_common').mkdir(parents=True)
(work/'common-python/addp_common/source.py').write_text('SHARED = 1\n')
(work/'skills/fixture/agents').mkdir(parents=True)
(work/'skills/fixture/SKILL.md').write_text('fixture skill')
(work/'skills/fixture/agents/addp.yaml').write_text('schema: fixture')
(work/'scripts/dev').mkdir(parents=True)
for name in ('build-identity.sh','lifecycle-lock.sh','start.sh','process-metrics-launch.py'):
    shutil.copy2(root/'scripts/dev'/name, work/'scripts/dev'/name)
subprocess.run(['git','init','-q',str(work)], check=True)
subprocess.run(['git','-C',str(work),'-c','user.name=fixture','-c','user.email=fixture@example.invalid',
                'commit','--allow-empty','-qm','identity fixture'], check=True)
commit = subprocess.check_output(['git','-C',str(work),'rev-parse','HEAD'],text=True).strip()
script = '''set -eu
source "$1/scripts/dev/lifecycle-lock.sh"
source "$1/scripts/dev/build-identity.sh"
cd /
addp_prepare_python_build_identity "$1" "$2"
"$1/$2/backend/venv/bin/python" - <<'IDENTITY'
import json, os
print(json.dumps({key:os.environ[key] for key in (
 'ADDP_BUILD_ID','ADDP_GIT_COMMIT','ADDP_SOURCE_FINGERPRINT','ADDP_BUILT_AT')}))
IDENTITY
'''
def run(module='agent', check=True, **overrides):
    env = dict(os.environ, ADDP_BUILD_ID='inherited-fake', ADDP_GIT_COMMIT='inherited-fake',
               ADDP_SOURCE_FINGERPRINT='inherited-fake', ADDP_BUILT_AT='inherited-fake', **overrides)
    result = subprocess.run(['bash','-c',script,'_',str(work),module],env=env,text=True,capture_output=True)
    if not check:
        return result
    assert result.returncode == 0, result.stdout+result.stderr
    data = json.loads(result.stdout)
    assert data['ADDP_GIT_COMMIT'] == commit, data
    assert re.fullmatch(module+r'-[a-f0-9]{32}',data['ADDP_BUILD_ID']), data
    assert re.fullmatch(r'sha256:[a-f0-9]{64}',data['ADDP_SOURCE_FINGERPRINT']), data
    assert re.fullmatch(r'\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ',data['ADDP_BUILT_AT']), data
    return data
first, second = run(), run()
assert first['ADDP_BUILD_ID'] != second['ADDP_BUILD_ID']
assert first['ADDP_SOURCE_FINGERPRINT'] == second['ADDP_SOURCE_FINGERPRINT']
for path in (work/'agent/backend/main.py', work/'agent/backend/extra.txt',
             work/'agent/backend/prompts/template.txt', work/'agent/backend/migrations/001.sql',
             work/'common-python/addp_common/source.py', work/'skills/fixture/SKILL.md',
             work/'skills/fixture/agents/addp.yaml', work/'scripts/dev/process-metrics-launch.py'):
    before = run()['ADDP_SOURCE_FINGERPRINT']
    path.parent.mkdir(parents=True,exist_ok=True)
    path.write_text(path.read_text()+'\n# changed' if path.exists() else 'new runtime input')
    assert run()['ADDP_SOURCE_FINGERPRINT'] != before, path
    path.unlink()
    # Keep required declarations and launch inputs present for subsequent cases.
    if path.name in ('extra.txt','main.py','source.py','SKILL.md','addp.yaml','process-metrics-launch.py'):
        path.write_text('restored input')
# Deletions and installed dependency metadata must change the real fingerprint.
path = work/'agent/backend/new.py'
path.write_text('new')
before = run()['ADDP_SOURCE_FINGERPRINT']
path.unlink()
assert run()['ADDP_SOURCE_FINGERPRINT'] != before
site = work/'installed'
metadata = site/'fixture-1.0.dist-info'
metadata.mkdir(parents=True)
(metadata/'METADATA').write_text('Name: fixture\nVersion: 1.0\n')
before = run(PYTHONPATH=str(site))['ADDP_SOURCE_FINGERPRINT']
(metadata/'METADATA').write_text('Name: fixture\nVersion: 2.0\n')
assert run(PYTHONPATH=str(site))['ADDP_SOURCE_FINGERPRINT'] != before
before = run()['ADDP_SOURCE_FINGERPRINT']
for relative in ('agent/backend/__pycache__/cache.pyc','agent/backend/logs/process.log',
                 'agent/backend/.env','agent/backend/tests/test_example.py',
                 'agent/backend/venv/cache.txt','common-python/addp_common.egg-info/PKG-INFO'):
    path = work/relative
    path.parent.mkdir(parents=True,exist_ok=True)
    path.write_text('generated or secret')
assert run()['ADDP_SOURCE_FINGERPRINT'] == before
knowledge = run('knowledge')
(work/'knowledge/backend/main.py').write_text('VALUE = 2')
assert knowledge['ADDP_SOURCE_FINGERPRINT'] != run('knowledge')['ADDP_SOURCE_FINGERPRINT']
copilot = run('copilot')
assert copilot['ADDP_SOURCE_FINGERPRINT'] != run()['ADDP_SOURCE_FINGERPRINT']
(work/'skills/fixture/SKILL.md').write_text('agent only changed')
assert run('copilot')['ADDP_SOURCE_FINGERPRINT'] == copilot['ADDP_SOURCE_FINGERPRINT']
(work/'agent/backend/requirements.txt').unlink()
assert run(check=False).returncode != 0
assert run('unknown',check=False).returncode != 0
# Exercise the real shared health consumer in a new process; registry transport is not part of this unit test.
health = '''
import importlib.util,json,os,sys,types
from types import SimpleNamespace
registry=types.ModuleType('addp_common.client.module_registry')
registry.PROCESS_STARTED_AT='process-started'
registry.ModuleRegistration=object
registry.ModuleRegistryClient=object
registry._process_instance_id=lambda:'process-instance'
sys.modules[registry.__name__]=registry
spec=importlib.util.spec_from_file_location('addp_common.module_lifecycle',sys.argv[1])
module=importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
live=module.live_response('copilot')
ready,ok=module.ready_response('copilot',SimpleNamespace(role='business',instance_id='process-instance'),None)
assert ok
for key,value in json.loads(sys.argv[2]).items():
    field={'ADDP_BUILD_ID':'build_id','ADDP_GIT_COMMIT':'git_commit',
           'ADDP_SOURCE_FINGERPRINT':'source_fingerprint','ADDP_BUILT_AT':'built_at'}[key]
    assert live[field]==ready[field]==value
assert live['started_at']==ready['started_at']=='process-started'
'''
subprocess.run([sys.executable,'-c',health,str(root/'common-python/addp_common/module_lifecycle.py'),json.dumps(copilot)],
               env=dict(os.environ,**copilot),check=True)
print('PASS: Python identity derives real source/dependency/skill inputs, overrides inherited identity and reaches shared health')
PY
}

test_python_identity_start_boundary() {
  python3 - "$ROOT_DIR" "$TEST_ROOT" <<'PY'
from pathlib import Path
import os, subprocess, sys
root, scratch = map(Path, sys.argv[1:])
source = (root/'scripts/dev/start.sh').read_text()
for module in ('agent','copilot','knowledge'):
    block = source.split('start_runtime_'+module+'() (',1)[1].split('\n)\n',1)[0]
    for running, failed in ((False,False),(False,True),(True,False)):
        work = scratch/f'identity-start-{module}-{running}-{failed}'
        (work/module/'backend').mkdir(parents=True)
        (work/'.dev-pids').mkdir()
        (work/'.dev-pids'/f'{module}-backend.pid').write_text('existing')
        (work/'mock-bin').mkdir()
        launcher = work/'mock-bin/python3'
        launcher.write_text('#!/bin/bash\necho "spawn:$ADDP_BUILD_ID" >> "$ROOT_DIR/events"\n')
        launcher.chmod(0o755)
        harness = '''set -eu
YELLOW= GREEN= NC= RED=
export ROOT_DIR="$1"; PROJECT_ROOT="$1"
export PATH="$ROOT_DIR/mock-bin:$PATH"
AGENT_BACKEND_PORT=8190; COPILOT_BACKEND_PORT=8087; KNOWLEDGE_BACKEND_PORT=8196
wait_backend_ready() { [ "$1" = knowledge ] && [ "$3" = 8196 ]; }
addp_dev_owned_listener() { [ "$1" = knowledge-backend ] && [ "$2" = 8196 ]; }
cd "$ROOT_DIR"
check_service_running() { [ "$RUNNING" = false ]; }
addp_prepare_python_environment() { return 0; }
addp_prepare_python_backend() { echo deps >> "$ROOT_DIR/events"; }
addp_dev_prepare_database() { echo database >> "$ROOT_DIR/events"; }
addp_prepare_python_build_identity() {
 echo "identity:$2" >> "$ROOT_DIR/events"
 [ "$FAILED" = false ] || return 1
 export ADDP_BUILD_ID="formal-$2"
}
curl() { return 0; }
probe() (
'''+block+'\nwait\n)\nprobe\n'
        result = subprocess.run(['bash','-c',harness,'_',str(work)],capture_output=True,text=True,
             env=dict(os.environ,RUNNING=str(running).lower(),FAILED=str(failed).lower()))
        events = (work/'events').read_text().splitlines() if (work/'events').exists() else []
        prepare = ['deps'] if module == 'knowledge' else ['deps', 'database']
        expected = [] if running else prepare+['identity:'+module]+([] if failed else ['spawn:formal-'+module])
        assert events == expected, (module,running,failed,events,result.stdout,result.stderr)
        assert bool(result.returncode) == failed, (module,result.stdout,result.stderr)
print('PASS: Python startup prepares identity after dependencies/database, refuses failure and leaves running processes untouched')
PY
}

test_python_backend_build_identity
test_python_identity_start_boundary
test_keepalive_cleanup_preserves_requested_scope
test_lifecycle_lock_reclaims_dead_owner
test_frontend_defaults_match_port_registry
test_build_only_stopped_processes
test_model3d_python_dependency_sync
test_python_backend_dependency_sync
test_stop_keeps_system_available_for_deregistration
test_worker_backend_readiness_order
test_swagger_incremental_generation
test_start_batches_listening_ports
test_frontend_dependencies_precede_health_wait
test_frontend_background_stdin_is_detached
test_frontend_bind_host_is_separate_from_service_host
test_parallel_runtime_startup
test_python_dependency_install_lock
test_start_loads_runtime_ownership_in_all_profiles
test_start_reuses_healthy_core_infra
test_dev_port_resolution
test_dev_real_listener_collision
test_dev_owned_listener_matches_recorded_pid
test_dev_runtime_owned_listeners_match_pidfiles
test_spark_native_lifecycle
test_geopython_native_lifecycle
test_hosted_runtime_owned_listener
test_runtime_host_port_advertisement
test_compose_public_port_policy
test_local_stop_rejects_volume_deletion
test_prod_compose_init_health
test_restart_preserves_cache_and_batches_swagger
test_start_selects_module_dependency_union
test_scoped_restart_preserves_other_services
test_lifecycle_lock_rejects_concurrent_owner
test_lifecycle_lock_allows_descendant_inheritance
test_keepalive_style_cleanup_inherits_and_releases_lock
test_lifecycle_lock_reclaims_stale_lock
test_keepalive_delegation_rejects_reused_pid
test_source_fingerprint_excludes_workspace_build_caches
test_atomic_build_rejects_non_workspace_output
test_parallel_build_wait_propagates_failure
test_atomic_build_does_not_replace_binary_on_failure
test_atomic_build_embeds_identity_and_replaces_binary
test_interrupted_build_removes_temporary_binary
test_atomic_build_rejects_source_change
test_all_go_health_routes_use_module_lifecycle
test_lifecycle_lock_records_owner_identity_and_rejects_pid_reuse
test_keepalive_owner_manifest_excludes_preexisting_pids
test_publish_module_declaration_retries_transient_failures
test_jupyter_launcher_dependency_retry

echo "PASS: dev lifecycle lock and atomic build tests"
