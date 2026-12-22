#!/usr/bin/env bash
# ADDP_T2_HOSTED_ONLY=starrocks
# ADDP_T2_INPUT_FILES=business/docker-compose.yml business/starrocks/ common/api/ common/contentio/ common/datatype/ common/engine/certification/starrocks/ common/engine/plugin/ common/engine/plugins/objectstore/ common/engine/plugins/shared/ common/engine/plugins/starrocks/ common/engine/workflowaccess/ common/format/ common/go.mod common/go.sum common/inference/ common/jsonmap/ common/middleware/i18n/ common/mimetype/ common/models/ common/query/ common/resourcetree/ common/resume/ scripts/test/readonly-sql-consumer-flow-online.py
# The Business owner manages disposable docker run / docker rm resources.
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
ADDP_STARROCKS_ADMISSION_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-starrocks-admission.XXXXXX")
export ADDP_STARROCKS_ADMISSION_DIR
ADDP_STARROCKS_ADMISSION_DIR=$(cd "$ADDP_STARROCKS_ADMISSION_DIR" && pwd -P)
ARTIFACT_DIR=${ADDP_STARROCKS_ARTIFACT_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/addp-starrocks-evidence.XXXXXX")}
mkdir -p "$ARTIFACT_DIR"
cleanup() {
    local status=$?
    trap - EXIT INT TERM
    python3 "$ROOT_DIR/business/starrocks/admission.py" stop || status=1
    for evidence in facts.json cleanup.json backend-readiness.json image-build.json schema-initialization.json business-lifecycle.json business-launch.json; do
        [ ! -f "$ADDP_STARROCKS_ADMISSION_DIR/$evidence" ] || cp "$ADDP_STARROCKS_ADMISSION_DIR/$evidence" "$ARTIFACT_DIR/$evidence"
    done
    printf 'exit_code=%s\n' "$status" > "$ARTIFACT_DIR/result.txt"
    if [ ! -f "$ADDP_STARROCKS_ADMISSION_DIR/state.json" ]; then
        rm -rf "$ADDP_STARROCKS_ADMISSION_DIR"
    fi
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
python3 "$ROOT_DIR/business/starrocks/admission.py" start
export ADDP_STARROCKS_INTEGRATION=1
(cd "$ROOT_DIR/common" && GOWORK=off go test ./engine/certification/starrocks -run '^TestAdmission' -count=1 -v) 2>&1 | tee "$ARTIFACT_DIR/admission.log"
! grep -q -- '--- SKIP:' "$ARTIFACT_DIR/admission.log"
for required in PreparedReadPrecisionAndLeastPrivilege ValidatedStatementAndNativeTransactionBoundary NativeVisibleCatalogAndFieldFacts NativeDecimalProtocolLengths PreparedSourceReplacementIsNotBound; do
    grep -q -- "--- PASS: TestAdmission${required} " "$ARTIFACT_DIR/admission.log" || {
        echo "StarRocks admission requires the actual ${required} test" >&2
        exit 1
    }
done
verify_provider() {
    local log=$1 pattern=$2
    shift 2
    (cd "$ROOT_DIR/common" && GOWORK=off go test ./engine/plugins/starrocks -run "$pattern" -count=1 -v) 2>&1 | tee "$log"
    if grep -q -- '--- SKIP:' "$log"; then exit 1; fi
    for required in "$@"; do
        grep -q -- "--- PASS: TestIntegration${required} " "$log" || exit 1
    done
}
providers=(ProviderCatalogAndBatch ProviderPreparedQueryAndNativeResultTypes ProviderGuardedReadSession)
SYSTEM_STARROCKS_PROBE_CA_FILE='' verify_provider "$ARTIFACT_DIR/provider.log" '^TestIntegrationProvider' "${providers[@]}"
python3 "$ROOT_DIR/business/starrocks/admission.py" tls
SYSTEM_STARROCKS_PROBE_CA_FILE="$ADDP_STARROCKS_ADMISSION_DIR/cert" verify_provider \
    "$ARTIFACT_DIR/provider-tls.log" '^TestIntegration(Provider|TLS)' "${providers[@]}" \
    TLSGrantTarget TLSRejectsUntrustedConnections TLSRepeatedCatalogLookup
python3 "$ROOT_DIR/business/starrocks/admission.py" persistence
(cd "$ROOT_DIR" && python3 - <<'AUDIT'
from importlib import import_module
fixture = import_module('business.starrocks.admission')
flow = import_module('scripts.test.readonly-sql-consumer-flow-online')
audit = fixture.read_business_audit()
if not flow.audit_business_selects('', audit):
    raise SystemExit('native StarRocks audit did not record the disposable reader business SELECT')
print('STARROCKS_NATIVE_BUSINESS_AUDIT_PASS')
AUDIT
)
python3 - "$ARTIFACT_DIR/admission-policy.json" <<'POLICY'
import json, sys
from pathlib import Path
Path(sys.argv[1]).write_text(json.dumps({
    'result': 'passed',
    'read_only_boundary': 'validated_statement',
    'database_read_only_transaction': False,
    'provider_implemented': False,
    'scope': 'native protocol, shared SQL guard, single-statement prepared read and visible catalog',
    'explicit_transaction_prepared_query': False,
    'cross_statement_snapshot': False,
    'guarded_read_binding': False,
    'prepared_source_replacement': 'native_reanalysis_reads_replacement_view',
}, indent=2))
POLICY
python3 - "$ARTIFACT_DIR/provider-policy.json" <<'POLICY'
import json, sys
from pathlib import Path
Path(sys.argv[1]).write_text(json.dumps({
    'result': 'passed',
    'provider_implemented': True,
    'scope': 'default_catalog ordinary tables, catalog facts, batch preview and parameterized query',
    'guarded_statement_read': True,
    'native_business_audit_calibrated': True,
    'read_only_boundary': 'validated_statement',
    'database_read_only_transaction': False,
    'cross_statement_snapshot': False,
    'platform_t4_verified': False,
}, indent=2))
POLICY
