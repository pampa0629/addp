// Package privatedb confines the two private Knowledge commands to their runtime login.
package privatedb

import (
	"context"
	"errors"
	"strings"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var ErrLogin = errors.New("dedicated Knowledge login required")

func WithLogin(ctx context.Context, dsn string, use func(*gorm.DB) error) error {
	if strings.TrimSpace(dsn) == "" {
		return ErrLogin
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	// Execution is supported only for a dedicated Knowledge login. In
	// particular a privileged connection with SET ROLE is not equivalent.
	var dedicated bool
	if err := pool.QueryRowContext(ctx, "SELECT session_user = 'addp_knowledge' AND current_user = session_user").Scan(&dedicated); err != nil {
		return err
	}
	if !dedicated {
		return ErrLogin
	}
	var allowed bool
	if err := pool.QueryRowContext(ctx, executionScope).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return ErrLogin
	}
	return use(db)
}

// executionScope checks the effective privileges installed by
// scripts/infra/install-knowledge-execution-scope.sql. Do not test writability
// with an INSERT or nextval: even a rolled-back probe consumes a sequence value.
const executionScope = `
SELECT has_schema_privilege('common','USAGE')
  AND has_sequence_privilege('common.task_executions_id_seq','USAGE')
  AND NOT has_any_column_privilege('common.task_executions','SELECT,INSERT,UPDATE,REFERENCES')
  AND NOT has_table_privilege('common.task_executions','DELETE,TRUNCATE,TRIGGER')
  AND (SELECT count(*)=2 FROM pg_catalog.pg_trigger
       WHERE tgrelid='common.task_executions'::regclass AND tgenabled IN ('O','A')
         AND tgname IN ('knowledge_execution_transition','knowledge_execution_binding'))
  AND v.relkind='v' AND v.reloptions @> ARRAY['security_barrier=true','check_option=cascaded']
  AND has_table_privilege(v.oid,'SELECT')
  AND NOT has_table_privilege(v.oid,'INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER,REFERENCES')
  AND (SELECT bool_and(has_column_privilege(v.oid,col,'INSERT'))
       FROM unnest(ARRAY['tenant_id','execution_id','module','source','task_type','source_task_id',
         'trigger_type','execution_boundary','max_attempts','actor_principal_id','actor_tenant_membership_id',
         'issued_authorization_version','triggered_by','execution_config','metadata','status','created_at','updated_at']) AS cols(col))
  AND (SELECT bool_and(has_column_privilege(v.oid,col,'UPDATE'))
       FROM unnest(ARRAY['execution_authorization_id','authorization_expires_at','updated_at','status','started_at',
         'attempt','lease_owner','lease_token','lease_expires_at','completed_at','execution_time_ms','metadata','error_details']) AS cols(col))
FROM pg_catalog.pg_class v WHERE v.oid='common.knowledge_task_executions'::regclass`
