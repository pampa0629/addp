#!/usr/bin/env bash
# Publish only the two finite expiries from one read-only native snapshot.
set -euo pipefail

out="${1:?metrics directory required}"
file="$out/highgo-password-expiry.prom"
tmp=$(mktemp "$out/.highgo-password-expiry.XXXXXX")
trap 'rm -f "$tmp"' EXIT
if ! (
    export PGPASSWORD="$HIGHGO_APP_PASSWORD" PGSSLMODE=require PGCONNECT_TIMEOUT=3 PGOPTIONS='-c statement_timeout=3000'
    psql -Xw -qAt -h 127.0.0.1 -p 5866 -U "$HIGHGO_USER" -d highgo -v ON_ERROR_STOP=1 <<'SQL'
BEGIN TRANSACTION READ ONLY;
SELECT rolname, floor(extract(epoch FROM rolvaliduntil))::bigint,
       floor(extract(epoch FROM statement_timestamp()))::bigint
FROM pg_catalog.pg_roles
WHERE rolname IN ('business', 'syssso') AND isfinite(rolvaliduntil)
ORDER BY rolname;
COMMIT;
SQL
) 2>/dev/null | awk -F'|' '
    NF != 3 || ($1 != "business" && $1 != "syssso") || seen[$1]++ ||
    $2 !~ /^[0-9]+$/ || $3 !~ /^[0-9]+$/ || $2 <= 0 || $3 <= 0 { bad = 1; next }
    {
      if (NR == 1) timestamp = $3
      if (timestamp != $3) bad = 1
      printf "addp_highgo_password_valid_until_seconds{role=\"%s\"} %s\n", $1, $2
      printf "addp_highgo_password_observed_seconds{role=\"%s\"} %s\n", $1, $3
    }
    END { if (bad || NR != 2 || !seen["business"] || !seen["syssso"]) exit 1 }
' > "$tmp"; then
    rm -f "$file"
    exit 1
fi
chmod 0644 "$tmp"
mv -f "$tmp" "$file"
