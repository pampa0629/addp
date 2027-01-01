#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
if [[ -n "${KNOWLEDGE_POSTGRES_TEST_DSN:-}" ]]; then
    # A linked worktree uses the original checkout's Compose ownership.
    owner=$(git -C "$root" rev-parse --path-format=absolute --git-common-dir)
    source "$(dirname "$owner")/scripts/infra/ports.sh"
    addp_infra_verify_test_postgres_dsn "$KNOWLEDGE_POSTGRES_TEST_DSN"
    # Shared with the Common execution migration tests.
    exec 9>>/tmp/addp-common-postgres-gate.lock
    python3 - <<'PY'
import fcntl
import sys
try:
    fcntl.flock(9, fcntl.LOCK_EX | fcntl.LOCK_NB)
except BlockingIOError:
    sys.exit("Common PostgreSQL gate is already running")
PY
fi
cd "$root/knowledge/backend/executor"
GOWORK=off go test -count=1 -timeout=2m -v ./...
