#!/usr/bin/env bash
# Runs inside the DM8 ARM64 trial container.
set -euo pipefail
fixture=/etc/addp-dameng
credentials=/run/addp-dameng
marker=/opt/dmdata/DAMENG/.addp-fixture-ready
sql() {
    local user=$1 password
    password=$(cat "$credentials/$user")
    {
        printf 'SET DEFINE OFF\nCONNECT %s/"%s"@127.0.0.1:5236\n' "$user" "${password//\"/\"\"}"
        cat
    } | timeout 60 /opt/dmdbms/bin/disql -S /nolog
}
verify() {
    local result
    result=$(sql ADDP_BUSINESS <<'SQL'
SET HEADING OFF
SET FEEDBACK OFF
SELECT 'ADDP_' || 'DM_OK' AS probe_result FROM ADDP_ENGINE_PROBE WHERE ID = 1 AND ENGINE_NAME = 'DM8 ARM64 technical fixture';
EXIT;
SQL
    ) && grep -Eq '^[[:space:]]*([0-9]+[[:space:]]+)?ADDP_DM_OK[[:space:]]*$' <<<"$result"
}
case ${1:-} in
    verify) verify ;;
    initialize)
        [[ ! -f "$marker" ]] || exit 0
        for ((i=0; i<120; i++)); do
            if (: >/dev/tcp/127.0.0.1/5236) 2>/dev/null; then break; fi
            sleep 2
        done
        result=$(bash "$fixture/render-init.sh" < "$credentials/ADDP_BUSINESS" | sql SYSDBA 2>&1)
        if grep -Eq '\[-[0-9]+\]' <<<"$result" || ! verify; then
            echo 'DM8 fixture initialization failed.' >&2
            grep -Eo '\[-[0-9]+\]' <<<"$result" | sort -u >&2
            exit 1
        fi
        touch "$marker"
        ;;
    *) exit 2 ;;
esac
