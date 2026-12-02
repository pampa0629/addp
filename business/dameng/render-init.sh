#!/usr/bin/env bash
# Read the fixture account password from stdin. Output is private SQL for DISQL.
set -euo pipefail
password=
IFS= read -r password || [[ -n "$password" ]]
if [[ -z "$password" || "$password" == *$'\r'* ]] || IFS= read -r extra || [[ -n "$extra" ]]; then
    echo 'Expected one nonempty password line.' >&2
    exit 1
fi
quoted=${password//\"/\"\"}
literal=${quoted//\'/\'\'}
cat <<SQL
SET DEFINE OFF
DECLARE
    user_count INTEGER;
BEGIN
    SELECT COUNT(*) INTO user_count FROM DBA_USERS WHERE USERNAME = 'ADDP_BUSINESS';
    IF user_count = 0 THEN
        EXECUTE IMMEDIATE 'CREATE USER ADDP_BUSINESS IDENTIFIED BY "$literal"';
    END IF;
END;
/
ALTER USER ADDP_BUSINESS IDENTIFIED BY "$quoted";
SQL
cat "$(dirname "$0")/init.sql"
