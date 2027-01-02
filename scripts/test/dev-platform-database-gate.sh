#!/usr/bin/env bash
# Exercises the native development installer against its own Compose-labelled PostgreSQL.
set -euo pipefail
repo=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
ROOT_DIR=$(cd "$work" && pwd -P)
work=$ROOT_DIR
image=public.ecr.aws/docker/library/postgres:15@sha256:74e110c41804365e3915fcc09d5e7a1eff50161aaa94d5da0e58e0cd75ae509c
capability=keyword
if [[ "$#" != 0 ]]; then
  [[ "$#" = 2 && "$1" = --vector-image && "$2" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo 'expected --vector-image IMAGE_ID' >&2; exit 2; }
  image=$2
  capability=vector
fi
falkor_project=""
cleanup() {
  local result=$?
  if [[ -n "$falkor_project" ]]; then "${falkor[@]}" down -v >/dev/null || result=1; fi
  if [[ -s "$work/container.id" ]]; then docker rm -fv "$(cat "$work/container.id")" >/dev/null || result=1; fi
  rm -rf "$work"
  exit "$result"
}
trap cleanup EXIT
mkdir -p "$work"/{scripts/dev,scripts/infra,scripts/utils,.dev-bins}
cp "$repo/scripts/infra/module-database.py" "$work/scripts/infra/"
cp "$repo/scripts/utils/private-state.py" "$work/scripts/utils/"
cp "$repo/scripts/dev/platform-database.sh" "$work/scripts/dev/"
cp "$repo/scripts/infra/"{platform-database,ports}.sh "$work/scripts/infra/"
cp "$repo/scripts/utils/"{observability-env.sh,run-with-timeout.py} "$work/scripts/utils/"
source "$work/scripts/dev/platform-database.sh"
source "$work/scripts/infra/ports.sh"
# A foreign working_dir in the live addp-infra project invalidates its entire
# discovery snapshot. Use a private project for both selection and installation.
pg_project="addp-dev-platform-postgres-$$"
prepare_fixture_database() {
  addp_dev_prepare_database "$1" "$pg_project"
}
unset ADDP_DATABASE_RUNTIME_MODULES ADDP_DATABASE_RUNTIME_USER ADDP_DATABASE_RUNTIME_PASSWORD ADDP_ONLINE_HOST ADDP_ONLINE_HOSTED ADDP_INFRA_DATABASE_PROVIDER ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD
export ADDP_DEV_ENV_READY=1 PROJECT_ROOT="$work"
export POSTGRES_DB=addp_test POSTGRES_HOST=127.0.0.1 POSTGRES_USER=postgres
POSTGRES_PASSWORD=$(openssl rand -hex 24)
export POSTGRES_PASSWORD
docker run -d --cidfile "$work/container.id" --name "$pg_project" \
  --label "com.docker.compose.project=$pg_project" --label com.docker.compose.service=postgres \
  --label "com.docker.compose.project.working_dir=$ROOT_DIR" -e POSTGRES_DB -e POSTGRES_USER -e POSTGRES_PASSWORD \
  -p 127.0.0.1::5432 "$image" >/dev/null
pg() {
  PGPASSWORD="$POSTGRES_PASSWORD" docker exec -i -e PGPASSWORD "$(cat "$work/container.id")" \
    psql -XwAtq -h 127.0.0.1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 "$@"
}
for ((i=0;i<90;i++)); do
  if [[ "$(pg -c 'SELECT current_database()' 2>/dev/null)" == addp_test ]]; then break; fi
  sleep 1
done
[[ "$(pg -c 'SELECT current_database()')" == addp_test ]]
addp_dev_select_database "$pg_project"
[[ "$ADDP_INFRA_DATABASE_PROVIDER" == postgres ]]
POSTGRES_PORT=$(addp_infra_mapped_port "$(cat "$work/container.id")" 5432)
export POSTGRES_PORT
(cd "$repo/system/backend" && GOWORK=off go build -o "$work/.dev-bins/addp-system" ./cmd/server)
cd "$work"
prepare_fixture_database system
pg -c "SELECT version,dirty FROM system.schema_migrations"
# Reproduce a pre-016 installation only in this gate's disposable container.
# Revision 4 also shipped briefly with 016 already recorded on fresh installs.
common_version=$(pg -c 'SELECT version FROM common.startup_schema_revision')
pg <<'SQL'
DROP VIEW common.knowledge_task_executions;
DELETE FROM common.execution_schema_migrations WHERE version='016_knowledge_execution_scope.sql';
UPDATE common.startup_schema_revision SET version=4;
INSERT INTO common.task_executions(tenant_id,execution_id,module,source,task_type,trigger_type,status,created_at,updated_at)
 VALUES (71,'pre-016','transfer','transfer','sync','manual','pending',now(),now());
SQL
prepare_fixture_database system
pg <<'SQL'
DO $check$
BEGIN
  IF NOT EXISTS (SELECT FROM common.execution_schema_migrations WHERE version='016_knowledge_execution_scope.sql')
     OR to_regclass('common.knowledge_task_executions') IS NULL THEN
    RAISE EXCEPTION 'Common 4 upgrade did not install execution 016';
  END IF;
END
$check$;
SQL
[[ "$common_version" -gt 4 && "$(pg -c 'SELECT version FROM common.startup_schema_revision')" == "$common_version" ]]
pg -c "UPDATE common.startup_schema_revision SET version=4"
prepare_fixture_database system
[[ "$(pg -c 'SELECT version FROM common.startup_schema_revision')" == "$common_version" ]]
[[ "$(pg -c "SELECT count(*) FROM common.task_executions WHERE execution_id='pre-016' AND status='pending'")" == 1 ]]
[[ "$(pg -c "SELECT count(*) FROM common.knowledge_task_executions WHERE execution_id='pre-016'")" == 0 ]]
pg -c "DELETE FROM common.task_executions WHERE execution_id='pre-016'"
echo 'Common 4 upgraded with and without preinstalled execution 016; pending peer preserved and isolated.'
PGOPTIONS='-c default_transaction_read_only=on' prepare_fixture_database system
# Exercise the actual pre-stop binary. A usable parent login must never mask a revoked private login.
(
  export ADDP_DATABASE_RUNTIME_MODULES=system
  export ADDP_DATABASE_RUNTIME_USER="$POSTGRES_USER" ADDP_DATABASE_RUNTIME_PASSWORD="$POSTGRES_PASSWORD"
  private="$work/.dev-state/database-runtime"
  mkdir -p -m 700 "$private"
  password=$(openssl rand -hex 24)
  (umask 077; printf 'ADDP_DATABASE_RUNTIME_USER=addp_system_runtime\nADDP_DATABASE_RUNTIME_PASSWORD=%s\n' "$password" > "$private/system.env")
  pg <<SQL
CREATE ROLE addp_system_runtime LOGIN PASSWORD '$password';
GRANT USAGE ON SCHEMA system,common TO addp_system_runtime;
GRANT SELECT ON system.schema_migrations, system.schema_migration_checksums, common.startup_schema_revision TO addp_system_runtime;
SQL
  verify=(python3 scripts/infra/module-database.py verify "$work" system "$work/.dev-bins/addp-system")
  "${verify[@]}"
  pg -c 'REVOKE SELECT ON system.schema_migration_checksums FROM addp_system_runtime'
  if "${verify[@]}" >"$work/system-private.log" 2>&1; then exit 1; fi
  grep -q 'read migration checksums: .*permission denied for table schema_migration_checksums' "$work/system-private.log"
  pg -c 'GRANT SELECT ON system.schema_migration_checksums TO addp_system_runtime'
  "${verify[@]}"
  echo 'System private runtime preflight, checksum access withdrawal and restoration passed.'
  # Only the IAM paths exercised here. This is not a production provisioning script.
  pg <<'SQL'
SET search_path = system;
GRANT SELECT ON principals, users, local_accounts, tenants, tenant_memberships, roles, permissions,
  role_assignments, role_permissions, departments, department_memberships, project_groups,
  project_group_memberships, service_principals, engines, mfa_credentials, iam_security_policy,
  refresh_token_families, access_tokens, refresh_tokens, resource_access_tickets, execution_authorizations,
  execution_authorization_engine_accesses TO addp_system_runtime;
GRANT INSERT ON audit_logs, refresh_token_families, access_tokens, refresh_tokens, resource_access_tickets,
  execution_authorizations, execution_authorization_engine_accesses TO addp_system_runtime;
GRANT SELECT (id, created_at) ON audit_logs TO addp_system_runtime;
GRANT USAGE ON SEQUENCE audit_logs_id_seq, refresh_token_families_id_seq, access_tokens_id_seq, resource_access_tickets_id_seq,
  refresh_tokens_id_seq, execution_authorizations_id_seq TO addp_system_runtime;
GRANT UPDATE (authorization_version, updated_at) ON principals TO addp_system_runtime;
GRANT UPDATE (last_authenticated_at, updated_at) ON local_accounts TO addp_system_runtime;
GRANT UPDATE (status, revoked_by_principal_id, revoked_at, revoked_reason, updated_at) ON role_assignments TO addp_system_runtime;
GRANT UPDATE (sealed_at) ON execution_authorizations TO addp_system_runtime;
GRANT UPDATE (revoked_at) ON access_tokens TO addp_system_runtime;
-- PostgreSQL row locking requires UPDATE on at least one column.
GRANT UPDATE (updated_at) ON roles, tenants, tenant_memberships, refresh_token_families TO addp_system_runtime;
SQL
  (cd "$repo/system/backend" && GOWORK=off go test -c -o "$work/iam.test" ./internal/iam)
  ADDP_TEST_SYSTEM_PREPARED_RUNTIME=1 ADDP_DATABASE_RUNTIME_USER=addp_system_runtime ADDP_DATABASE_RUNTIME_PASSWORD="$password" \
    ADDP_SYSTEM_POSTGRES_TEST_DSN="postgres://$POSTGRES_USER:$POSTGRES_PASSWORD@127.0.0.1:$POSTGRES_PORT/$POSTGRES_DB?sslmode=disable" \
    "$work/iam.test" -test.run '^TestSystemPreparedRuntime$' -test.count=1 -test.timeout=2m -test.v | tee "$work/iam.log"
  grep -q '^--- PASS: TestSystemPreparedRuntime ' "$work/iam.log"
)
# Manager has a useful keyword-only configuration on the stock PostgreSQL image.
(cd "$repo/manager/backend" && GOWORK=off go build -o "$work/.dev-bins/addp-manager" ./cmd/server)
(cd "$repo/manager/backend" && GOWORK=off go test -c -o "$work/manager.test" ./internal/repository)
ADDP_DATABASE_RUNTIME_PASSWORD=$(openssl rand -hex 24)
export ADDP_DATABASE_RUNTIME_USER=platform_run_gate ADDP_DATABASE_RUNTIME_PASSWORD
pg <<SQL
CREATE ROLE platform_run_gate LOGIN PASSWORD '$ADDP_DATABASE_RUNTIME_PASSWORD';
CREATE SCHEMA manager AUTHORIZATION postgres;
CREATE SCHEMA security AUTHORIZATION postgres;
GRANT USAGE ON SCHEMA common,manager,security TO platform_run_gate;
GRANT SELECT ON ALL TABLES IN SCHEMA common TO platform_run_gate;
ALTER DEFAULT PRIVILEGES IN SCHEMA manager,security GRANT SELECT,INSERT,UPDATE,DELETE ON TABLES TO platform_run_gate;
ALTER DEFAULT PRIVILEGES IN SCHEMA manager,security GRANT USAGE,SELECT ON SEQUENCES TO platform_run_gate;
SQL
check_manager() (
  unset POSTGRES_USER POSTGRES_PASSWORD ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD
  cd "$repo/manager/backend/internal/repository"
  ADDP_TEST_MANAGER_PREPARED_RUNTIME="$1" GOWORK=off "$work/manager.test" \
    -test.run '^TestManagerPreparedRuntime$' -test.count=1 -test.timeout=10m -test.v | tee "$work/manager.log"
  grep -q '^--- PASS: TestManagerPreparedRuntime ' "$work/manager.log"
)
check_manager missing
prepare_fixture_database manager
check_manager "$capability"
PGOPTIONS='-c default_transaction_read_only=on' prepare_fixture_database manager
check_manager "$capability"
if [[ "$capability" = vector ]]; then
  (cd "$repo/manager/backend/internal/repository" && ADDP_POSTGRES_INTEGRATION=1 \
    MANAGER_POSTGRES_TEST_DSN="postgres://$POSTGRES_USER:$POSTGRES_PASSWORD@127.0.0.1:$POSTGRES_PORT/$POSTGRES_DB?sslmode=disable&search_path=manager,public" \
    GOWORK=off "$work/manager.test" -test.run '^TestIntegrationPostgresManagerSearchSchemaAndVectorBatches$' \
      -test.count=1 -test.timeout=10m -test.v | tee "$work/vector.log")
  grep -q '^--- PASS: TestIntegrationPostgresManagerSearchSchemaAndVectorBatches ' "$work/vector.log"
fi
echo 'Manager native database preparation and two restricted runtime openings passed.'
(cd "$repo/security/backend" && GOWORK=off go build -o "$work/.dev-bins/addp-security" ./cmd/server)
(cd "$repo/security/backend" && GOWORK=off go test -c -o "$work/security.test" ./internal/repository)
check_security() (
  unset POSTGRES_USER POSTGRES_PASSWORD ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD
  cd "$repo/security/backend/internal/repository"
  ADDP_TEST_SECURITY_PREPARED_RUNTIME="$1" GOWORK=off "$work/security.test" \
    -test.run '^TestSecurityPreparedRuntime$' -test.count=1 -test.timeout=10m -test.v | tee "$work/security.log"
  grep -q '^--- PASS: TestSecurityPreparedRuntime ' "$work/security.log"
)
check_security missing
prepare_fixture_database security
check_security ready
PGOPTIONS='-c default_transaction_read_only=on' prepare_fixture_database security
check_security ready
echo 'Security native installation and two restricted runtime openings passed.'

# A legacy workspace can own the schema and its data without runtime grants.
pg_runtime() {
  PGPASSWORD="$ADDP_DATABASE_RUNTIME_PASSWORD" docker exec -i -e PGPASSWORD "$(cat "$work/container.id")" \
    psql -XwAtq -h 127.0.0.1 -U "$ADDP_DATABASE_RUNTIME_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 "$@"
}
export INFRA_FALKORDB_PASSWORD=$(openssl rand -hex 24)
cat >"$work/falkor.yml" <<'YAML'
services:
  falkordb:
    ports: ["127.0.0.1::6379"]
YAML
falkor=(docker compose -p "addp-dev-platform-falkor-$$" -f "$repo/scripts/infra/falkordb.yml" -f "$work/falkor.yml")
pg <<'SQL'
CREATE SCHEMA unrelated;
CREATE TABLE unrelated.private_record (id BIGINT PRIMARY KEY);
SQL
for owner in develop monitor ontology quality transfer; do
  (cd "$repo/$owner/backend" && GOWORK=off go build -o "$work/$owner" ./cmd/server)
  ln -s "$work/$owner" "$work/.dev-bins/addp-$owner"
  pg <<SQL
CREATE SCHEMA $owner AUTHORIZATION postgres;
CREATE TABLE $owner.upgrade_probe (id BIGSERIAL PRIMARY KEY, value TEXT NOT NULL);
INSERT INTO $owner.upgrade_probe (value) VALUES ('legacy');
SQL
  if pg_runtime -c "SELECT value FROM $owner.upgrade_probe" >"$work/old-permissions.log" 2>&1; then exit 1; fi
  grep -F "permission denied for schema $owner" "$work/old-permissions.log"
  prepare_fixture_database "$owner"
  [[ $(pg_runtime -c "SELECT version > 0 FROM $owner.startup_schema_revision") == t ]]
  [[ $(pg_runtime -c "SELECT value FROM $owner.upgrade_probe") == legacy ]]
  [[ $(pg_runtime -c "SELECT NOT has_schema_privilege('unrelated','USAGE')") == t ]]
  [[ $(pg_runtime -c "SELECT NOT has_schema_privilege('$owner','CREATE') AND NOT has_table_privilege('$owner.startup_schema_revision','UPDATE')") == t ]]
  pg_runtime <<SQL
BEGIN;
INSERT INTO $owner.upgrade_probe (value) VALUES ('new');
UPDATE $owner.upgrade_probe SET value='changed' WHERE value='new';
DELETE FROM $owner.upgrade_probe WHERE value='changed';
ROLLBACK;
SQL
  PGOPTIONS='-c default_transaction_read_only=on' prepare_fixture_database "$owner"
  if [[ "$owner" == ontology ]]; then
    falkor_project="addp-dev-platform-falkor-$$"
    "${falkor[@]}" up -d --wait
    export INFRA_FALKORDB_ADDRESS=$("${falkor[@]}" port falkordb 6379)
  fi
  python3 "$repo/scripts/test/module-platform-startup.py" "$work/$owner" ready
  echo "$owner native upgrade preserved legacy data and provided runtime access."
done

# A switched owner uses its own login without changing the parent or giving it other schemas.
(
  export ADDP_DATABASE_RUNTIME_MODULES=transfer
  private="$work/.dev-state/database-runtime"
  mkdir -p -m 700 "$private"
  password=$(openssl rand -hex 24)
  (umask 077; printf 'ADDP_DATABASE_RUNTIME_USER=addp_transfer_runtime\nADDP_DATABASE_RUNTIME_PASSWORD=%s\n' "$password" > "$private/transfer.env")
  pg <<SQL
CREATE ROLE addp_transfer_runtime LOGIN PASSWORD '$password';
SQL
  prepare_fixture_database transfer
  [[ "$ADDP_DATABASE_RUNTIME_USER" == platform_run_gate ]]
  check_isolation() {
    pg -v peer=addp_transfer_runtime < "$repo/scripts/infra/check-system-isolation.sql"
  }
  expect_acl_rejection() {
    if check_isolation >"$work/isolation.log" 2>&1; then
      echo "System isolation missed: $1" >&2
      exit 1
    fi
    grep -Fq "$1" "$work/isolation.log" || { cat "$work/isolation.log" >&2; exit 1; }
  }
  check_isolation
  # No schema USAGE: dormant ACLs must still be reported before a future switch.
  pg -c 'GRANT SELECT (password_hash) ON system.local_accounts TO addp_transfer_runtime'
  expect_acl_rejection 'System relation or column access'
  pg -c 'REVOKE SELECT (password_hash) ON system.local_accounts FROM addp_transfer_runtime'
  pg -c 'GRANT USAGE ON SEQUENCE system.audit_logs_id_seq TO PUBLIC'
  expect_acl_rejection 'System relation or column access'
  pg -c 'REVOKE USAGE ON SEQUENCE system.audit_logs_id_seq FROM PUBLIC'
  pg <<'SQL'
CREATE ROLE runtime_group NOLOGIN;
ALTER ROLE addp_transfer_runtime NOINHERIT;
GRANT runtime_group TO addp_transfer_runtime;
ALTER DEFAULT PRIVILEGES IN SCHEMA system GRANT SELECT ON TABLES TO runtime_group;
SQL
  expect_acl_rejection 'System default table or sequence access'
  pg -c 'ALTER DEFAULT PRIVILEGES IN SCHEMA system REVOKE SELECT ON TABLES FROM runtime_group'
  pg -c 'ALTER DEFAULT PRIVILEGES GRANT USAGE ON SEQUENCES TO PUBLIC'
  expect_acl_rejection 'System default table or sequence access'
  pg -c 'ALTER DEFAULT PRIVILEGES REVOKE USAGE ON SEQUENCES FROM PUBLIC'
  pg -c 'GRANT USAGE ON SCHEMA system TO runtime_group'
  expect_acl_rejection 'System schema access'
  pg -c 'REVOKE USAGE ON SCHEMA system FROM runtime_group'
  pg -c 'REVOKE runtime_group FROM addp_transfer_runtime'
  pg -c 'ALTER ROLE addp_transfer_runtime INHERIT'
  check_isolation
  echo 'System isolation rejected dormant column, PUBLIC, role membership and default grants.'
  # Stand in only for the receiver. Authenticate with the launcher's actual child environment.
  cat > "$work/receiver" <<'RECEIVER'
#!/bin/bash
set -euo pipefail
[[ "$*" == "launch --module transfer --role worker -- probe" ]]
[[ "$ADDP_DEV_WORKER_UNIT" == transfer-bounded-worker-1 ]]
[[ -z "${POSTGRES_PASSWORD:-}${POSTGRES_USER:-}${ADDP_DATABASE_DEPLOY_PASSWORD:-}${ADDP_DATABASE_DEPLOY_USER:-}" ]]
work=$PROJECT_ROOT
RECEIVER
  declare -f pg_runtime >> "$work/receiver"
  cat >> "$work/receiver" <<'RECEIVER'
[[ $(pg_runtime -c 'SELECT current_user') == addp_transfer_runtime ]]
[[ $(pg_runtime -c 'SELECT value FROM transfer.upgrade_probe') == legacy ]]
[[ $(pg_runtime -c "SELECT NOT has_schema_privilege('system','USAGE') AND NOT has_schema_privilege('quality','USAGE') AND NOT has_schema_privilege('common','USAGE')") == t ]]
[[ $(pg_runtime -c "SELECT NOT has_schema_privilege('transfer','CREATE') AND NOT has_table_privilege('transfer.startup_schema_revision','UPDATE')") == t ]]
pg_runtime -c "BEGIN; INSERT INTO transfer.upgrade_probe (value) VALUES ('private'); ROLLBACK"
[[ $(pg_runtime -c 'SELECT count(*) FROM transfer.upgrade_probe') == 1 ]]
for statement in 'SELECT password_hash FROM system.local_accounts LIMIT 0' \
                 'SELECT token_hash FROM system.access_tokens LIMIT 0' \
                 'UPDATE system.principals SET authorization_version=1 WHERE false' \
                 'INSERT INTO system.role_assignments SELECT * FROM system.role_assignments LIMIT 0' \
                 'DELETE FROM system.audit_logs WHERE false'; do
  if pg_runtime -v VERBOSITY=verbose -c "$statement" >"$work/denied.log" 2>&1; then exit 1; fi
  grep -q '42501:' "$work/denied.log"
done
echo 'Transfer runtime rejected IAM account/token reads, authorization changes and audit deletion (42501).'
RECEIVER
  chmod 700 "$work/receiver"
  python3 "$repo/scripts/dev/process-metrics-launch.py" transfer-bounded-worker-1 transfer worker "$work/receiver" probe
  echo 'Transfer Worker private runtime login, own schema DML, rollback and cross-owner isolation passed.'
)

pg -c 'DELETE FROM system.schema_migration_checksums WHERE version=37'
if prepare_fixture_database system >"$work/missing.log" 2>&1; then exit 1; fi
grep -F '000037 is missing' "$work/missing.log"
[[ "$(pg -c 'SELECT count(*) FROM system.schema_migration_checksums WHERE version=37')" == 0 ]]
ADDP_DATABASE_DEPLOY_USER="$POSTGRES_USER" ADDP_DATABASE_DEPLOY_PASSWORD="$POSTGRES_PASSWORD" \
  "$work/.dev-bins/addp-system" prepare-database system
PGOPTIONS='-c default_transaction_read_only=on' prepare_fixture_database system
echo 'Verified native preparation, read-only repeat, missing checksum rejection and explicit recovery.'

# Exercise the optional owner cutover after all normal installation checks.
pg -c 'CREATE SCHEMA knowledge; CREATE ROLE addp_knowledge LOGIN NOINHERIT'
{ echo 'SET search_path = knowledge,pg_temp;'; cat "$repo/knowledge/backend/schema.sql"; } | pg
pg -c 'GRANT USAGE ON SCHEMA knowledge TO addp_knowledge; GRANT SELECT,UPDATE ON knowledge.knowledge_batch TO addp_knowledge'
pg < "$repo/scripts/infra/install-knowledge-execution-scope.sql"
pg < "$repo/scripts/test/knowledge-execution-scope.sql"
[[ $(pg -c "SELECT count(*) FROM common.task_executions WHERE tenant_id=71 AND execution_id IN ('scope-peer','10000000-0000-4000-8000-000000000002')") == 0 ]]
echo 'Knowledge execution isolation, System exact facts, forged binding denial and rollback passed.'

{
  echo 'SET search_path = knowledge,pg_temp;'
  cat "$repo/knowledge/backend/migrations"/0000{08,10,11}_*.sql
} | pg
pg < "$repo/scripts/infra/install-knowledge-git-sync.sql"
pg < "$repo/scripts/infra/install-knowledge-git-history.sql"
pg < "$repo/scripts/test/knowledge-git-sync.sql"
echo 'Knowledge Git execution lease, approval isolation and rollback passed.'
