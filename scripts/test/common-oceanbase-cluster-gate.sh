#!/usr/bin/env bash
# ADDP_T2_INPUT_FILES=common/execution/ common/schema/ common/infra/database/ meta/backend/internal/repository/ meta/backend/internal/service/ scripts/test/platform-oceanbase-cluster.sh scripts/test/platform-oceanbase-cluster_test.py
# ADDP_T2_EXECUTION_INPUT_FILES=scripts/test/common-oceanbase-cluster-gate.sh scripts/test/platform-oceanbase-cluster.sh scripts/test/platform-oceanbase-cluster_test.py
# ADDP_T2_REQUIRED_ENV=ADDP_OCEANBASE_3NODE_RUNNER

set -Eeuo pipefail

if [[ ${ADDP_OCEANBASE_3NODE_RUNNER:-} != 1 ]]; then
  echo "common-oceanbase-cluster requires the dedicated three-node runner" >&2
  exit 2
fi

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
sizes=${ADDP_TEST_CATALOG_FEED_SIZES:-401,1601}
summary_dir=${ADDP_OCEANBASE_CLUSTER_EVIDENCE_DIR:-}
if [[ -z $summary_dir ]]; then
  summary_dir=$(mktemp -d "${TMPDIR:-/tmp}/addp-oceanbase-cluster.XXXXXX")
  cleanup_summary=1
else
  cleanup_summary=0
  mkdir -p "$summary_dir"
fi
trap 'if [[ $cleanup_summary == 1 ]]; then rm -rf "$summary_dir"; fi' EXIT

summary="$summary_dir/summary.tsv"
: >"$summary"
IFS=',' read -r -a requested_sizes <<<"$sizes"
for size in "${requested_sizes[@]}"; do
  case "$size" in
    401|1601|3201) ;;
    *) echo "unsupported catalog feed size: $size" >&2; exit 2 ;;
  esac
  log="$summary_dir/size-$size.log"
  echo "[common-oceanbase-cluster] size=$size" >&2
  if ! (
    cd "$root"
    env -u ADDP_TEST_OCEANBASE_META_LAYOUT \
      ADDP_TEST_CATALOG_FEED_SIZE="$size" \
      ADDP_TEST_OCEANBASE_SYSTEM_HTTP=meta-scan \
      bash scripts/test/platform-oceanbase-cluster.sh
  ) >"$log" 2>&1; then
    cat "$log" >&2
    exit 1
  fi
  grep -q '^stage=complete$' "$log"
  grep -q '^cleanup=passed$' "$log"
  grep -q "rows=$size" "$log"
  total=$(grep -m1 "rows=$size" "$log" | sed -E 's/.*total=([^ ]+).*/\1/')
  printf '%s\t%s\t%s\n' "$size" "$total" "$log" >>"$summary"
done

cat "$summary"
