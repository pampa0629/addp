#!/bin/bash

set -euo pipefail

gate_name=${1:?gate name is required}
shift

if [ "$#" -eq 0 ]; then
  echo "$gate_name gate has no registered paths." >&2
  exit 2
fi

event_name=${ADDP_CI_EVENT:?ADDP_CI_EVENT is required}
head_revision=${ADDP_CI_HEAD:?ADDP_CI_HEAD is required}
github_output=${GITHUB_OUTPUT:?GITHUB_OUTPUT is required}

output_key=${ADDP_CI_OUTPUT_KEY:-run}

select_gate() {
  echo "$output_key=true" >> "$github_output"
  echo "$gate_name gate selected: $1."
  exit 0
}

if [[ "${ADDP_CI_FORCE:-false}" == "true" ]]; then
  select_gate "forced by caller"
fi

if [[ "$event_name" == "workflow_dispatch" ||
      ( "$event_name" == "schedule" && -z "${ADDP_CI_SCHEDULE_BASE:-}" ) ]]; then
  select_gate "$event_name event"
fi

if [[ "$event_name" == "pull_request" ]]; then
  diff_base=$(python3 "$(dirname "${BASH_SOURCE[0]}")/../test/changed-gate.py" --ci-pr-base)
elif [[ "$event_name" == "schedule" ]]; then
  diff_base=$ADDP_CI_SCHEDULE_BASE
elif [[ "$event_name" == push && "${GITHUB_REF:-}" == refs/heads/main && -n "${ADDP_CI_MAIN_BASE:-}" ]]; then
  if [[ "$ADDP_CI_MAIN_BASE" == 0000000000000000000000000000000000000000 ]]; then
    select_gate "no reliable main push base"
  fi
  diff_base=$ADDP_CI_MAIN_BASE
  if [[ "${ADDP_CI_BEFORE:-}" == "$head_revision" ]]; then
    diff_base=$head_revision  # Image-only selection
  fi
elif [[ "$event_name" == "push" && -n "${ADDP_CI_BEFORE:-}" && "$ADDP_CI_BEFORE" != "0000000000000000000000000000000000000000" ]]; then
  diff_base=$ADDP_CI_BEFORE
elif git rev-parse --verify "$head_revision^" >/dev/null 2>&1; then
  diff_base="$head_revision^"
else
  select_gate "no parent revision is available"
fi

changed_paths=$(mktemp)
trap 'rm -f -- "$changed_paths"' EXIT
if [[ "${ADDP_CI_RELEASE_SELECTION:-false}" == "true" ]]; then
  python3 "$(dirname "${BASH_SOURCE[0]}")/select-module-gate.py" \
    --release-paths "$diff_base" "$head_revision" > "$changed_paths"
else
  python3 "$(dirname "${BASH_SOURCE[0]}")/../test/changed-gate.py" \
    --runtime-paths "$diff_base" "$head_revision" > "$changed_paths"
fi
while IFS= read -r -d '' changed_path; do
  for registered_pattern in "$@"; do
    if [[ "$changed_path" == $registered_pattern ]]; then
      # Service builds System cmd/server without the Online command or audit receiver tests.
      # Keep explicit registrations and check every other path in a mixed change.
      if [[ "${ADDP_CI_RELEASE_WORKFLOW_JOB:-}" == service-postgres &&
            "$registered_pattern" == 'system/backend/*' &&
            ( "$changed_path" == system/backend/cmd/online-test-fixture/main.go ||
              "$changed_path" == system/backend/internal/auditarchive/receiver_postgres_test.go ||
              "$changed_path" == system/backend/internal/auditarchive/testdata/start-audit-source.sh ) &&
            ( "$event_name" != push || "$diff_base" == "${ADDP_CI_BEFORE:-}" ) ]]; then
        continue
      fi
      if [[ "$changed_path" == ".github/workflows/release-and-t2-gates.yml" &&
            -n "${ADDP_CI_RELEASE_WORKFLOW_JOB:-}" ]]; then
        unchanged=$(python3 "$(dirname "${BASH_SOURCE[0]}")/select-module-gate.py" \
          --release-workflow-job "$ADDP_CI_RELEASE_WORKFLOW_JOB" "$diff_base" "$head_revision")
        if [[ "$unchanged" == "true" ]]; then
          echo "$gate_name gate: its workflow inputs are unchanged."
          break
        fi
      fi
      # The Release reader verifies this service only on a normal main merge.
      if [[ "$gate_name" == "Service PostgreSQL" && "${ADDP_CI_RELEASE_WORKFLOW_JOB:-}" == service-postgres &&
            "${ADDP_CI_RELEASE_SELECTION:-}" == true && "$event_name" == push && "$output_key" == run &&
            "${GITHUB_REF:-}" == refs/heads/main && "$diff_base" == "${ADDP_CI_BEFORE:-}" &&
            -n "${GITHUB_REPOSITORY:-}" && "${ADDP_CI_PR_provider_service:-}" =~ ^"https://github.com/$GITHUB_REPOSITORY/actions/runs/"[0-9]+/job/[0-9]+$ ]]; then
        echo "run=false" >> "$github_output"
        echo "$gate_name gate: reused successful same-tree PR job $ADDP_CI_PR_provider_service"
        if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
          echo "- Service PostgreSQL: $ADDP_CI_PR_provider_service" >> "$GITHUB_STEP_SUMMARY"
        fi
        exit 0
      fi
      # Only the Platform image selector publishes this verified PR job URL.
      if [[ "$gate_name" == "Production owner registration" && "$event_name" == "push" &&
            "${GITHUB_REF:-}" == refs/heads/main && "${ADDP_CI_RELEASE_SELECTION:-}" != true &&
            "$diff_base" == "${ADDP_CI_BEFORE:-}" && -n "${GITHUB_REPOSITORY:-}" &&
            "${ADDP_CI_PR_production_owner:-}" =~ ^"https://github.com/$GITHUB_REPOSITORY/actions/runs/"[0-9]+/job/[0-9]+$ ]]; then
        echo "$output_key=false" >> "$github_output"
        echo "$gate_name gate: reused successful same-tree PR job $ADDP_CI_PR_production_owner"
        exit 0
      fi
      select_gate "$changed_path matches $registered_pattern"
    fi
  done
done < "$changed_paths"

echo "$output_key=false" >> "$github_output"
echo "$gate_name gate skipped: no registered path changed."
