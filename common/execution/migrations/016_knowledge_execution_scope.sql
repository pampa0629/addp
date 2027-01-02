-- Closed projection. Future TaskExecution columns require explicit review.
CREATE VIEW common.knowledge_task_executions WITH (security_barrier=true) AS
 SELECT id, tenant_id, execution_id, module, source, task_type, source_task_id,
        parent_execution_id, trigger_type, execution_boundary, max_attempts,
        actor_principal_id, actor_tenant_membership_id, issued_authorization_version,
        triggered_by, execution_config, metadata, execution_authorization_id,
        authorization_expires_at, attempt, status, progress, started_at,
        lease_owner, lease_token, lease_expires_at, completed_at, execution_time_ms,
        error_details, created_at, updated_at
 FROM common.task_executions
 WHERE module='knowledge' AND source='knowledge' AND task_type='knowledge_batch_index'
   AND trigger_type='manual' AND execution_boundary='bounded' AND max_attempts=1
   AND parent_execution_id IS NULL AND retry_of_execution_id IS NULL
   AND tenant_id>0 AND triggered_by=actor_principal_id
   AND actor_tenant_membership_id IS NOT NULL AND issued_authorization_version IS NOT NULL
   AND source_task_id=execution_config->>'batch_id'
 WITH CASCADED CHECK OPTION;
REVOKE ALL ON common.knowledge_task_executions FROM PUBLIC;
