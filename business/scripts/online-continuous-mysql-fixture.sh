# Sourced only after online-continuous-fixture.sh validates the disposable Hosted deployment.
mysql_fixture=addp-continuous-mysql-online-disposable
mysql_db=cdc_business
mysql_table=continuous_cdc_target
mysql_query() {
  owned "$mysql_fixture"
  docker exec -i "$mysql_fixture" sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --protocol=TCP -h127.0.0.1 -uroot -NB "$@"' sh "$@"
}
case "$action" in
  *-mysql-inflight)
    [[ "${ADDP_ONLINE_CDC_INFLIGHT:-}" == 1 ]] || fail 'dedicated transaction case required'
    case "$action" in
      install-mysql-inflight)
        psql_owned -q <<'SQL'
CREATE TABLE public.apply_gate (id int PRIMARY KEY, commits int NOT NULL);
INSERT INTO public.apply_gate VALUES (1,0);
CREATE FUNCTION public.hold_apply() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  UPDATE public.apply_gate SET commits=commits+1 WHERE id=1;
  RETURN NEW;
END $$;
CREATE TRIGGER hold_apply AFTER UPDATE ON addp_transfer.apply_positions
FOR EACH ROW WHEN (NEW.next_offset > OLD.next_offset) EXECUTE FUNCTION public.hold_apply();
SQL
        mysql_query "$mysql_db" <<'SQL'
CREATE TABLE apply_gate (id int PRIMARY KEY, commits int NOT NULL) ENGINE=InnoDB;
INSERT INTO apply_gate VALUES (1,0);
DELIMITER //
CREATE TRIGGER hold_apply AFTER UPDATE ON _addp_transfer_apply_positions FOR EACH ROW
BEGIN
  IF NEW.next_offset > OLD.next_offset THEN
    UPDATE apply_gate SET commits=commits+1 WHERE id=1;
  END IF;
END//
DELIMITER ;
SQL
        ;;
      hold-mysql-inflight)
        case "$2" in
          postgresql) psql_owned -q ;;
          mysql) mysql_query --unbuffered "$mysql_db" ;;
          *) fail 'unknown target' ;;
        esac ;;
      waiting-mysql-inflight)
        case "$2" in
          postgresql) psql_owned -q -c "SELECT count(*) FROM pg_stat_activity
            WHERE datname=current_database() AND wait_event_type='Lock' AND query ILIKE '%UPDATE addp_transfer.apply_positions%'
            AND cardinality(pg_blocking_pids(pid))>0" ;;
          mysql) mysql_query "$mysql_db" -e "SELECT COUNT(*) FROM performance_schema.data_lock_waits w
            JOIN performance_schema.data_locks l ON l.engine_lock_id=w.requesting_engine_lock_id AND l.engine=w.engine
            WHERE l.object_schema=DATABASE() AND l.object_name='apply_gate' AND l.lock_type='RECORD'" ;;
          *) fail 'unknown target' ;;
        esac ;;
      state-mysql-inflight)
        [[ "$3" =~ ^[0-9a-f]{8}-([0-9a-f]{4}-){3}[0-9a-f]{12}$ ]] || fail 'exact apply identity required'
        case "$2" in
          postgresql) psql_owned -q -c "BEGIN; SET LOCAL lock_timeout='5s';
            SELECT next_offset FROM addp_transfer.apply_positions WHERE apply_identity='$3' AND partition='0' FOR UPDATE;
            SELECT commits FROM public.apply_gate WHERE id=1;
            SELECT label FROM public.continuous_cdc_target ORDER BY id FOR UPDATE; ROLLBACK;" ;;
          mysql) mysql_query "$mysql_db" -e "SET SESSION innodb_lock_wait_timeout=5; START TRANSACTION;
            SELECT next_offset FROM _addp_transfer_apply_positions WHERE apply_identity='$3' AND partition_key='0' FOR UPDATE;
            SELECT commits FROM apply_gate WHERE id=1;
            SELECT label FROM continuous_cdc_target ORDER BY id FOR UPDATE; ROLLBACK;" ;;
          *) fail 'unknown target' ;;
        esac ;;
      emit-mysql-inflight)
        case "$2" in disable|expiry|revoke|held) ;; *) fail 'unknown event' ;; esac
        psql_owned -q -c "UPDATE public.continuous_source SET label='business-value-sentinel-$2' WHERE id=1" ;;
      *) fail 'unknown transaction action' ;;
    esac ;;
  start-mysql)
    ! docker container inspect "$mysql_fixture" >/dev/null 2>&1 || fail 'refusing existing MySQL target fixture'
    export MYSQL_ROOT_PASSWORD
    MYSQL_ROOT_PASSWORD=$(openssl rand -hex 24)
    docker run -d --name "$mysql_fixture" --network addp-network --label com.addp.online-fixture=continuous \
      --label "com.addp.online-run=$owner" -e MYSQL_ROOT_PASSWORD \
      mysql:8.0@sha256:7dcddc01f13bab2f15cde676d44d01f61fc9f99fe7785e86196dfc07d358ae2b >/dev/null
    for _ in $(seq 1 60); do
      if [[ $(mysql_query -e 'SELECT 1' 2>/dev/null) == 1 ]]; then break; fi
      sleep 1
    done
    mysql_query <<'SQL'
CREATE DATABASE cdc_business;
CREATE DATABASE addp_transfer_cdc_stage;
CREATE USER 'addp_cdc_owner'@'localhost' ACCOUNT LOCK;
GRANT PROCESS ON *.* TO 'addp_cdc_owner'@'localhost';
GRANT CREATE,DROP,ALTER,INSERT,SELECT ON addp_transfer_cdc_stage.* TO 'addp_cdc_owner'@'localhost';
SQL
    for script in cdc_target_init.sql cdc_target_registration.sql cdc_target_routines.sql; do
      mysql_query "$mysql_db" < "$ROOT_DIR/common/engine/plugins/mysql/$script"
    done
    export CDC_WORKER_SECRET CDC_REGISTRAR_SECRET CDC_APPROVER_SECRET
    CDC_WORKER_SECRET=$(openssl rand -hex 24)
    CDC_REGISTRAR_SECRET=$(openssl rand -hex 24)
    CDC_APPROVER_SECRET=$(openssl rand -hex 24)
    mysql_query "$mysql_db" <<SQL
GRANT SELECT,UPDATE(innodb_table_id,innodb_name) ON _addp_transfer_cdc_approvals TO 'addp_cdc_owner'@'localhost';
GRANT CREATE,INSERT ON $mysql_table TO 'addp_cdc_owner'@'localhost';
GRANT EXECUTE ON PROCEDURE _addp_transfer_cdc_prepare TO 'addp_cdc_owner'@'localhost';
GRANT EXECUTE ON PROCEDURE _addp_transfer_cdc_check TO 'addp_cdc_owner'@'localhost';
GRANT EXECUTE ON PROCEDURE _addp_transfer_cdc_filename TO 'addp_cdc_owner'@'localhost';
CREATE USER 'cdc_worker'@'%' IDENTIFIED BY '$CDC_WORKER_SECRET';
GRANT SELECT,INSERT,UPDATE ON _addp_transfer_apply_positions TO 'cdc_worker'@'%';
GRANT CREATE,SELECT,INSERT,UPDATE,DELETE ON $mysql_table TO 'cdc_worker'@'%';
REVOKE CREATE ON $mysql_table FROM 'cdc_worker'@'%';
GRANT EXECUTE ON PROCEDURE _addp_transfer_cdc_prepare TO 'cdc_worker'@'%';
GRANT EXECUTE ON PROCEDURE _addp_transfer_cdc_check TO 'cdc_worker'@'%';
CREATE USER 'cdc_registrar'@'%' IDENTIFIED BY '$CDC_REGISTRAR_SECRET';
GRANT SELECT,INSERT(apply_identity,tenant_id,task_id,engine_id,target_name,server_uuid,engine_version,definition_hash,revision,expires_at),
 UPDATE(engine_version,definition_hash,revision,expires_at) ON _addp_transfer_cdc_approvals TO 'cdc_registrar'@'%';
CREATE USER 'cdc_approver'@'%' IDENTIFIED BY '$CDC_APPROVER_SECRET';
GRANT LOCK TABLES ON cdc_business.* TO 'cdc_approver'@'%';
GRANT CREATE,SELECT,ALTER ON $mysql_table TO 'cdc_approver'@'%';
REVOKE CREATE ON $mysql_table FROM 'cdc_approver'@'%';
GRANT EXECUTE ON PROCEDURE _addp_transfer_cdc_check TO 'cdc_approver'@'%';
SQL
    umask 077
    mkdir "$secret/mysql-system" "$secret/mysql-transfer"
    python3 - "$secret" "$mysql_fixture" <<'PY'
import json, os, sys
from pathlib import Path
base = Path(sys.argv[1])
for directory, user, key in [('mysql-system','cdc_registrar','CDC_REGISTRAR_SECRET'), ('mysql-transfer','cdc_approver','CDC_APPROVER_SECRET')]:
    (base / directory / 'pending').write_text(json.dumps({'user': user, 'password': os.environ[key]}))
(base / 'continuous-mysql.json').write_text(json.dumps({'name':'Hosted CDC business MySQL','description':'Disposable scoped CDC target','engine_type':'mysql','engine_origin':'general','connection_info':{'host':sys.argv[2],'port':3306,'database':'cdc_business','user':'cdc_worker','password':os.environ['CDC_WORKER_SECRET']}}))
PY
    ;;
  verify-mysql-empty)
    [[ $(mysql_query "$mysql_db" -e "SELECT (SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='$mysql_table')+(SELECT COUNT(*) FROM _addp_transfer_cdc_approvals)") == 0 ]] ;;
  emit-mysql-grace)
    psql_owned -c "UPDATE public.continuous_source SET label='business-value-sentinel-grace' WHERE id=1" >/dev/null ;;
  emit-mysql-disabled)
    psql_owned -c "UPDATE public.continuous_source SET label='business-value-sentinel-disabled' WHERE id=1" >/dev/null ;;
  verify-mysql-initial|verify-mysql-grace|verify-mysql-disabled|verify-mysql-mutated|verify-mysql-resumed|verify-mysql-replayed|verify-mysql-renewed)
    columns=id,label
    case "$action" in
      verify-mysql-initial) expected=$'1\tbusiness-value-sentinel-initial\n2\tbusiness-value-sentinel-delete' ;;
      verify-mysql-grace) expected=$'1\tbusiness-value-sentinel-grace\n2\tbusiness-value-sentinel-delete' ;;
      verify-mysql-disabled) expected=$'1\tbusiness-value-sentinel-disabled\n2\tbusiness-value-sentinel-delete' ;;
      verify-mysql-mutated) expected=$'1\tbusiness-value-sentinel-updated\n3\tbusiness-value-sentinel-inserted' ;;
      verify-mysql-renewed) columns="id,label,COALESCE(scan_extra,'')"; expected=$'1\tbusiness-value-sentinel-expired\tbusiness-value-sentinel-added\n5\tbusiness-value-sentinel-expired\t' ;;
      verify-mysql-replayed) columns="id,label,COALESCE(scan_extra,'')"; expected=$'1\tbusiness-value-sentinel-revoked\tbusiness-value-sentinel-added\n4\tbusiness-value-sentinel-revoked\t' ;;
      verify-mysql-resumed) columns="id,label,COALESCE(scan_extra,'')"; expected=$'1\tbusiness-value-sentinel-updated\tbusiness-value-sentinel-added\n3\tbusiness-value-sentinel-inserted\t' ;;
    esac
    actual=$(mysql_query "$mysql_db" -e "SELECT $columns FROM $mysql_table ORDER BY id") || exit 1
    [[ "$actual" == "$expected" ]] ;;
  verify-mysql-blocked)
    [[ $(mysql_query "$mysql_db" -e "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='$mysql_table' AND column_name='scan_extra'") == 0 ]] ;;
  emit-mysql-revoked|emit-mysql-expired)
    case "$action" in
      emit-mysql-revoked) marker=revoked; removed=3; inserted=4 ;;
      emit-mysql-expired) marker=expired; removed=4; inserted=5 ;;
    esac
    psql_owned -c "BEGIN; UPDATE public.continuous_source SET label='business-value-sentinel-$marker' WHERE id=1;
      DELETE FROM public.continuous_source WHERE id=$removed;
      INSERT INTO public.continuous_source(id,label) VALUES ($inserted,'business-value-sentinel-$marker'); COMMIT;" >/dev/null ;;
  verify-mysql-position)
    [[ "${2:-}" =~ ^[0-9a-f]{8}-([0-9a-f]{4}-){3}[0-9a-f]{12}$ && "${3:-}" =~ ^[0-9]+$ ]] || fail 'exact task apply identity and offset required'
    [[ $(mysql_query "$mysql_db" -e "SELECT next_offset FROM _addp_transfer_apply_positions
      WHERE apply_identity='$2' AND partition_key='0' AND target_identity='$mysql_db.$mysql_table'
        AND position_type='kafka_offset' AND position_version='v1'") == "$3" ]] ;;
  verify-mysql-expiry)
    [[ "${2:-}" =~ ^[0-9a-f]{8}-([0-9a-f]{4}-){3}[0-9a-f]{12}$ ]] || fail 'exact task apply identity required'
    mysql_query "$mysql_db" -e "SELECT a.revision,a.innodb_table_id,a.expires_at<=UTC_TIMESTAMP(6),
      DATE_FORMAT(a.expires_at,'%Y-%m-%dT%H:%i:%s.%fZ') FROM _addp_transfer_cdc_approvals a
      JOIN information_schema.innodb_tables t ON t.table_id=a.innodb_table_id AND BINARY t.name=a.innodb_name
      WHERE a.apply_identity='$2' AND a.target_name='$mysql_table' AND a.server_uuid=@@server_uuid AND t.name='$mysql_db/$mysql_table'" ;;
  verify-mysql-bound)
    [[ "${2:-}" =~ ^[1-9][0-9]*$ && "${3:-}" =~ ^[1-9][0-9]*$ && "${4:-}" =~ ^[1-9][0-9]*$ && "${5:-}" =~ ^[1-9][0-9]*$ && "${6:-}" =~ ^[1-9][0-9]*$ ]] || fail 'exact approval binding required'
    [[ $(mysql_query "$mysql_db" -e "SELECT COUNT(*) FROM _addp_transfer_cdc_approvals a JOIN information_schema.innodb_tables t ON t.table_id=a.innodb_table_id AND BINARY t.name=a.innodb_name WHERE a.tenant_id=$2 AND a.task_id=$3 AND a.engine_id=$4 AND a.engine_version=$5 AND a.revision=$6 AND a.target_name='$mysql_table' AND a.server_uuid=@@server_uuid AND t.name='$mysql_db/$mysql_table' AND a.expires_at>UTC_TIMESTAMP(6)") == 1 ]] ;;
  stop-mysql)
    if docker container inspect "$mysql_fixture" >/dev/null 2>&1; then owned "$mysql_fixture"; docker rm -fv "$mysql_fixture" >/dev/null; fi
    ! docker container inspect "$mysql_fixture" >/dev/null 2>&1 ;;
  *) fail 'unknown MySQL target fixture action' ;;
esac
