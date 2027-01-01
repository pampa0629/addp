CREATE TRIGGER IF NOT EXISTS execution_knowledge_batch_insert
BEFORE INSERT ON execution_authorizations FOR EACH ROW
BEGIN
    IF NEW.audience='knowledge' AND NOT EXISTS (
        SELECT 1 FROM common.task_executions e
        WHERE e.execution_id=NEW.execution_id AND e.tenant_id=NEW.tenant_id
          AND e.module='knowledge' AND e.source='knowledge' AND e.task_type='knowledge_batch_index'
          AND e.execution_boundary='bounded' AND e.trigger_type='manual' AND e.parent_execution_id IS NULL
          AND e.source_task_id=e.execution_config->>'$.batch_id'
          AND e.max_attempts=1 AND e.status='pending' AND e.attempt=0
          AND e.execution_authorization_id IS NULL AND e.authorization_expires_at IS NULL
          AND e.lease_token IS NULL AND e.lease_owner IS NULL AND e.lease_expires_at IS NULL
          AND e.triggered_by=NEW.actor_principal_id AND e.actor_principal_id=NEW.actor_principal_id
          AND e.actor_tenant_membership_id=NEW.tenant_membership_id AND e.issued_authorization_version=NEW.issued_authorization_version
          AND e.execution_config=JSON_EXTRACT(NEW.source_read_scope,'$.knowledge_batch')
        FOR SHARE
    ) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30001, MESSAGE_TEXT='Knowledge scope requires the exact pending execution';
    END IF;
END
