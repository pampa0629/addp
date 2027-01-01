#!/usr/bin/env bash
# Both provider gates pass the ID of their own fresh database container.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
container=${1:?expected gate-owned container ID}
owner=${2:?expected database owner}
case "$owner" in transfer|quality|develop|ontology|graph|catalog|asset|service|model|standard|monitor|orchestrator) ;; *) exit 2 ;; esac
provider=${ADDP_INFRA_DATABASE_PROVIDER:?}
work=$(mktemp -d)
install_volume=""
search_container=""
falkor_project=""
cleanup() {
  if [[ -n "$falkor_project" ]]; then docker compose -p "$falkor_project" -f "$root/scripts/infra/falkordb.yml" -f "$work/falkor.yml" down -v >/dev/null; fi
  if [[ -n "$search_container" ]]; then docker rm -fv "$search_container" >/dev/null; fi
  if [[ -n "$install_volume" ]]; then docker volume rm "$install_volume" >/dev/null; fi
  rm -rf "$work"
}
trap cleanup EXIT


case "$provider" in
  postgres)
    # This fixture creates roles. Only the dedicated Actions service can enter.
    [[ ${GITHUB_ACTIONS:-} == true && $container == "${PLATFORM_CI_PG_ID:?}" && $container =~ ^[a-f0-9]{64}$ ]]
    # Leave the service's original database empty for the legacy migration suite.
    docker exec "$container" psql -Xw -v ON_ERROR_STOP=1 -U addp_ci -d postgres \
      -c "CREATE DATABASE addp_${owner}_deployment"
    export POSTGRES_HOST=127.0.0.1 POSTGRES_PORT=5432 POSTGRES_DB=addp_${owner}_deployment
    export ADDP_DATABASE_DEPLOY_USER=platform_install ADDP_DATABASE_RUNTIME_USER=platform_run
    ADDP_DATABASE_DEPLOY_PASSWORD=$(openssl rand -hex 24)
    ADDP_DATABASE_RUNTIME_PASSWORD=$(openssl rand -hex 24)
    export ADDP_DATABASE_DEPLOY_PASSWORD ADDP_DATABASE_RUNTIME_PASSWORD
    pg() { docker exec -i "$container" psql -Xw -v ON_ERROR_STOP=1 -U addp_ci -d "$POSTGRES_DB" "$@"; }
    pg <<SQL
CREATE ROLE platform_install LOGIN PASSWORD '$ADDP_DATABASE_DEPLOY_PASSWORD';
CREATE ROLE platform_run LOGIN PASSWORD '$ADDP_DATABASE_RUNTIME_PASSWORD';
GRANT CREATE ON DATABASE addp_${owner}_deployment TO platform_install;
CREATE SCHEMA common AUTHORIZATION platform_install;
CREATE SCHEMA $owner AUTHORIZATION platform_install;
GRANT USAGE ON SCHEMA common,$owner TO platform_run;
ALTER DEFAULT PRIVILEGES FOR ROLE platform_install IN SCHEMA common,$owner
    GRANT SELECT,INSERT,UPDATE,DELETE ON TABLES TO platform_run;
ALTER DEFAULT PRIVILEGES FOR ROLE platform_install IN SCHEMA common,$owner
    GRANT SELECT,USAGE ON SEQUENCES TO platform_run;
SQL
    snapshot() {
      docker exec "$container" pg_dump -s -n common -n "$owner" -U addp_ci "$POSTGRES_DB" |
        sed -E '/^\\(un)?restrict /d'
    }
    ;;
  mysql)
    [[ $container == addp-common-mysql-t2-* && ${ADDP_MYSQL_HOST:?} == 127.0.0.1 ]]
    snapshot() {
      docker exec "$container" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysqldump -uroot --no-data --skip-dump-date --no-tablespaces --databases common "$1"' dump "$owner" | sed -E 's/ AUTO_INCREMENT=[0-9]+//g'
    }
    ;;
  *) echo 'The gate requires a disposable PG or MySQL database' >&2; exit 2 ;;
esac

(cd "$root/system/backend" && GOWORK=off go build -o "$work/system" ./cmd/server)
(cd "$root/$owner/backend" && GOWORK=off go build -o "$work/$owner" ./cmd/server)
cd "$work"
runtime() { python3 "$root/scripts/test/module-platform-startup.py" "$work/$owner" "$@"; }
# Use the real module executable as the install entrypoint. The fixture
# reuses the database container's image and network, so the gate needs no registry.
install_dir="$work/linux"
mkdir "$install_dir"
arch=$(docker image inspect "$(docker inspect -f '{{.Image}}' "$container")" -f '{{.Architecture}}')
if [[ $owner == model || $owner == service || $owner == graph || $owner == develop || $owner == quality || $owner == transfer ]]; then
  # The registered engine plugins include the native PostgreSQL parser.
  # Link its C runtime statically so the installer also runs in the DB fixture image.
  build=(go build -tags netgo,osusergo -ldflags '-linkmode external -extldflags -static')
  if [[ $(go env GOHOSTOS)/$(go env GOHOSTARCH) == "linux/$arch" ]]; then
    (cd "$root/$owner/backend" && CGO_ENABLED=1 GOWORK=off "${build[@]}" -o "$install_dir/server" ./cmd/server)
  else
    docker run --rm --platform "linux/$arch" -v "$root:/workspace:ro" \
      -v "${ADDP_BUILD_GOMODCACHE:-$(go env GOMODCACHE)}:/go/pkg/mod" \
      -v "${ADDP_BUILD_GOCACHE:-$(go env GOCACHE)}:/root/.cache/go-build" \
      -e CGO_ENABLED=1 -e GOWORK=off -w "/workspace/$owner/backend" golang:1.24 \
      sh -ec '"$@" -o /tmp/server ./cmd/server >&2; cat /tmp/server' build "${build[@]}" >"$install_dir/server"
  fi
else
  (cd "$root/$owner/backend" && CGO_ENABLED=0 GOWORK=off GOOS=linux GOARCH="$arch" go build -o "$install_dir/server" ./cmd/server)
fi
export MODULE_GATE_IMAGE
MODULE_GATE_IMAGE=$(docker inspect -f '{{.Config.Image}}' "$container")
install_volume=$(docker volume create --label "addp.deployment-gate=$owner")
docker run --rm -i --network none -v "$install_volume:/app" --entrypoint sh "$MODULE_GATE_IMAGE" \
    -ec 'cat >/app/server && chmod 755 /app/server' <"$install_dir/server"
export MODULE_GATE_CONTAINER="$container" MODULE_GATE_VOLUME="$install_volume"
cat >compose.yml <<'YAML'
services:
  OWNER-backend:
    image: ${MODULE_GATE_IMAGE:?}
    pull_policy: never
    network_mode: container:${MODULE_GATE_CONTAINER:?}
    volumes:
      - installer:/app:ro
    environment:
      ADDP_INFRA_DATABASE_PROVIDER: ${ADDP_INFRA_DATABASE_PROVIDER:?}
      POSTGRES_HOST: 127.0.0.1
      POSTGRES_PORT: "5432"
      POSTGRES_DB: ${POSTGRES_DB:-addp}
      ADDP_MYSQL_HOST: 127.0.0.1
      ADDP_MYSQL_PORT: "3306"
volumes:
  installer:
    external: true
    name: ${MODULE_GATE_VOLUME:?}
YAML
sed "s/OWNER-backend/${owner}-backend/" compose.yml >install.yml
runtime missing-credentials
snapshot >before-common.sql
runtime missing common
snapshot >refused.sql
cmp before-common.sql refused.sql
"$work/system" prepare-database common
snapshot >before-owner.sql
runtime missing "$owner"
snapshot >refused.sql
cmp before-owner.sql refused.sql
# The same release database phase and the same module command run on both providers.
prepare=(bash "$root/scripts/prod/prepare-module-databases.sh" selected -p "owner-install-$$" -f "$work/install.yml")
if [[ ( $owner == standard || $owner == model || $owner == service || $owner == asset || $owner == catalog || $owner == graph || $owner == ontology || $owner == develop || $owner == quality || $owner == transfer ) && $provider == mysql ]]; then
  status=0
  "${prepare[@]}" >"$work/installer.out" || status=$?
  case "$status" in
    0) ;;
    3)
      sed -n "/^USE \`$owner\`;$/,/^DELIMITER ;$/p" "$work/installer.out" >"$work/triggers.sql"
      grep -q '^CREATE DEFINER=' "$work/triggers.sql"
      docker exec -i "$container" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot' <"$work/triggers.sql"
      "${prepare[@]}" ;;
    *) cat "$work/installer.out"; exit "$status" ;;
  esac
else
  "${prepare[@]}"
fi
if [[ $owner == monitor && $provider == mysql ]]; then
  # Reconstruct the lock tables and evidence columns present in each historical revision.
  gate_mysql() {
    docker exec -i "$container" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot -N -B monitor'
  }
  [[ $(gate_mysql <<<"SELECT COUNT(*) FROM configuration_locks WHERE configuration_key='monitor.monitoring-targets'") == 1 ]]
  gate_mysql <<'SQL'
INSERT INTO platform_alert_incidents (version,category,subject_kind,subject_id,`signal`,severity,status,opened_at,last_observed_at)
VALUES (1,'log_pipeline','observer','upgrade-fixture','delivery_probe','warning','resolved',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
DROP TABLE platform_alert_identity_locks, configuration_locks;
ALTER TABLE platform_alert_incidents DROP COLUMN credential_expiry_evidence;
ALTER TABLE platform_alert_events DROP COLUMN credential_expiry_evidence;
DROP TABLE cdc_target_write_windows;
UPDATE startup_schema_revision SET version=1 WHERE owner='monitor' AND version=6;
SQL
  [[ $(gate_mysql <<<"SELECT version FROM startup_schema_revision WHERE owner='monitor'") == 1 ]]
  runtime outdated "$owner" 1 6
  "${prepare[@]}"
  # Revision 2 already has alert identity locks. Its independent configuration lock table is new in 3.
  gate_mysql <<'SQL'
DROP TABLE configuration_locks;
ALTER TABLE platform_alert_incidents DROP COLUMN credential_expiry_evidence;
ALTER TABLE platform_alert_events DROP COLUMN credential_expiry_evidence;
DROP TABLE cdc_target_write_windows;
UPDATE startup_schema_revision SET version=2 WHERE owner='monitor' AND version=6;
SQL
  runtime outdated "$owner" 2 6
  "${prepare[@]}"
  # Revision 3 has configuration locks and no preinstalled monitoring-target key.
  gate_mysql <<'SQL'
DELETE FROM configuration_locks WHERE configuration_key='monitor.monitoring-targets';
INSERT INTO configuration_locks (configuration_key) VALUES ('monitor.resource-query-policy');
ALTER TABLE platform_alert_incidents DROP COLUMN credential_expiry_evidence;
ALTER TABLE platform_alert_events DROP COLUMN credential_expiry_evidence;
DROP TABLE cdc_target_write_windows;
UPDATE startup_schema_revision SET version=3 WHERE owner='monitor' AND version=6;
SQL
  runtime outdated "$owner" 3 6
  "${prepare[@]}"
  [[ $(gate_mysql <<<"SELECT version FROM startup_schema_revision WHERE owner='monitor'") == 6 ]]
  [[ $(gate_mysql <<<"SELECT COUNT(*) FROM configuration_locks WHERE configuration_key IN ('monitor.monitoring-targets','monitor.resource-query-policy')") == 2 ]]
  # Revision 4 has both lock keys but no credential expiry evidence.
  gate_mysql <<'SQL'
ALTER TABLE platform_alert_incidents DROP COLUMN credential_expiry_evidence;
ALTER TABLE platform_alert_events DROP COLUMN credential_expiry_evidence;
DROP TABLE cdc_target_write_windows;
UPDATE startup_schema_revision SET version=4 WHERE owner='monitor' AND version=6;
SQL
  runtime outdated "$owner" 4 6
  "${prepare[@]}"
  [[ $(gate_mysql <<<"SELECT version FROM startup_schema_revision WHERE owner='monitor'") == 6 ]]
  [[ $(gate_mysql <<<"SELECT COUNT(*) FROM information_schema.columns WHERE table_schema='monitor' AND table_name IN ('platform_alert_incidents','platform_alert_events') AND column_name='credential_expiry_evidence' AND data_type='json'") == 2 ]]
  [[ $(gate_mysql <<<"SELECT COUNT(*) FROM configuration_locks WHERE configuration_key IN ('monitor.monitoring-targets','monitor.resource-query-policy')") == 2 ]]
  echo 'MySQL Monitor upgrade 4→6 installed both credential expiry evidence columns and preserved the existing locks'
  [[ $(gate_mysql <<<"SELECT COUNT(*) FROM platform_alert_incidents WHERE subject_id='upgrade-fixture' AND status='resolved'") == 1 ]]
  gate_mysql <<'SQL'
DROP TABLE cdc_target_write_windows;
UPDATE startup_schema_revision SET version=5 WHERE owner='monitor' AND version=6;
SQL
  runtime outdated "$owner" 5 6
  "${prepare[@]}"
  [[ $(gate_mysql <<<"SELECT version FROM startup_schema_revision WHERE owner='monitor'") == 6 ]]
  [[ $(gate_mysql <<<"SELECT COUNT(*) FROM cdc_target_write_windows") == 0 ]]
  [[ $(gate_mysql <<<"SELECT COUNT(*) FROM platform_alert_incidents WHERE subject_id='upgrade-fixture' AND status='resolved'") == 1 ]]
fi
if [[ $owner == develop && $provider == mysql ]]; then
  develop_mysql() {
    docker exec -i "$container" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot -N -B develop'
  }
  # Reconstruct a v2 task. Upgrading must preserve the draft without inventing V1.
  develop_mysql <<'SQL'
DROP TABLE dev_task_releases;
DROP TABLE dev_task_revisions;
ALTER TABLE dev_tasks DROP COLUMN version, DROP COLUMN production_bindings;
INSERT INTO dev_tasks (tenant_id, name, dev_type, content, editor_layout)
VALUES (53,'existing_query','query',JSON_OBJECT('query','SELECT 1','query_type','sql'),JSON_OBJECT());
UPDATE startup_schema_revision SET version=2 WHERE owner='develop' AND version=5;
SQL
  runtime outdated develop 2 5
  "${prepare[@]}"
  [[ $(develop_mysql <<<"SELECT version FROM startup_schema_revision WHERE owner='develop'") == 5 ]]
  [[ $(develop_mysql <<<"SELECT COUNT(*) FROM dev_tasks WHERE tenant_id=53 AND name='existing_query' AND version=1 AND production_bindings IS NULL AND content->>'$.query'='SELECT 1'") == 1 ]]
  [[ $(develop_mysql <<<"SELECT COUNT(*) FROM dev_task_releases") == 0 ]]
  [[ $(develop_mysql <<<"SELECT COUNT(*) FROM dev_task_revisions") == 0 ]]
  echo 'MySQL Develop upgrade 2→5 preserved the saved query without creating a revision'
fi
if [[ "$owner" == standard && "$provider" == mysql ]]; then
  snapshot >standard-v2-fresh.sql
  standard_mysql() {
    docker exec -i "$container" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot -N -B standard'
  }
  # Version 2 adds only the lock table. Recreate the version 1 footprint
  # with an existing owner record before running the formal upgrade.
  standard_mysql <<'SQL'
INSERT INTO metric_categories (tenant_id, name, code, created_by)
VALUES (53,'Existing category','upgrade_category',9);
DROP TABLE metric_dependency_locks;
UPDATE startup_schema_revision SET version=1 WHERE owner='standard' AND version=3;
SQL
  existing_category=$(standard_mysql <<<"SELECT id FROM metric_categories WHERE tenant_id=53 AND code='upgrade_category'")
  [[ -n "$existing_category" ]]
  runtime outdated standard 1 3
  "${prepare[@]}"
  [[ $(standard_mysql <<<"SELECT version FROM startup_schema_revision WHERE owner='standard'") == 3 ]]
  [[ $(standard_mysql <<<"SELECT id FROM metric_categories WHERE tenant_id=53 AND code='upgrade_category' AND name='Existing category'") == "$existing_category" ]]
  snapshot >standard-v2-upgraded.sql
  cmp standard-v2-fresh.sql standard-v2-upgraded.sql
  echo 'MySQL Standard upgrade 1→3 preserved the existing category and matched the fresh schema'
fi
if [[ $owner == service && $provider == mysql ]]; then
  service_mysql() {
    docker exec -i "$container" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot -N -B service'
  }
  service_revision=19
  service_upgrade() {
    local previous=$1 changed installed
    # A stale fixture must not launch a current runtime and wait for it to exit.
    changed=$(service_mysql <<<"UPDATE startup_schema_revision SET version=$previous WHERE owner='service' AND version=$service_revision; SELECT ROW_COUNT();")
    if [[ $changed != 1 ]]; then
      installed=$(service_mysql <<<"SELECT version FROM startup_schema_revision WHERE owner='service'")
      echo "Cannot stage Service revision $previous: expected $service_revision, found ${installed:-missing}" >&2
      return 1
    fi
    runtime outdated service "$previous" "$service_revision"
    "${prepare[@]}"
    [[ $(service_mysql <<<"SELECT version FROM startup_schema_revision WHERE owner='service'") == "$service_revision" ]]
  }
  snapshot >service-fresh.sql
  service_mysql <<'SQL'
DROP TABLE map_services;
ALTER TABLE tile_services DROP COLUMN serving_engine_id, ADD COLUMN public_access BOOLEAN NOT NULL DEFAULT TRUE;
INSERT INTO tile_services (tenant_id,service_name,title,protocols,created_by) VALUES (7,'legacy-tiles','Legacy tiles',JSON_OBJECT('tms',JSON_OBJECT(),'xyz',JSON_OBJECT('enabled',true)),42);
SQL
  service_upgrade 2
  [[ $(service_mysql <<<"SELECT created_by FROM tile_services WHERE tenant_id=7 AND service_name='legacy-tiles'") == 42 ]]
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM tile_services WHERE service_name='legacy-tiles' AND serving_engine_id IS NULL AND NOT JSON_CONTAINS_PATH(protocols,'one','$.tms') AND JSON_EXTRACT(protocols,'$.xyz.enabled')=true") == 1 ]]
  snapshot >service-upgraded.sql
  cmp service-fresh.sql service-upgraded.sql

  service_mysql <<'SQL'
INSERT INTO map_services (tenant_id,name,title,serving_engine_id,source_item_id,map_name,publisher_id,remote_name,workspace_path,published)
VALUES (7,'existing-map','Existing map',14,21,'Example',42,'addp-existing','shared/example.smwu',TRUE);
DROP TABLE map_access_rules;
ALTER TABLE map_services DROP CHECK chk_map_service_version, DROP COLUMN version, DROP COLUMN source_revision, DROP COLUMN created_by, DROP COLUMN owner_membership_id, DROP COLUMN offline, DROP COLUMN upstream_store, RENAME COLUMN source_item_id TO workspace_item_id;
SQL
  service_upgrade 5
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM map_services WHERE tenant_id=7 AND name='existing-map' AND publisher_id=42 AND remote_name='addp-existing' AND source_item_id=21 AND upstream_store='' AND published AND NOT offline") == 1 ]]
  snapshot >service-v5-upgraded.sql
  cmp service-fresh.sql service-v5-upgraded.sql
  echo "MySQL Service upgrade 5→$service_revision retains existing published maps and matches the fresh schema"
  service_mysql <<'SQL'
DROP TABLE application_managers;
INSERT INTO map_access_rules VALUES (7,11,42,23,'service.data_read.execute','allow',NOW(),NOW());
SQL
  service_upgrade 8
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM map_access_rules WHERE tenant_id=7 AND map_service_id=11 AND membership_id=42 AND revoked_at IS NOT NULL") == 1 ]]
  snapshot >service-v8-upgraded.sql
  cmp service-fresh.sql service-v8-upgraded.sql
  echo "MySQL Service upgrade 8→$service_revision retains revoked user grants without granting applications"
  service_mysql <<'SQL'
DROP TABLE query_access_rules;
SQL
  service_upgrade 10
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM query_access_rules") == 0 ]]
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM map_access_rules WHERE tenant_id=7 AND map_service_id=11 AND membership_id=42 AND revoked_at IS NOT NULL") == 1 ]]
  snapshot >service-v10-upgraded.sql
  cmp service-fresh.sql service-v10-upgraded.sql
  echo "MySQL Service upgrade 10→$service_revision starts without query grants and retains revoked WMS grants"
  for previous in 11 12; do
    service_mysql <<<'DROP TABLE protection_reads;'
    if [[ $previous == 11 ]]; then
      service_mysql <<<'DROP TABLE maintenance_progress;'
    else
      service_mysql <<<"INSERT INTO maintenance_progress (job,slot,last_id,upper_id) VALUES ('health-check',100,3,9);"
    fi
    service_mysql <<'SQL'
DROP TABLE service_managers;
ALTER TABLE query_services DROP COLUMN source_revision, DROP COLUMN owner_membership_id;
ALTER TABLE map_services DROP CHECK chk_map_service_version, DROP COLUMN version, DROP COLUMN source_revision, DROP COLUMN created_by, DROP COLUMN owner_membership_id;
SQL
    service_upgrade "$previous"
    if [[ $previous == 11 ]]; then
      [[ $(service_mysql <<<"SELECT COUNT(*) FROM maintenance_progress") == 0 ]]
    else
      [[ $(service_mysql <<<"SELECT COUNT(*) FROM maintenance_progress WHERE job='health-check' AND slot=100 AND last_id=3 AND upper_id=9") == 1 ]]
    fi
    [[ $(service_mysql <<<"SELECT COUNT(*) FROM protection_reads") == 0 ]]
    [[ $(service_mysql <<<"SELECT COUNT(*) FROM service_managers") == 0 ]]
    [[ $(service_mysql <<<"SELECT COUNT(*) FROM map_services WHERE tenant_id=7 AND name='existing-map' AND created_by=0 AND owner_membership_id=0 AND publisher_id=42 AND remote_name='addp-existing' AND source_item_id=21 AND published AND NOT offline") == 1 ]]
    [[ $(service_mysql <<<"SELECT COUNT(*) FROM map_access_rules WHERE tenant_id=7 AND map_service_id=11 AND membership_id=42 AND revoked_at IS NOT NULL") == 1 ]]
    snapshot >"service-v${previous}-upgraded.sql"
    cmp service-fresh.sql "service-v${previous}-upgraded.sql"
    echo "MySQL Service upgrade ${previous}→$service_revision verified maintenance progress, publisher identity, empty managers and revoked WMS grants"
  done
  service_mysql <<'SQL'
DROP TABLE protection_reads;
UPDATE map_services SET owner_membership_id=55, created_by=43 WHERE tenant_id=7 AND name='existing-map';
INSERT INTO service_managers(tenant_id,service_type,service_id,membership_id)
SELECT tenant_id,'map',id,56 FROM map_services WHERE tenant_id=7 AND name='existing-map';
SQL
  service_upgrade 13
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM protection_reads") == 0 ]]
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM maintenance_progress WHERE job='health-check' AND slot=100 AND last_id=3 AND upper_id=9") == 1 ]]
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM service_managers m JOIN map_services s ON m.service_id=s.id AND m.tenant_id=s.tenant_id WHERE m.service_type='map' AND m.tenant_id=7 AND m.membership_id=56 AND s.name='existing-map' AND s.created_by=43 AND s.owner_membership_id=55 AND s.publisher_id=42") == 1 ]]
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM map_access_rules WHERE tenant_id=7 AND map_service_id=11 AND membership_id=42 AND revoked_at IS NOT NULL") == 1 ]]
  snapshot >service-v13-upgraded.sql
  cmp service-fresh.sql service-v13-upgraded.sql
  echo "MySQL Service upgrade 13→$service_revision preserves progress, ownership, managers and revoked grants with empty read registry"
  service_mysql <<'SQL'
ALTER TABLE query_services DROP COLUMN source_revision;
ALTER TABLE map_services DROP COLUMN source_revision;
SQL
  service_upgrade 14
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM map_services WHERE tenant_id=7 AND name='existing-map' AND source_revision='' AND published") == 1 ]]
  snapshot >service-v14-upgraded.sql
  cmp service-fresh.sql service-v14-upgraded.sql
  service_mysql <<'SQL'
UPDATE map_services SET source_revision='c452d434-3143-4ddd-8f62-c01f406b1253', offline=TRUE WHERE name='existing-map';
ALTER TABLE map_services DROP CHECK chk_map_service_version, DROP COLUMN version;
SQL
  service_upgrade 15
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM map_services WHERE tenant_id=7 AND name='existing-map' AND version=1 AND published AND offline AND remote_name='addp-existing' AND owner_membership_id=55 AND source_revision='c452d434-3143-4ddd-8f62-c01f406b1253'") == 1 ]]
  snapshot >service-v15-upgraded.sql
  cmp service-fresh.sql service-v15-upgraded.sql
  echo "MySQL Service upgrade 15→$service_revision preserves offline state, owner and publication binding"
  service_mysql <<'SQL'
DROP TABLE query_service_drafts;
SQL
  service_upgrade 16
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM query_service_drafts") == 0 ]]
  snapshot >service-v16-upgraded.sql
  cmp service-fresh.sql service-v16-upgraded.sql
  echo "MySQL Service upgrade 16→$service_revision starts with no pending query drafts"
  service_mysql <<<'DROP TABLE tile_asset_grants;'
  service_upgrade 18
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM tile_asset_grants") == 0 ]]
  [[ $(service_mysql <<<"SELECT COUNT(*) FROM tile_services WHERE tenant_id=7 AND service_name='legacy-tiles' AND created_by=42") == 1 ]]
  snapshot >service-v18-upgraded.sql
  cmp service-fresh.sql service-v18-upgraded.sql
  echo "MySQL Service upgrade 18→$service_revision preserves existing tiles without granting access"
fi
snapshot >installed.sql
case "$owner" in
  develop|service|model|standard)
    grep -qi 'CREATE TABLE.*catalog_feed_position' installed.sql
    grep -qi 'uq_catalog_feed_seq' installed.sql
    grep -qi 'assign_catalog_feed_seq' installed.sql
    ;;
esac
if [[ "$owner" == monitor ]]; then
  grep -qi 'CREATE TABLE.*platform_alert_incidents' installed.sql
  grep -qi 'CREATE TABLE.*cdc_target_write_windows' installed.sql
elif [[ $owner == transfer ]]; then
  grep -qi 'CREATE TABLE.*dead_letters' installed.sql
elif [[ $owner == quality ]]; then
  grep -qi 'CREATE TABLE.*rule_revisions' installed.sql
elif [[ $owner == develop ]]; then
  grep -qi 'CREATE TABLE.*dev_tasks' installed.sql
elif [[ $owner == ontology ]]; then
  grep -qi 'CREATE TABLE.*platform_revisions' installed.sql
elif [[ $owner == graph ]]; then
  grep -qi 'CREATE TABLE.*graph_operations' installed.sql
elif [[ $owner == catalog ]]; then
  grep -qi 'CREATE TABLE.*fulfillment_checks' installed.sql
elif [[ $owner == asset ]]; then
  grep -qi 'CREATE TABLE.*asset_components' installed.sql
elif [[ $owner == service ]]; then
  grep -qi 'CREATE TABLE.*query_services' installed.sql
elif [[ $owner == model ]]; then
  grep -qi 'CREATE TABLE.*logical_tables' installed.sql
elif [[ $owner == standard ]]; then
  grep -qi 'CREATE TABLE.*element_revisions' installed.sql
else
  grep -qi 'CREATE TABLE.*orchestrations' installed.sql
fi
if [[ $owner == catalog || $owner == asset ]]; then
  image=$(awk '/image: getmeili\/meilisearch:/ {print $2}' "$root/docker-compose.infra.yml")
  search_admin=$(openssl rand -hex 24)
  search_container=$(MEILI_MASTER_KEY="$search_admin" docker run -d --label "addp.deployment-gate=$owner" \
    -e MEILI_MASTER_KEY -p 127.0.0.1::7700 "$image")
  search_index=catalog_entries_deployment
  if [[ $owner == asset ]]; then search_index=asset_published_deployment; fi
  export ADDP_INFRA_SEARCH_PROVIDER=meilisearch "${owner^^}_SEARCH_INDEX=$search_index"
  export MEILISEARCH_URL="http://$(docker port "$search_container" 7700/tcp)"
  curl --fail --silent --show-error --retry 8 --retry-all-errors --retry-max-time 20 --max-time 3 \
    "$MEILISEARCH_URL/health" >/dev/null
  MEILISEARCH_MASTER_KEY="$search_admin" MEILISEARCH_URL_LOCAL="$MEILISEARCH_URL" \
    python3 "$root/scripts/infra/meilisearch-owner-keys.py" --output "$work/meilisearch-owner-keys.env"
  unset search_admin MEILISEARCH_MASTER_KEY ADDP_MEILISEARCH_CATALOG_KEY ADDP_MEILISEARCH_ASSET_KEY
  source "$work/meilisearch-owner-keys.env"
  if [[ $owner == catalog ]]; then unset ADDP_MEILISEARCH_ASSET_KEY; else unset ADDP_MEILISEARCH_CATALOG_KEY; fi
fi
if [[ $owner == ontology ]]; then
  export INFRA_FALKORDB_PASSWORD=$(openssl rand -hex 24)
  cat >"$work/falkor.yml" <<'YAML'
services:
  falkordb:
    ports: ["127.0.0.1::6379"]
YAML
  falkor_project="addp-ontology-deployment-$$"
  falkor=(docker compose -p "$falkor_project" -f "$root/scripts/infra/falkordb.yml" -f "$work/falkor.yml")
  "${falkor[@]}" up -d --wait
  export INFRA_FALKORDB_ADDRESS=$("${falkor[@]}" port falkordb 6379)
fi
for cycle in 1 2; do
  runtime ready
  snapshot >restarted.sql
  cmp installed.sql restarted.sql
  echo "$provider: runtime cycle $cycle exited normally; Common and $owner schema SHA-256 $(sha256sum restarted.sql | cut -d' ' -f1)"
done
if [[ "$owner" == monitor ]]; then
  (cd "$root/monitor/backend" && ADDP_TEST_MONITOR_DEPLOYMENT=1 GOWORK=off go test ./internal/service -run '^TestInstalledActiveAlertUniqueness$' -count=1 -v)
fi
if [[ $owner == standard ]]; then
  (cd "$root/standard/backend" && ADDP_TEST_STANDARD_DEPLOYMENT=1 GOWORK=off go test ./internal/service -run '^TestInstalledElementPublication$' -count=1 -v)
  (cd "$root/standard/backend" && ADDP_TEST_STANDARD_DEPLOYMENT=1 GOWORK=off go test ./internal/repository -run '^TestInstalledMetricDependencyTransactions$' -count=1 -timeout=60s -v)
fi
if [[ $owner == model ]]; then
  (cd "$root/model/backend" && ADDP_TEST_MODEL_DEPLOYMENT=1 GOWORK=off go test ./internal/service -run '^TestInstalledModelEntity$' -count=1 -v)
fi
if [[ $owner == service ]]; then
  (cd "$root/service/backend" && ADDP_TEST_SERVICE_DEPLOYMENT=1 GOWORK=off go test ./internal/repository ./internal/service -run '^(TestInstalledServiceCatalog|TestInstalledPeriodicTakeover)$' -count=1 -v)
  # Use the same installed schema after the periodic probe has finished checking tenant reads.
  (cd "$root/service/backend" && ADDP_TEST_SERVICE_DEPLOYMENT=1 GOWORK=off go test ./internal/api -run '^TestInstalledMapPublicationTakeover$' -count=1 -v)
fi
if [[ "$owner" == asset ]]; then
  curl --fail --silent --show-error --header @- "$MEILISEARCH_URL/indexes/$ASSET_SEARCH_INDEX" \
    <<<"Authorization: Bearer $ADDP_MEILISEARCH_ASSET_KEY" | python3 -c '
import json, sys
result = json.load(sys.stdin)
assert result["uid"] == sys.argv[1] and result["primaryKey"] == "id"
print("Asset search ready: meilisearch index=" + result["uid"])
' "$ASSET_SEARCH_INDEX"
  (cd "$root/asset/backend" && ADDP_TEST_ASSET_DEPLOYMENT=1 GOWORK=off go test ./internal/service -run '^TestInstalledAssetCategories$' -count=1 -v)
fi
if [[ "$owner" == catalog ]]; then
  (cd "$root/catalog/backend" && ADDP_TEST_CATALOG_DEPLOYMENT=1 GOWORK=off go test ./internal/repository -run '^TestInstalledCatalogFulfillment$' -count=1 -v)
  (
    cd "$root/catalog/backend"
    unset ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD
    ADDP_TEST_CATALOG_DEPLOYMENT=1 GOWORK=off go test ./internal/service -run '^TestInstalledCatalogSharingDecision$' -count=1 -v
  ) | tee "$work/catalog-sharing-decision.log"
  grep -q '^--- PASS: TestInstalledCatalogSharingDecision ' "$work/catalog-sharing-decision.log"
fi
if [[ "$owner" == graph ]]; then
  (cd "$root/graph/backend" && ADDP_TEST_GRAPH_DEPLOYMENT=1 GOWORK=off go test ./internal/repository -run '^TestInstalledGraphOntology$' -count=1 -v)
fi
if [[ "$owner" == ontology ]]; then
  (cd "$root/ontology/backend" && ADDP_TEST_ONTOLOGY_DEPLOYMENT=1 GOWORK=off go test ./internal/service -run '^TestInstalledOntologyRevision$' -count=1 -v)
fi
if [[ "$owner" == develop ]]; then
  (cd "$root/develop/backend" && ADDP_TEST_DEVELOP_DEPLOYMENT=1 GOWORK=off go test ./internal/repository -run '^TestInstalledDevelopTask$' -count=1 -v)
fi
if [[ "$owner" == quality ]]; then
  (cd "$root/quality/backend" && ADDP_TEST_QUALITY_DEPLOYMENT=1 GOWORK=off go test ./internal/repository -run '^TestInstalledQualityStorage$' -count=1 -v)
fi
if [[ "$owner" == transfer ]]; then
  (cd "$root/transfer/backend" && ADDP_TEST_TRANSFER_DEPLOYMENT=1 GOWORK=off go test ./internal/repository ./internal/service -run '^TestInstalledTransfer(Storage|Approval)$' -count=1 -v)
fi
