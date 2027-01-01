#!/usr/bin/env bash
# Exercise the shipped procedure against tables and provenance guards from the System installer.
set -euo pipefail
container=$1
work=$2
system_backend="$(cd "$(dirname "$0")/../../system/backend" && pwd)"
runtime_password=$(openssl rand -hex 24)
export ADDP_DATABASE_RUNTIME_USER=system_gate ADDP_DATABASE_RUNTIME_PASSWORD="$runtime_password"
admin() {
    docker exec -i "$container" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql --default-character-set=utf8mb4 --protocol=TCP -h127.0.0.1 -uroot -NB system'
}
export ADDP_INFRA_DATABASE_PROVIDER=mysql ADDP_MYSQL_HOST=127.0.0.1 ADDP_MYSQL_PORT="$ADDP_TEST_MYSQL_PORT"
export ADDP_DATABASE_DEPLOY_USER=source_installer
ADDP_DATABASE_DEPLOY_PASSWORD=$(openssl rand -hex 24)
export ADDP_DATABASE_DEPLOY_PASSWORD
admin <<SQL
CREATE USER 'source_installer'@'%' IDENTIFIED BY '$ADDP_DATABASE_DEPLOY_PASSWORD';
CREATE USER 'system_gate'@'%' IDENTIFIED BY '$runtime_password';
SQL
admin <<'SQL'
GRANT ALL ON `system`.* TO 'source_installer'@'%' WITH GRANT OPTION;
SQL
result=0
"$work/system-server" prepare-database system > "$work/source-triggers.sql" || result=$?
test "$result" = 3
admin < "$work/source-triggers.sql"
"$work/system-server" prepare-database system > "$work/source-replay.sql"
test ! -s "$work/source-replay.sql"
# Restore the v19 relation at its original position and require the
# replacement guard before the installer retires the old one.
admin <<'SQL'
DROP TRIGGER source_grant_creator_relation;
ALTER TABLE engine_access_grants DROP CHECK ck_creator_grant_origin, DROP INDEX uq_creator_grant_action,
 DROP COLUMN creator_origin_id, DROP CHECK ck_creator_write_action,
 ADD CONSTRAINT ck_table_write_grant_action CHECK ((operator_authorization_version>0 AND
 (action IN ('read','metadata_read') OR
 (action='create' AND approval_mode='independent' AND recipient_type='user'
 AND expiry_mode='at_time' AND node_recursive=0
 AND JSON_UNQUOTE(JSON_EXTRACT(catalog_path,'$.segments[last].kind'))='directory') OR
 (approval_mode='independent' AND metadata_target IS NULL AND file_composition IS NULL AND scope_boundary IS NULL
 AND catalog_path->>'$.segments[0].term'='server'
 AND recipient_type IN ('user','department','project_group') AND action IN ('insert','update','delete','overwrite','create','alter_schema','drop')
 AND (JSON_LENGTH(catalog_path,'$.segments')=1 OR catalog_path->>'$.segments[1].term' IN ('database','schema'))
 AND ((node_recursive=1 AND JSON_LENGTH(catalog_path,'$.segments') IN (1,2)) OR
 (node_recursive IS NULL AND action<>'create' AND JSON_LENGTH(catalog_path,'$.segments')=3
 AND catalog_path->>'$.segments[2].term'='table'))))) IS TRUE),
 ADD CONSTRAINT ck_v19_origin CHECK ((approval_mode='catalog' AND catalog_request_id IS NOT NULL AND catalog_request_id=request_id AND reason IS NULL)
 OR (approval_mode='independent' AND catalog_request_id IS NULL AND reason IS NOT NULL
 AND reason=TRIM(reason) AND CHAR_LENGTH(reason) BETWEEN 1 AND 2000)
 OR (approval_mode IN ('task_production','upload_creation') AND catalog_request_id IS NULL AND reason IS NULL));
UPDATE startup_schema_revision SET version=19 WHERE owner='system_source_grant_catalog';
UPDATE startup_schema_revision SET version=2 WHERE owner='system_source_grant_procedure';
SQL
{ echo 'DELIMITER $$'; sed '1s/CREATE TRIGGER/CREATE DEFINER=`source_installer`@`%` TRIGGER/;2a\
FOLLOWS source_grant_provenance
' "$system_backend/internal/migration/mysql_source_grant_relation_v19.sql"; echo '$$'; } | admin
for phase in install retire; do
    result=0
    "$work/system-server" prepare-database system > "$work/v20-$phase.sql" || result=$?
    if [ "$phase" = install ]; then
        test "$result" = 3
        test "$(admin <<<"SELECT COUNT(*) FROM information_schema.triggers WHERE trigger_schema='system' AND trigger_name='source_grant_active_relation'")" = 1
    elif [ "$result" = 0 ]; then break; fi
    test "$result" = 3
    admin < "$work/v20-$phase.sql"
done
"$work/system-server" prepare-database system > "$work/v20-replay.sql"
test ! -s "$work/v20-replay.sql"
test "$(admin <<<"SELECT COUNT(*) FROM information_schema.triggers WHERE trigger_schema='system' AND trigger_name='source_grant_active_relation'")" = 0
test "$(admin <<<"SELECT version FROM startup_schema_revision WHERE owner='system_source_grant_procedure' AND pending_version=0")" = 3
# v18 already has HTML. Only the action constraint changes on upgrade.
admin <<'SQL'
ALTER TABLE engine_access_grants DROP CHECK ck_creator_write_action,
 ADD CONSTRAINT ck_source_grant_action CHECK ((operator_authorization_version>0 AND
 (action IN ('read','metadata_read') OR
 (action='create' AND approval_mode='independent' AND recipient_type='user'
 AND expiry_mode='at_time' AND node_recursive=0
 AND JSON_UNQUOTE(JSON_EXTRACT(catalog_path,'$.segments[last].kind'))='directory'))) IS TRUE);
UPDATE startup_schema_revision SET version=18,pending_version=0 WHERE owner='system_source_grant_catalog';
SQL
for attempt in 1 2; do
    "$work/system-server" prepare-database system > "$work/v19-replay.sql"
    test ! -s "$work/v19-replay.sql"
    test "$(admin <<<"SELECT version FROM startup_schema_revision WHERE owner='system_source_grant_catalog' AND pending_version=0")" = 21
    test "$(admin <<<"SELECT COUNT(*) FROM information_schema.triggers WHERE trigger_schema='system' AND trigger_name='source_grant_html_item_target'")" = 1
    test "$(admin <<<"SELECT COUNT(*) FROM information_schema.table_constraints WHERE constraint_schema='system' AND table_name='engine_access_grants' AND constraint_name='ck_creator_write_action'")" = 1
done
# Reconstruct the exact v17 definition without HTML.
awk '/^CREATE DEFINER=.* TRIGGER IF NOT EXISTS source_grant_html_item_target$/{emit=1}
    emit {sub("source_grant_html_item_target","source_grant_topic_item_target"); gsub(",\047html\047",""); sub("WHEN \047html\047 THEN \047main\047 ",""); print}
    emit && /^END\$\$/{exit}' "$work/source-triggers.sql" > "$work/topic-v17.sql"
test -s "$work/topic-v17.sql"
# Preserve the exact v16 keyspace definition during the upgrade.
awk '/^CREATE DEFINER=.* TRIGGER IF NOT EXISTS source_grant_topic_item_target$/{emit=1}
    emit && /OR \(v_root=.service. AND v_count=2 AND v_leaf_term=.topic./{skip=1}
    skip && /AND NOT REGEXP_LIKE/{skip=0;next}
    emit && !skip {sub("source_grant_topic_item_target","source_grant_keyspace_item_target"); print}
    emit && /^END\$\$/{exit}' "$work/topic-v17.sql" > "$work/keyspace-v16.sql"
test -s "$work/keyspace-v16.sql"
# Reconstruct v15 without the keyspace guard.
awk '/^CREATE DEFINER=.* TRIGGER IF NOT EXISTS source_grant_keyspace_item_target$/{emit=1}
    emit && /IF v_meta IS NULL AND v_leaf_term=.keyspace. THEN/{skip=1}
    skip && /ELSEIF v_meta IS NULL AND v_root=.server. THEN/{skip=0;sub("ELSEIF","IF")}
    emit && !skip {sub("source_grant_keyspace_item_target","source_grant_index_item_target"); print}
    emit && /^END\$\$/{exit}' "$work/keyspace-v16.sql" > "$work/index-v15.sql"
test -s "$work/index-v15.sql"
# Reconstruct v14 without the new ordinary index clause.
awk '/^CREATE DEFINER=.* TRIGGER IF NOT EXISTS source_grant_index_item_target$/{emit=1}
    emit && /OR \(v_root=.service. AND v_count=2 AND v_leaf_term=.index./{skip=1}
    skip && /AND NOT REGEXP_LIKE/{skip=0;next}
    emit && !skip {sub("source_grant_index_item_target","source_grant_table_file_item_target"); print}
    emit && /^END\$\$/{exit}' "$work/index-v15.sql" > "$work/table-file-v14.sql"
test -s "$work/table-file-v14.sql"
# Recover the installed v13 item guard, preserving exact SQL for upgrade verification.
awk '/^CREATE DEFINER=.* TRIGGER IF NOT EXISTS source_grant_table_file_item_target$/{emit=1}
    emit && /AND \(v_format NOT IN .*RIGHT\(LOWER/ {next}
    emit {
        sub("source_grant_table_file_item_target","source_grant_netcdf_item_target")
        gsub(/,.csv.,.json.,.parquet./,"")
        sub(/WHEN .csv. THEN .main. WHEN .json. THEN .main. WHEN .parquet. THEN .main. /,"")
        print
    }
    emit && /^END\$\$/{exit}' "$work/table-file-v14.sql" > "$work/netcdf-v13.sql"
test -s "$work/netcdf-v13.sql"
# Native MySQL used the same whole-item guard in revisions 9 and 10.
awk '/^CREATE DEFINER=.* TRIGGER IF NOT EXISTS source_grant_netcdf_item_target$/{emit=1}
    emit && /AND \(v_format<>.netcdf./ {next}
    emit {
        sub("source_grant_netcdf_item_target","source_grant_whole_item_target")
        gsub(/,.netcdf./,"")
        sub(/WHEN .netcdf. THEN .container. /,"")
        print
    }
    emit && /^END\$\$/{exit}' "$work/netcdf-v13.sql" > "$work/whole-item-v9.sql"
test -s "$work/whole-item-v9.sql"
# Recover v8, v7 and v6 from the v9 item guard.
awk '/^CREATE DEFINER=.* TRIGGER IF NOT EXISTS source_grant_whole_item_target$/{emit=1}
    emit && /ELSEIF v_leaf_term=.table. AND v_scope IS NOT NULL THEN/{skip=1}
    emit && /ELSEIF v_scope IS NOT NULL THEN/{skip=0}
    emit && !skip {
        sub("source_grant_whole_item_target","source_grant_dataset_item_target")
        sub(/^                AND v_comp IS NULL\) IS NOT TRUE THEN$/, "                AND v_scope IS NULL AND v_comp IS NULL) IS NOT TRUE THEN")
        print
    }
    emit && /^END\$\$/{exit}' "$work/whole-item-v9.sql" > "$work/dataset-item-v8.sql"
awk '/^CREATE DEFINER=.* TRIGGER IF NOT EXISTS source_grant_dataset_item_target$/{emit=1}
    emit && /OR \(v_root=.service. AND \(\(v_count=2 AND v_leaf_term=.bucket./{skip_scope=1; next}
    emit && skip_scope{skip_scope=0; next}
    emit && /ELSEIF v_leaf_term IN \(.bucket.,.prefix.\) THEN/{skip=1; next}
    emit && /ELSEIF v_scope IS NOT NULL THEN/{skip=0}
    emit && !skip {sub("source_grant_dataset_item_target","source_grant_native_item_target"); print}
    emit && /^END\$\$/{exit}' "$work/dataset-item-v8.sql" > "$work/native-item-v7.sql"
awk '/^CREATE DEFINER=.* TRIGGER IF NOT EXISTS source_grant_native_item_target$/{emit=1}
    emit && /IF JSON_EXTRACT\(v_path,.*segments\[1\].term/{skip=1}
    emit && /target_loop: LOOP/{skip=0}
    emit && !skip {sub("source_grant_native_item_target","source_grant_item_target"); print}
    emit && /^END\$\$/{exit}' "$work/native-item-v7.sql" > "$work/old-item.sql"
test -s "$work/old-item.sql"
for revision in 4 5 6 7 8 9 10 12 13 14 15 16 17; do
    admin <<<"DROP TRIGGER source_grant_creator_relation; DROP TRIGGER source_grant_multipart_node; DROP TRIGGER source_grant_html_item_target"
    if [ "$revision" -ge 7 ] && [ "$revision" -lt 13 ]; then
        { echo 'DELIMITER $$'; sed '1s/CREATE TRIGGER/CREATE DEFINER=`source_installer`@`%` TRIGGER/' "$system_backend/internal/migration/mysql_source_grant_node_v12.sql"; echo '$$'; } | admin
    fi
    old_guard=source_grant_item_target
    if [ "$revision" -ge 14 ]; then
        # v14 through v17 installed the node guard before each successive item guard.
        case "$revision" in
            14) old_guard=source_grant_table_file_item_target; item=table-file-v14 ;;
            15) old_guard=source_grant_index_item_target; item=index-v15 ;;
            16) old_guard=source_grant_keyspace_item_target; item=keyspace-v16 ;;
            17) old_guard=source_grant_topic_item_target; item=topic-v17 ;;
        esac
        if [ "$revision" = 17 ]; then
            # Reproduce the pre-v20 relation and reject a swapped pair before
            # handing any replacement or retirement statements to the DBA.
            { echo 'DELIMITER $$'; sed '1s/CREATE TRIGGER/CREATE DEFINER=`source_installer`@`%` TRIGGER/' "$system_backend/internal/migration/mysql_source_grant_relation_v19.sql"; echo '$$'
              cat "$work/$item.sql"; sed '1s/CREATE TRIGGER/CREATE DEFINER=`source_installer`@`%` TRIGGER/' "$system_backend/internal/migration/mysql_source_grant_node.sql"; echo '$$'; } | admin
            admin <<<"UPDATE startup_schema_revision SET version=17,pending_version=0 WHERE owner='system_source_grant_catalog'"
            result=0
            "$work/system-server" prepare-database system > "$work/swapped.sql" 2>"$work/swapped.err" || result=$?
            test "$result" = 1
            test ! -s "$work/swapped.sql"
            grep -Fq 'trigger source_grant_multipart_node differs in definition, definer or order' "$work/swapped.err"
            test "$(admin <<<"SELECT pending_version FROM startup_schema_revision WHERE owner='system_source_grant_catalog' AND version=17")" = 21
            admin <<<"DROP TRIGGER source_grant_multipart_node; DROP TRIGGER source_grant_topic_item_target"
        fi
        { echo 'DELIMITER $$'; sed '1s/CREATE TRIGGER/CREATE DEFINER=`source_installer`@`%` TRIGGER/' "$system_backend/internal/migration/mysql_source_grant_node.sql"; echo '$$'; cat "$work/$item.sql"; } | admin
    elif [ "$revision" = 13 ]; then
        old_guard=source_grant_netcdf_item_target
        { echo 'DELIMITER $$'; cat "$work/netcdf-v13.sql"; sed '1s/CREATE TRIGGER/CREATE DEFINER=`source_installer`@`%` TRIGGER/' "$system_backend/internal/migration/mysql_source_grant_node.sql"; echo '$$'; } | admin
    elif [ "$revision" = 12 ]; then
        old_guard=source_grant_namespace_node
        { echo 'DELIMITER $$'; awk '/^CREATE DEFINER=.* TRIGGER IF NOT EXISTS source_grant_netcdf_item_target$/{emit=1} emit{print} emit && /^END\$\$/{exit}' "$work/netcdf-v13.sql"; } | admin
    elif [ "$revision" -ge 9 ]; then
        old_guard=source_grant_whole_item_target
        { echo 'DELIMITER $$'; cat "$work/whole-item-v9.sql"; } | admin
    elif [ "$revision" = 8 ]; then
        old_guard=source_grant_dataset_item_target
        { echo 'DELIMITER $$'; cat "$work/dataset-item-v8.sql"; } | admin
    elif [ "$revision" = 7 ]; then
        old_guard=source_grant_native_item_target
        { echo 'DELIMITER $$'; cat "$work/native-item-v7.sql"; } | admin
    else
        { echo 'DELIMITER $$'; cat "$work/old-item.sql"; } | admin
    fi
    if [ "$revision" = 6 ]; then
        { echo 'DELIMITER $$'; sed '1s/CREATE TRIGGER/CREATE DEFINER=`source_installer`@`%` TRIGGER/' "$system_backend/internal/migration/mysql_source_grant_node_v12.sql"; echo '$$'; } | admin
    elif [ "$revision" -lt 7 ]; then
        old_guard=source_grant_catalog_node
        if [ "$revision" = 4 ]; then old_guard=source_grant_node_target; fi
        {
            echo 'DELIMITER $$'
            awk -v revision="$revision" '
                NR==1 { sub("CREATE TRIGGER","CREATE DEFINER=`source_installer`@`%` TRIGGER") }
                { print }
                NR==2 && revision==4 { print "PRECEDES source_grant_item_target" }
                END { print "$$" }
            ' "$system_backend/internal/migration/mysql_source_grant_node_v${revision}.sql"
            echo 'DELIMITER ;'
        } | admin
    fi
    if [ "$revision" != 17 ]; then
        admin <<<"UPDATE startup_schema_revision SET version=$revision,pending_version=0 WHERE owner='system_source_grant_catalog'"
    fi
    result=0
    "$work/system-server" prepare-database system > "$work/node-upgrade.sql" || result=$?
    test "$result" = 3
    guard_count="SELECT COUNT(*) FROM information_schema.triggers WHERE trigger_schema='system' AND trigger_name='$old_guard'"
    test "$(admin <<<"$guard_count")" = 1
    admin < "$work/node-upgrade.sql"
    for attempt in 1 2 3; do
        result=0
        "$work/system-server" prepare-database system > "$work/node-retire.sql" || result=$?
        if [ "$result" = 0 ]; then break; fi
        test "$result" = 3
        admin < "$work/node-retire.sql"
    done
    test "$result" = 0
    test "$(admin <<<"$guard_count")" = 0
    if [ "$revision" = 17 ]; then
        test "$(admin <<<"SELECT GROUP_CONCAT(trigger_name ORDER BY action_order) FROM information_schema.triggers
            WHERE trigger_schema='system' AND event_object_table='engine_access_grants' AND action_timing='BEFORE' AND event_manipulation='INSERT'")" = \
            'source_grant_provenance,source_grant_multipart_node,source_grant_html_item_target,source_grant_creator_relation'
    fi
    test "$(admin <<<"SELECT version FROM startup_schema_revision WHERE owner='system_source_grant_catalog' AND pending_version=0")" = 21
    "$work/system-server" prepare-database system > "$work/node-replay.sql"
    test ! -s "$work/node-replay.sql"
done
admin <<'SQL'
INSERT INTO tenants(id,code,name) VALUES(7,'grant-source','Grant source');
INSERT INTO principals(id,principal_type) VALUES(40001,'user');
INSERT INTO users(id,display_name) VALUES(40001,'Source writer fixture');
INSERT INTO tenant_memberships(id,tenant_id,principal_id,source_type,joined_at)
VALUES(50001,7,40001,'manual',NOW(6));
INSERT INTO departments(id,tenant_id,code,name) VALUES(41001,7,'writers','Writers');
INSERT INTO project_groups(id,tenant_id,code,name) VALUES(42001,7,'reviewers','Reviewers');
INSERT INTO department_memberships(tenant_id,department_id,tenant_membership_id,membership_type)
VALUES(7,41001,50001,'primary');
UPDATE oauth_clients SET status='active',client_secret_hash='isolated-unusable-test-hash'
WHERE client_id IN ('addp-transfer','addp-manager');
INSERT INTO tenant_memberships(id,tenant_id,principal_id,source_type,joined_at)
SELECT IF(client_id='addp-transfer',31001,31002),7,service_principal_id,'manual',NOW(6) FROM oauth_clients
WHERE client_id IN ('addp-transfer','addp-manager');
INSERT INTO engines(id,tenant_id,name,engine_type,connection_info,identity_key)
VALUES (12,7,'Grant records','postgresql',JSON_OBJECT(),JSON_OBJECT('id',12)),
       (99,7,'Grant files','nfs',JSON_OBJECT(),JSON_OBJECT('id',99)),
       (98,7,'Grant objects','minio',JSON_OBJECT(),JSON_OBJECT('id',98)),
       (81,7,'Catalog schema','gaussdb',JSON_OBJECT(),JSON_OBJECT('id',81)),
       (90,7,'Topics','kafka',JSON_OBJECT(),JSON_OBJECT('id',90)),
       (89,7,'Keyspace','redis',JSON_OBJECT(),JSON_OBJECT('id',89)),
       (88,7,'Ordinary indices','elasticsearch',JSON_OBJECT(),JSON_OBJECT('id',88)),
       (87,7,'HDFS files','hdfs',JSON_OBJECT(),JSON_OBJECT('id',87)),
       (82,7,'Catalog directory','ftp',JSON_OBJECT(),JSON_OBJECT('id',82)),
       (83,7,'Catalog prefix','rustfs',JSON_OBJECT(),JSON_OBJECT('id',83)),
       (84,7,'Catalog database','mysql',JSON_OBJECT(),JSON_OBJECT('id',84)),
       (86,7,'Iceberg warehouse','iceberg_rest',JSON_OBJECT('storage_engine_id',98,'bucket','iceberg','prefix','warehouse'),JSON_OBJECT('id',86)),
       (85,7,'Document database','mongodb',JSON_OBJECT(),JSON_OBJECT('id',85));
CREATE TABLE sample_audit (id INT PRIMARY KEY);
SQL
# Refuse a deployment with an inherited write path, even at a current revision.
admin <<<"GRANT INSERT ON \`system\`.engine_access_grants TO 'system_gate'@'%'"
if "$work/system-server" prepare-database system >"$work/unexpected.out" 2>"$work/direct-write.err"; then exit 1; fi
grep -q 'expected runtime write denial' "$work/direct-write.err"
test "$(admin <<<"SELECT pending_version FROM startup_schema_revision WHERE owner='system_source_grant_procedure'")" -gt 0
admin <<<"REVOKE INSERT ON \`system\`.engine_access_grants FROM 'system_gate'@'%'"
transfer_id=$(admin <<<"SELECT service_principal_id FROM oauth_clients WHERE client_id='addp-transfer'")
manager_id=$(admin <<<"SELECT service_principal_id FROM oauth_clients WHERE client_id='addp-manager'")
catalog_id=$(admin <<<"SELECT service_principal_id FROM oauth_clients WHERE client_id='addp-catalog'")
human_version=$(admin <<<"SELECT authorization_version FROM principals WHERE id=40001")
# A repeat preparation grants DML on new ordinary tables, including sample_audit.
"$work/system-server" prepare-database system
caller() {
    local user=$1
    shift
    MYSQL_PWD="$runtime_password" docker exec -i -e MYSQL_PWD "$container" mysql --default-character-set=utf8mb4 --protocol=TCP -h127.0.0.1 -u"$user" -NB "$@"
}

# --force keeps the same connection for the explicit post-error COMMIT or ROLLBACK.
expect_error() {
    local user=$1 code=$2 statements=$3
    caller "$user" --force <<<"$statements" >"$work/boundary.out" 2>"$work/boundary.err" || true
    test "$(grep -c '^ERROR ' "$work/boundary.err")" = 1
    grep -q "^ERROR $code " "$work/boundary.err" || { cat "$work/boundary.err" >&2; return 1; }
}
test "$(admin <<<"SELECT CONCAT(SECURITY_TYPE, '/', DEFINER) FROM information_schema.routines WHERE routine_schema='system' AND routine_name='persist_source_grant'")" = 'DEFINER/source_installer@%'
uuid() { printf "'00000000-0000-4000-8000-%012d'" "$1"; }
# Shared typed inputs keep the same request, issuer, tenant and source keys
# visible across the denial, uniqueness and rollback checks.
call() {
    local mode=$1 request=$2 result=$3 denial=$4
    local owner=NULL execution=NULL result_id=NULL upload=NULL issuer=NULL membership=NULL recorded=NULL catalog_request=NULL
    local engine=12 path="$table_path" fingerprint="SHA2('12:public.orders',256)" reason=NULL composition=NULL
    case "$mode" in
        task_production) owner="'transfer'"; execution=$(uuid 100); result_id=$(uuid "$result"); issuer=$transfer_id; membership=31001
            path="JSON_SET($table_path,'$.segments[2].name','production_$result')"
            fingerprint="SHA2('12:public.production_$result',256)" ;;
        upload_creation)
            engine=99; path="JSON_SET($file_path,'$.segments[1].name','upload_$result.geojson')"; fingerprint="SHA2('99:upload_$result.geojson',256)"; upload=$(uuid "$result")
            issuer=$manager_id; membership=31002
            composition="JSON_OBJECT('format','geojson','refs',JSON_ARRAY(JSON_OBJECT('target',$path,'role','data','primary',true,'required',true)))" ;;
        catalog) catalog_request=$request ;;
        independent) reason="'fixture approval'"
            path="JSON_SET($table_path,'$.segments[2].name','independent_orders')"
            fingerprint="SHA2('12:public.independent_orders',256)" ;;
        *) return 2 ;;
    esac
    case "$mode" in task_production|upload_creation)
        recorded="'2026-01-02 03:04:05.123456'" ;;
    esac
    cat <<SQL
CALL system.persist_source_grant('$mode',$request,7,$engine,$path,$catalog_request,NULL,
    $fingerprint,SHA2('boundary',256),$composition,NULL,NULL,'user',40001,'read','until_revoked',NULL,40001,50001,$human_version,$reason,
    $owner,$execution,$result_id,$upload,$issuer,$membership,$recorded,$denial,NULL)
SQL
}
table_path="JSON_OBJECT('version','catalog.path/v1','engine_id',12,'segments',JSON_ARRAY(JSON_OBJECT('term','server','kind','server','name',''),JSON_OBJECT('term','schema','kind','namespace','name','public'),JSON_OBJECT('term','table','kind','table','name','orders')))"
file_path="JSON_OBJECT('version','catalog.path/v1','engine_id',99,'segments',JSON_ARRAY(JSON_OBJECT('term','root','kind','root','name',''),JSON_OBJECT('term','file','kind','file','name','upload.geojson')))"
# Use the installed procedure with the same restricted caller for every node target.
node_call() {
    local engine=$1 path=$2 recursive=$3 action=${4:-read} expiry="${5:-'until_revoked',NULL}"
    cat <<SQL
CALL system.persist_source_grant('independent',$(uuid 120),7,$engine,$path,NULL,$recursive,
    '','',NULL,NULL,NULL,'user',40001,'$action',$expiry,40001,50001,$human_version,'node fixture',
    NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL)
SQL
}
schema_node="JSON_REMOVE($table_path,'$.segments[2]')"
nfs_root="JSON_REMOVE($file_path,'$.segments[1]')"
service_root="JSON_SET($nfs_root,'$.engine_id',98,'$.segments[0].kind','service','$.segments[0].term','service')"
directory="JSON_ARRAY_APPEND($nfs_root,'$.segments',JSON_OBJECT('kind','directory','term','directory','name','docs'))"
bucket="JSON_ARRAY_APPEND($service_root,'$.segments',JSON_OBJECT('kind','bucket','term','bucket','name','reports'))"
prefix="JSON_ARRAY_APPEND($bucket,'$.segments',JSON_OBJECT('kind','prefix','term','prefix','name','quarter'))"
database_node="JSON_SET($schema_node,'$.engine_id',84,'$.segments[1].term','database')"
namespace_node="JSON_ARRAY_APPEND(JSON_SET($schema_node,'$.engine_id',86,'$.segments[1].term','namespace'),'$.segments',JSON_OBJECT('term','namespace','kind','namespace','name','team/data'))"
create_expiry="'at_time',CURRENT_TIMESTAMP(6)+INTERVAL 1 HOUR"
actual=$(caller system_gate <<<"START TRANSACTION; $(node_call 99 "$directory" 0 create "$create_expiry");
    SELECT COUNT(*) FROM system.engine_access_grants WHERE request_id=$(uuid 120) AND action='create'; ROLLBACK;")
test "$actual" = 1
for input in "99 $directory 1" "99 $nfs_root 0" "12 $schema_node 0"; do
    read -r engine path recursive <<<"$input"
    expect_error system_gate 3819 "START TRANSACTION; $(node_call "$engine" "$path" "$recursive" create "$create_expiry"); ROLLBACK;"
done
expect_error system_gate 3819 "START TRANSACTION; $(node_call 99 "$directory" 0 create); ROLLBACK;"
for input in "86 $namespace_node 0" "86 $namespace_node 1" "84 $database_node 0" "12 $schema_node 0" "99 $directory 1" "98 $service_root 1" "98 $prefix 0" \
    "81 JSON_SET($schema_node,'$.engine_id',81) 0" "82 JSON_SET($directory,'$.engine_id',82) 1" \
    "83 JSON_SET($service_root,'$.engine_id',83) 1" "83 JSON_SET($prefix,'$.engine_id',83) 0"; do
    read -r engine path recursive <<<"$input"
    actual=$(caller system_gate <<<"START TRANSACTION; $(node_call "$engine" "$path" "$recursive");
        SELECT COUNT(*) FROM system.engine_access_grants WHERE request_id=$(uuid 120) AND node_recursive=$recursive; ROLLBACK;")
    test "$actual" = 1
done
for input in "86 JSON_SET($namespace_node,'$.segments[1].term','database') 1" "86 JSON_SET($namespace_node,'$.segments[2].term','schema') 0" "84 JSON_SET($database_node,'$.segments[1].term','table') 1" "12 $table_path 1" "98 $service_root 0" "99 $service_root 1" \
    "99 JSON_SET($directory,'$.segments[1].name','a/b') 1" "99 JSON_SET($directory,'$.segments[1].name',23) 1" \
    "99 JSON_SET($directory,'$.extra',1) 1"; do
    read -r engine path recursive <<<"$input"
    expect_error system_gate 1644 "START TRANSACTION; $(node_call "$engine" "$path" "$recursive"); COMMIT;"
    grep -q 'source_grant_node_' "$work/boundary.err"
done
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_grants WHERE request_id=$(uuid 120)")" = 0
echo 'System node Grants: multipart namespaces, MySQL databases, PostgreSQL/GaussDB schemas, NFS/FTP directories and MinIO/RustFS object scopes checked through restricted procedure'
caller system_gate system <<SQL
SET @recorded=NOW(6);
INSERT INTO engine_access_fulfillment_outcomes (request_id,tenant_id,engine_id,caller_principal_id,catalog_path,binding,expiry_mode,outcome,recorded_at,deadline)
VALUES ($(uuid 13),7,12,$catalog_id,$table_path,
  JSON_OBJECT('decision_id',$(uuid 113),'expiry_mode','until_revoked','expires_at',NULL,'item_fingerprint',SHA2('12:public.orders',256),'boundary_hash',SHA2('receipt',256),
    'recipient_type','user','recipient_id',40001,'action','read',
    'operator',JSON_OBJECT('principal_id','40001','tenant_membership_id','50001','authorization_version','$human_version')),
  'until_revoked','accepted',@recorded,@recorded+INTERVAL 5 MINUTE);
SQL
# Exercise the procedure and receipt table separately. A valid-looking SHA-256
# for a different path must be rejected at either persistence boundary.
independent=$(call independent "$(uuid 121)" 0 NULL)
wrong_fp="SHA2('different-item',256)"
correct_fp="SHA2('12:public.independent_orders',256)"
wrong="${independent/"$correct_fp"/$wrong_fp}"
test "$wrong" != "$independent"
expect_error system_gate 1644 "START TRANSACTION; $wrong; COMMIT;"
grep -q 'source_item_fingerprint' "$work/boundary.err"
expect_error system_gate 1644 "INSERT INTO system.engine_access_fulfillment_outcomes
    (request_id,tenant_id,engine_id,caller_principal_id,catalog_path,binding,expiry_mode,outcome,recorded_at,deadline)
    SELECT $(uuid 122),tenant_id,engine_id,caller_principal_id,catalog_path,
    JSON_SET(binding,'$.item_fingerprint',SHA2('different-item',256)),expiry_mode,outcome,recorded_at,deadline
    FROM system.engine_access_fulfillment_outcomes WHERE request_id=$(uuid 13);"
grep -q 'source_item_fingerprint' "$work/boundary.err"
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_fulfillment_outcomes WHERE request_id=$(uuid 122)")" = 0
precise_call() {
    local engine=$1 path=$2 fingerprint=$3 composition=$4 scope=$5 metadata=$6 action=$7
    cat <<SQL
CALL system.persist_source_grant('independent',$(uuid 125),7,$engine,$path,NULL,NULL,
    $fingerprint,SHA2('boundary',256),$composition,$scope,$metadata,'user',40001,'$action','until_revoked',
    NULL,40001,50001,$human_version,'target fixture',NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL)
SQL
}
iceberg="JSON_ARRAY_INSERT(JSON_SET($table_path,'$.engine_id',86,'$.segments[1].term','namespace','$.segments[1].name','a.b','$.segments[2].name','表'),'$.segments[2]',JSON_OBJECT('term','namespace','kind','namespace','name','team/data'))"
dataset="JSON_OBJECT('format','native_dataset','rule_version',1,'root',$table_path)"
iceberg_fp="SHA2('86:a.b/team%2Fdata/%E8%A1%A8',256)"
filegdb="JSON_SET($directory,'$.segments[1].name','survey.gdb')"
whole="JSON_OBJECT('format','filegdb','rule_version',1,'root',$filegdb)"
parquet="JSON_OBJECT('format','parquet','rule_version',1,'root',$prefix)"
object="JSON_ARRAY_APPEND($bucket,'$.segments',JSON_OBJECT('kind','object','term','object','name','data.bin'))"
metadata="JSON_OBJECT('target',$table_path,'layout','single','data_type','table','format','','composition_digest',SHA2('m',256))"
raster="JSON_SET($file_path,'$.segments[1].name','scene.tif')"
sidecar="JSON_SET($file_path,'$.segments[1].name','scene.tif.msk')"
refs="JSON_ARRAY(JSON_OBJECT('target',$raster,'primary',true,'required',true,'role','image'),JSON_OBJECT('target',$sidecar,'primary',false,'required',false,'role','mask'))"
tiff="JSON_OBJECT('format','tiff','source_layout','multi','refs',$refs)"
page="JSON_SET($file_path,'$.segments[1].name','viewer.HTML')"
html="JSON_OBJECT('format','html','refs',JSON_ARRAY(JSON_OBJECT('target',$page,'primary',true,'required',true,'role','main')))"
grid="JSON_SET($file_path,'$.segments[1].name','grid.NC4')"
orders="JSON_SET($grid,'$.engine_id',87,'$.segments[1].name','orders.CSV')"
csv_file="JSON_OBJECT('format','csv','refs',JSON_ARRAY(JSON_OBJECT('target',$orders,'primary',true,'required',true,'role','main')))"
netcdf="JSON_OBJECT('format','netcdf','refs',JSON_ARRAY(JSON_OBJECT('target',$grid,'primary',true,'required',true,'role','container')))"
for target_call in \
    "$(precise_call 12 "$table_path" "SHA2('12:public.orders',256)" NULL "$dataset" NULL read)" \
    "$(precise_call 12 "$table_path" "SHA2('12:public.orders',256)" NULL "$dataset" NULL metadata_read)" \
    "$(precise_call 86 "$iceberg" "$iceberg_fp" NULL NULL NULL read)" \
    "$(precise_call 99 "$filegdb" "SHA2('99:survey.gdb',256)" NULL "$whole" NULL read)" \
    "$(precise_call 98 "$prefix" "SHA2('98:reports/quarter',256)" NULL "$parquet" NULL read)" \
    "$(precise_call 98 "$object" "SHA2('98:reports/data.bin',256)" NULL NULL NULL read)" \
    "$(precise_call 12 "$table_path" "SHA2('12:public.orders',256)" NULL NULL "$metadata" metadata_read)" \
    "$(precise_call 99 "$raster" "SHA2('99:scene.tif',256)" "$tiff" NULL NULL read)" \
    "$(precise_call 87 "$orders" "SHA2('87:orders.CSV',256)" "$csv_file" NULL NULL read)" \
    "$(precise_call 99 "$page" "SHA2('99:viewer.HTML',256)" "$html" NULL NULL read)" \
    "$(precise_call 99 "$grid" "SHA2('99:grid.NC4',256)" "$netcdf" NULL NULL read)"; do
    test "$(caller system_gate <<<"START TRANSACTION; $target_call; SELECT COUNT(*) FROM system.engine_access_grants WHERE request_id=$(uuid 125); ROLLBACK;")" = 1
done
for target_call in \
    "$(precise_call 12 "$table_path" "SHA2('12:public.orders',256)" NULL "JSON_SET($dataset,'$.rule_version',2)" NULL read)" \
    "$(precise_call 12 "$table_path" "SHA2('12:public.orders',256)" NULL "JSON_SET($dataset,'$.root.segments[2].name','other')" NULL read)" \
    "$(precise_call 12 "$table_path" "SHA2('12:public.orders',256)" NULL "JSON_SET($dataset,'$.members',JSON_ARRAY())" NULL read)" \
    "$(precise_call 86 "$iceberg" "SHA2('86:a.b/team/data/表',256)" NULL NULL NULL read)" \
    "$(precise_call 99 "$filegdb" "SHA2('99:survey.gdb',256)" NULL NULL NULL read)" \
    "$(precise_call 98 "$prefix" "SHA2('98:reports/quarter',256)" NULL NULL NULL read)" \
    "$(precise_call 98 "$prefix" "SHA2('98:reports/quarter',256)" NULL "$parquet" NULL metadata_read)" \
    "$(precise_call 12 "$table_path" "SHA2('12:public.orders',256)" NULL NULL "$metadata" read)" \
    "$(precise_call 99 "$raster" "SHA2('99:scene.tif',256)" "JSON_SET($tiff,'$.refs[1].target',$raster)" NULL NULL read)" \
    "$(precise_call 99 "$raster" "SHA2('99:scene.tif',256)" "JSON_SET($tiff,'$.refs[1].target',$object)" NULL NULL read)" \
    "$(precise_call 99 "$page" "SHA2('99:viewer.HTML',256)" "JSON_SET($html,'$.refs[0].role','data')" NULL NULL read)" \
    "$(precise_call 99 "$page" "SHA2('99:viewer.HTML',256)" "JSON_ARRAY_APPEND($html,'$.refs',JSON_OBJECT('target',$sidecar,'primary',false,'required',true,'role','texture'))" NULL NULL read)" \
    "$(precise_call 99 "$grid" "SHA2('99:grid.NC4',256)" "JSON_SET($html,'$.refs[0].target',$grid)" NULL NULL read)" \
    "$(precise_call 99 "$grid" "SHA2('99:grid.NC4',256)" "JSON_SET($netcdf,'$.refs[0].role','data')" NULL NULL read)" \
    "$(precise_call 99 "$grid" "SHA2('99:grid.NC4',256)" "JSON_ARRAY_APPEND($netcdf,'$.refs',JSON_OBJECT('target',$sidecar,'primary',false,'required',true,'role','mask'))" NULL NULL read)" \
    "$(precise_call 87 "$orders" "SHA2('87:orders.CSV',256)" "JSON_SET($csv_file,'$.format','json')" NULL NULL read)" \
    "$(precise_call 87 "$orders" "SHA2('87:orders.CSV',256)" "JSON_SET($csv_file,'$.refs[0].role','data')" NULL NULL read)" \
    "$(precise_call 99 "$raster" "SHA2('99:scene.tif',256)" "JSON_SET($netcdf,'$.refs[0].target',$raster)" NULL NULL read)"; do
    expect_error system_gate 1644 "START TRANSACTION; $target_call; COMMIT;"
    grep -Eq 'source_(item|grant)_' "$work/boundary.err"
done
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_grants WHERE request_id=$(uuid 125)")" = 0
receipt=system.engine_access_fulfillment_outcomes
test "$(caller system_gate <<<"SELECT outcome FROM $receipt WHERE request_id=$(uuid 13)")" = accepted
for statement in "UPDATE $receipt SET outcome='closed' WHERE request_id=$(uuid 13)" "DELETE FROM $receipt WHERE request_id=$(uuid 13)"; do
    expect_error system_gate 1644 "$statement"
    # The table's immutable triggers must reject even an account with DML privileges.
    if admin <<<"$statement" >"$work/immutable.out" 2>"$work/immutable.err"; then exit 1; fi
    grep -q '^ERROR 1644 ' "$work/immutable.err"
done
expect_error system_gate 1142 "TRUNCATE TABLE $receipt;"
pair=$(call task_production "$(uuid 11)" 1 NULL)
expect_error system_gate 1305 "$pair;"
for table in engine_access_grants engine_access_initial_grant_outcomes engine_access_upload_grant_outcomes; do
    expect_error system_gate 1142 "INSERT INTO system.$table () VALUES ();"
done
caller system_gate <<SQL
START TRANSACTION;
$pair;
$(call upload_creation "$(uuid 12)" 2 NULL);
$(call task_production NULL 3 "'source_access_denied'");
$(call upload_creation NULL 4 "'not_new'");
$(call catalog "$(uuid 13)" 0 NULL);
$(call independent "$(uuid 14)" 0 NULL);
INSERT INTO system.sample_audit VALUES(1),(2),(3),(4),(5),(6);
COMMIT;
SQL
# Result 3 was denied and has no parent Grant. This hits the outcome key
# after the new parent insert, so a following COMMIT exercises the savepoint.
expect_error system_gate 1062 "START TRANSACTION; INSERT INTO system.sample_audit VALUES(7);
 $(call task_production "$(uuid 15)" 3 NULL); COMMIT;"
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_grants WHERE request_id=$(uuid 15)")" = 0
expect_error system_gate 1062 "START TRANSACTION; $(call upload_creation "$(uuid 16)" 6 NULL);
 INSERT INTO system.sample_audit VALUES(1); ROLLBACK;"
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_grants WHERE request_id=$(uuid 16)")" = 0
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_upload_grant_outcomes WHERE upload_id=$(uuid 6)")" = 0
expect_error system_gate 1644 "START TRANSACTION; $(call independent "$(uuid 17)" 0 "'not_new'"); COMMIT;"
expect_error system_gate 3819 "START TRANSACTION; $(call task_production NULL 7 "'not_new'"); ROLLBACK;"
# Repeat with a missing Catalog receipt, stale human, wrong service identity,
# and a non-NFS upload. All attempts use the same restricted procedure.
expect_error system_gate 1644 "START TRANSACTION; $(call catalog "$(uuid 81)" 0 NULL); ROLLBACK;"
expect_error system_gate 1644 "START TRANSACTION; $(human_version=0 call independent "$(uuid 82)" 0 NULL); ROLLBACK;"
expect_error system_gate 1644 "START TRANSACTION; $(transfer_id=$manager_id call task_production "$(uuid 83)" 83 NULL); ROLLBACK;"
admin <<<"UPDATE engines SET lifecycle_state='disabled' WHERE id=99"
expect_error system_gate 1644 "START TRANSACTION; $(call upload_creation "$(uuid 84)" 84 NULL); ROLLBACK;"
admin <<<"UPDATE engines SET lifecycle_state='active' WHERE id=99"
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_grants WHERE request_id=$(uuid 13) AND boundary_hash=SHA2('receipt',256)")" = 1
for table in engine_access_initial_grant_outcomes engine_access_upload_grant_outcomes; do
    test "$(admin <<<"SELECT COUNT(*), SUM(outcome='issued'), SUM(outcome='denied') FROM $table")" = $'2\t1\t1'
done
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_grants")" = 4
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_grants WHERE approval_mode IN ('catalog','independent') AND request_id IN ($(uuid 13),$(uuid 14))")" = 2
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_initial_grant_outcomes WHERE grant_request_id=$(uuid 11) AND result_id=$(uuid 1) AND issuer_principal_id=$transfer_id AND issuer_membership_id=31001 AND recorded_at='2026-01-02 03:04:05.123456'")" = 1
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_upload_grant_outcomes WHERE grant_request_id=$(uuid 12) AND upload_id=$(uuid 2) AND item_fingerprint=SHA2('99:upload_2.geojson',256)")" = 1
test "$(admin <<<"SELECT COUNT(*) FROM sample_audit")" = 7
echo 'MySQL System source procedure: 4 Grants, 2 issued and 2 denied across both result tables; privileges and rollback verified'
admin <<'SQL'
DELIMITER $$
CREATE TRIGGER gate_refuse_initial_audit BEFORE INSERT ON audit_logs FOR EACH ROW
BEGIN
    IF NEW.event_name='system.engine_access_initial_grant.issued' AND NEW.entity_id='00000000-0000-4000-8000-000000000501' THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='gate rejected initial grant audit';
    END IF;
END$$
DELIMITER ;
SQL
(cd "$system_backend" && GOWORK=off ADDP_TEST_MYSQL_SOURCE_GRANT=1 ADDP_TEST_CATALOG_PRINCIPAL_ID="$catalog_id" ADDP_TEST_MYSQL_PASSWORD="$runtime_password" \
    go test ./internal/engineaccess -run '^Test(SourceGrantWriter|FulfillmentReceipt)AgainstMySQL$' -count=1 -timeout=60s -v) | tee "$work/source-writer.log"
grep -q '^--- PASS: TestSourceGrantWriterAgainstMySQL ' "$work/source-writer.log"
grep -q '^--- PASS: TestFulfillmentReceiptAgainstMySQL ' "$work/source-writer.log"
test "$(admin <<<"SELECT COUNT(*) FROM audit_logs WHERE event_name='system.engine_access_fulfillment.closed'")" = 1
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_fulfillment_outcomes WHERE outcome='closed'")" = 1
closed_id=$(admin <<<"SELECT request_id FROM engine_access_fulfillment_outcomes WHERE outcome='closed'")
test "$(admin <<<"SELECT COUNT(*) FROM audit_logs WHERE event_name='system.engine_access_fulfillment.closed' AND entity_id='$closed_id' AND tenant_id=7 AND principal_id=$catalog_id")" = 1
expect_error system_gate 1644 "START TRANSACTION; $(call catalog "'$closed_id'" 0 NULL); ROLLBACK;"
test "$(admin <<<"SELECT COUNT(*) FROM engine_access_grants WHERE request_id='$closed_id'")" = 0
echo 'System receipt: accepted authorizes the matching Catalog Grant; closed is immutable, audited once and cannot issue a Grant'

# Existing IAM and engine rights for the System service fixture. Only the
# delegation table receives the new write privileges in this installation.
admin <<'SQL'
INSERT INTO principals(id,principal_type) VALUES(40002,'user');
INSERT INTO users(id,display_name) VALUES(40002,'Delegated engine manager');
INSERT INTO tenant_memberships(id,tenant_id,principal_id,source_type,joined_at)
VALUES(50002,7,40002,'manual',NOW(6));
SET @member_version=(SELECT authorization_version FROM principals WHERE id=40002);
INSERT INTO refresh_token_families(principal_id,context_type,tenant_membership_id,issued_authorization_version,client_id,
    auth_type,audiences,scopes,authentication_methods,assurance_level,authenticated_at,expires_at)
VALUES(40002,'tenant',50002,@member_version,'addp-web','first_party',JSON_ARRAY('addp.api'),JSON_ARRAY(),JSON_ARRAY('pwd'),'aal1',
    NOW(6),NOW(6)+INTERVAL 1 HOUR);
SET @role_id=(SELECT id FROM roles WHERE role_key='tenant.engine_access_delegation_administrator');
INSERT INTO role_assignments(principal_id,role_id,scope_type,tenant_id,source_type,created_by_principal_id,grant_reason)
VALUES(40001,@role_id,'tenant',7,'manual',40001,'isolated management fixture');
SQL
(cd "$system_backend" && GOWORK=off ADDP_TEST_MYSQL_SOURCE_GRANT=1 ADDP_TEST_MYSQL_PASSWORD="$runtime_password" \
    go test ./internal/engineaccess -run '^TestEngineDelegationAgainstMySQL$' -count=1 -timeout=60s -v) | tee "$work/delegation.log"
grep -q '^--- PASS: TestEngineDelegationAgainstMySQL ' "$work/delegation.log"
test "$(admin <<<"SELECT COUNT(*) FROM audit_logs WHERE entity_type='engine_access_delegation' AND tenant_id=7 AND principal_id=40001 AND event_name IN ('system.engine_access_delegation.created','system.engine_access_delegation.revoked')")" = 2
test "$(admin <<<"SELECT COUNT(*) FROM refresh_token_families f JOIN principals p ON p.id=f.principal_id WHERE f.principal_id=40002 AND f.revoked_at IS NOT NULL AND f.revoked_reason='engine_access_delegation_changed' AND p.authorization_version=f.issued_authorization_version+2")" = 1
delegations=system.engine_access_delegations
expect_error system_gate 1644 "UPDATE $delegations SET grant_reason='changed' WHERE id=1;"
expect_error system_gate 1644 "DELETE FROM $delegations WHERE id=1;"
expect_error system_gate 1142 "TRUNCATE TABLE $delegations;"
echo 'System delegation: restricted create, read and versioned revocation passed; overlap serialized and history preserved'

# An ordinary delegated operator, a separate business confirmer and the
# registered Catalog runtime exercise System's normal application service.
admin <<'SQL'
INSERT INTO principals(id,principal_type) VALUES(40003,'user');
INSERT INTO users(id,display_name) VALUES(40003,'Catalog fulfillment operator');
INSERT INTO tenant_memberships(id,tenant_id,principal_id,source_type,joined_at)
VALUES(50003,7,40003,'manual',NOW(6));
UPDATE oauth_clients SET status='active',client_secret_hash='isolated-unusable-test-hash' WHERE client_id='addp-catalog';
SET @catalog=(SELECT service_principal_id FROM oauth_clients WHERE client_id='addp-catalog');
INSERT INTO tenant_memberships(id,tenant_id,principal_id,source_type,joined_at)
VALUES(50004,7,@catalog,'manual',NOW(6));
INSERT INTO roles(tenant_id,role_key,name,role_type,allowed_scope_types,allowed_principal_types,immutable,created_by_principal_id)
VALUES(7,'custom.catalog_confirmer','Catalog business confirmer','tenant_custom',JSON_ARRAY('tenant'),JSON_ARRAY('user'),0,40001);
SET @confirmer=LAST_INSERT_ID();
SET @entry=(SELECT id FROM permissions WHERE permission_key='catalog.entry.read');
SET @decision=(SELECT id FROM permissions WHERE permission_key='catalog.sharing_decision.create');
SET @search=(SELECT id FROM permissions WHERE permission_key='manager.search.execute');
INSERT INTO role_permissions(role_id,permission_id,source_type,created_by_principal_id)
VALUES(@confirmer,@entry,'tenant',40001),(@confirmer,@decision,'tenant',40001),(@confirmer,@search,'tenant',40001);
SET @authority=(SELECT id FROM roles WHERE role_key='tenant.source_data_authorizer');
SET @runtime=(SELECT id FROM roles WHERE role_key='tenant.catalog_runtime');
INSERT INTO role_assignments(principal_id,role_id,scope_type,tenant_id,source_type,created_by_principal_id,grant_reason)
VALUES(40002,@confirmer,'tenant',7,'manual',40001,'Catalog business confirmation'),
      (40003,@authority,'tenant',7,'manual',40001,'Catalog handling'),
      (@catalog,@runtime,'tenant',7,'manual',40001,'Catalog runtime');
SQL
(cd "$system_backend" && GOWORK=off ADDP_TEST_MYSQL_SOURCE_GRANT=1 ADDP_TEST_MYSQL_PASSWORD="$runtime_password" \
    go test ./internal/engineaccess -run '^TestCatalogFulfillmentServiceAgainstMySQL$' -count=1 -timeout=60s -v) | tee "$work/catalog-fulfillment.log"
grep -q '^--- PASS: TestCatalogFulfillmentServiceAgainstMySQL ' "$work/catalog-fulfillment.log"
test "$(admin <<<"SELECT COUNT(*) FROM audit_logs a JOIN engine_access_fulfillment_outcomes o ON o.request_id=a.entity_id WHERE a.event_name='system.engine_access_fulfillment.accepted' AND a.principal_id=$catalog_id AND o.outcome='accepted' AND o.binding->>'$.operator.principal_id'='40003'")" = 2
revocations=system.engine_access_grant_revocations
for stmt in "UPDATE $revocations SET reason='rewrite'" "DELETE FROM $revocations"; do
    expect_error system_gate 1644 "$stmt"
    if admin <<<"$stmt" >"$work/immutable.out" 2>"$work/immutable.err"; then exit 1; fi
    grep -q '^ERROR 1644 ' "$work/immutable.err"
done
expect_error system_gate 1142 "TRUNCATE TABLE $revocations;"
# Preserve the one prior revocation and independently account for FTP, HDFS, index, keyspace and topic withdrawals.
test "$(admin <<<"SELECT COUNT(*),SUM(g.engine_id NOT IN (82,87,88,89,90)),SUM(g.engine_id=90 AND g.node_recursive IS NULL),SUM(g.engine_id=90 AND g.node_recursive IS TRUE),SUM(g.engine_id=89 AND g.node_recursive IS NULL),SUM(g.engine_id=89 AND g.node_recursive IS TRUE),SUM(g.engine_id=88 AND g.node_recursive IS NULL),SUM(g.engine_id=88 AND g.node_recursive IS TRUE),SUM(g.engine_id=87 AND g.node_recursive IS NULL),SUM(g.engine_id=87 AND g.node_recursive IS FALSE),SUM(g.engine_id=82 AND g.node_recursive IS NULL),SUM(g.engine_id=82 AND g.node_recursive IS FALSE) FROM audit_logs a JOIN engine_access_grant_revocations r ON r.request_id=a.entity_id JOIN engine_access_grants g ON g.request_id=r.request_id WHERE a.event_name='system.engine_access_grant.revoked' AND a.principal_id=r.revoked_by_principal_id AND a.tenant_id=7")" = $'11\t1\t1\t1\t1\t1\t1\t1\t1\t1\t1\t1'
test "$(admin <<<"SELECT COUNT(*) FROM audit_logs a JOIN engine_access_grants g ON g.request_id=a.entity_id WHERE a.event_name='system.engine_access_grant.issued' AND a.principal_id=$catalog_id AND a.tenant_id=7 AND g.approval_mode='catalog'")" = 2

# Issue through the production service with only the original execution
# permissions. Do not give the human role grant administration as a shortcut.
# Engine 84 already has a revoked engine-wide grant in its history.
admin <<'SQL'
INSERT INTO engines(id,tenant_id,name,engine_type,connection_info,identity_key)
VALUES(184,7,'Creator database','mysql',JSON_OBJECT(),JSON_OBJECT('id',184));
INSERT INTO roles(tenant_id,role_key,name,role_type,allowed_scope_types,allowed_principal_types,immutable,created_by_principal_id)
VALUES(7,'custom.creator_execute','Production execution only','tenant_custom',JSON_ARRAY('tenant'),JSON_ARRAY('user'),0,40001);
SET @creator=LAST_INSERT_ID();
INSERT INTO role_permissions(role_id,permission_id,source_type,created_by_principal_id)
SELECT @creator,id,'tenant',40001 FROM permissions WHERE permission_key IN ('system.execution_authorization.create','transfer.task.execute');
SET @transfer=(SELECT service_principal_id FROM oauth_clients WHERE client_id='addp-transfer');
SET @runtime=(SELECT id FROM roles WHERE role_key='tenant.transfer_runtime');
INSERT INTO role_assignments(principal_id,role_id,scope_type,tenant_id,source_type,created_by_principal_id,grant_reason)
VALUES(40001,@creator,'tenant',7,'manual',40001,'Create output'),(@transfer,@runtime,'tenant',7,'manual',40001,'Transfer runtime');
SQL
(cd "$system_backend" && GOWORK=off ADDP_TEST_MYSQL_SOURCE_GRANT=1 ADDP_TEST_MYSQL_PASSWORD="$runtime_password" \
    go test ./internal/engineaccess -run '^TestCreatorMaintenanceAgainstMySQL$' -count=1 -timeout=60s -v) | tee "$work/creator-grant.log"
grep -q '^--- PASS: TestCreatorMaintenanceAgainstMySQL ' "$work/creator-grant.log"
test "$(admin <<<"SELECT COUNT(*) FROM audit_logs WHERE event_name='system.engine_access_grant.table_creator' AND tenant_id=7 AND principal_id=$transfer_id")" = 1

# Use the installed execution store and the restricted runtime for the offline
# Knowledge document. Keep the read Grant separate from functional permissions.
admin <<'SQL'
CREATE DATABASE common;
GRANT ALL ON common.* TO 'source_installer'@'%' WITH GRANT OPTION;
GRANT SELECT,INSERT,UPDATE,DELETE ON common.* TO 'system_gate'@'%';
SET @knowledge=(SELECT service_principal_id FROM oauth_clients WHERE client_id='addp-knowledge');
INSERT INTO tenant_memberships(id,tenant_id,principal_id,source_type,joined_at)
VALUES(50005,7,@knowledge,'manual',NOW(6));
INSERT INTO roles(tenant_id,role_key,name,role_type,allowed_scope_types,allowed_principal_types,immutable,created_by_principal_id)
VALUES(7,'custom.knowledge_index','Index exact documents','tenant_custom',JSON_ARRAY('tenant'),JSON_ARRAY('user'),0,40001);
SET @reader=LAST_INSERT_ID();
INSERT INTO role_permissions(role_id,permission_id,source_type,created_by_principal_id)
SELECT @reader,id,'tenant',40001 FROM permissions WHERE permission_key IN ('knowledge.library.update','meta.catalog.read','manager.data_item.read');
SET @runtime=(SELECT id FROM roles WHERE role_key='tenant.knowledge_runtime');
INSERT INTO role_assignments(principal_id,role_id,scope_type,tenant_id,source_type,created_by_principal_id,grant_reason)
VALUES(40002,@reader,'tenant',7,'manual',40001,'Index document'),(@knowledge,@runtime,'tenant',7,'manual',40001,'Knowledge runtime');
SQL
"$work/system-server" prepare-database common
(cd "$system_backend" && GOWORK=off ADDP_TEST_MYSQL_SOURCE_GRANT=1 ADDP_TEST_MYSQL_PASSWORD="$runtime_password" \
    go test ./internal/engineaccess -run '^TestKnowledgeBatchAgainstMySQL$' -count=1 -timeout=60s -v) | tee "$work/knowledge-batch.log"
grep -q '^ *--- PASS: TestKnowledgeBatchAgainstMySQL/Knowledge_exact_document_execution_authorization ' "$work/knowledge-batch.log"
