#!/bin/bash

# Machine-readable Console menu manifest consumer. The TSV is the single
# source for module name, port variable, Vite directory and module-ui route.
console_menu_frontend_manifest() {
  local module port_var dir route
  while IFS=$'\t' read -r module port_var dir route; do
    [[ -z "$module" || "$module" = \#* ]] && continue
    printf '%s:%s:%s:%s\n' "$module" "${!port_var}" "$dir" "$route"
  done < "${SCRIPT_DIR}/console-frontends.tsv"
}
