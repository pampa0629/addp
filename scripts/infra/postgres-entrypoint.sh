#!/bin/sh
set -eu

: "${POSTGRES_USER:=postgres}"
: "${POSTGRES_DB:=$POSTGRES_USER}"
: "${POSTGRES_PASSWORD:?PostgreSQL deployment password required}"
: "${PGDATA:=/var/lib/postgresql/data/pgdata}"

# docker-compose.infra.yml keeps the official image command (`postgres`) while
# replacing its entrypoint for the non-root bootstrap path.  The official
# entrypoint normally consumes that command token before invoking postgres.
# Consume it here as well so the server receives only actual options.
if [ "${1:-}" = postgres ]; then
  shift
fi

mkdir -p "$PGDATA"
if [ ! -s "$PGDATA/PG_VERSION" ]; then
  password_file=$(mktemp)
  trap 'rm -f "$password_file"' EXIT
  printf '%s\n' "$POSTGRES_PASSWORD" >"$password_file"
  chmod 600 "$password_file"
  initdb --username="$POSTGRES_USER" --pwfile="$password_file" "$PGDATA"
  rm -f "$password_file"
  trap - EXIT

  # Keep the bootstrap server as the container's long-lived server. Calling
  # pg_ctl or kill from the image user is rejected by some ARM64 builds even
  # though initdb and the server run under the same nominal UID. Running one
  # child and forwarding container signals avoids that image-specific path.
  postgres -D "$PGDATA" "$@" &
  bootstrap_pid=$!
  forward_signal() {
    kill -TERM "$bootstrap_pid" 2>/dev/null || true
  }
  trap forward_signal TERM INT
  ready=0
  i=0
  while [ "$i" -lt 60 ]; do
    if pg_isready -U "$POSTGRES_USER" >/dev/null 2>&1; then
      ready=1
      break
    fi
    sleep 1
    i=$((i + 1))
  done
  if [ "$ready" -ne 1 ]; then
    kill "$bootstrap_pid" 2>/dev/null || true
    wait "$bootstrap_pid" 2>/dev/null || true
    echo 'PostgreSQL bootstrap did not become ready' >&2
    exit 1
  fi

  export PGUSER="$POSTGRES_USER"
  psql -v ON_ERROR_STOP=1 --no-password --no-psqlrc --dbname postgres --set db="$POSTGRES_DB" <<'SQL'
SELECT format('CREATE DATABASE %I', :'db') WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = :'db') \gexec
SQL
  psql -v ON_ERROR_STOP=1 --no-password --no-psqlrc --dbname postgres --set db=template_postgis <<'SQL'
SELECT format('CREATE DATABASE %I IS_TEMPLATE true', :'db') WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = :'db') \gexec
SQL
  for db in template_postgis "$POSTGRES_DB"; do
    psql -v ON_ERROR_STOP=1 --no-password --no-psqlrc --dbname "$db" <<'SQL'
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS postgis_topology;
CREATE EXTENSION IF NOT EXISTS fuzzystrmatch;
CREATE EXTENSION IF NOT EXISTS postgis_tiger_geocoder;
SQL
  done
  wait "$bootstrap_pid"
  exit $?
fi

exec postgres "$@"
