#!/bin/bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"
FRONTEND_HEALTH_HOST="${FRONTEND_HEALTH_HOST:-127.0.0.1}"
HEALTH_TIMEOUT="${ADDP_CONSOLE_FRONTEND_HEALTH_TIMEOUT:-2}"

source "${SCRIPT_DIR}/ports.sh"
source "${SCRIPT_DIR}/console-frontend-manifest.sh"

# Keep the probe aligned with the active workspace allocation without loading
# the application .env or exposing any credentials to the health log.
if [ -f "${ROOT_DIR}/.dev-state/ports.env" ]; then
  # shellcheck disable=SC1091
  source "${ROOT_DIR}/.dev-state/ports.env"
fi

# Use saved, workspace-owned ports when available. Fall back to the declared
# defaults for a read-only probe before start.sh has created ports.env.
while read -r _name variable preferred; do
  if [ -z "${!variable:-}" ]; then
    printf -v "$variable" '%s' "$preferred"
  fi
done < <(addp_dev_port_specs)

check_url() {
  curl -fsS --connect-timeout "$HEALTH_TIMEOUT" --max-time "$HEALTH_TIMEOUT" "$1" >/dev/null 2>&1
}

if ! check_url "http://${FRONTEND_HEALTH_HOST}:${CONSOLE_FE_PORT:-5170}/"; then
  echo "console-unavailable port=${CONSOLE_FE_PORT:-5170}"
  exit 2
fi

failures=()
while IFS=: read -r module port dir route; do
  [ -n "$module" ] || continue
  if ! check_url "http://${FRONTEND_HEALTH_HOST}:${port}/"; then
    failures+=("${module}:${port}:root")
  elif ! check_url "http://${FRONTEND_HEALTH_HOST}:${port}/module-ui/${route}/"; then
    failures+=("${module}:${port}:module-ui/${route}")
  fi
done <<EOF
$(console_menu_frontend_manifest)
EOF

if [ "${#failures[@]}" -gt 0 ]; then
  printf 'unhealthy %s\n' "${failures[@]}"
  exit 1
fi
echo "healthy console=${CONSOLE_FE_PORT:-5170} modules=21"
