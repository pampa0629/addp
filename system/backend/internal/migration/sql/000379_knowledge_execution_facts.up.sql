BEGIN;

-- Common may be installed after System. Resolve its relation at call time.
-- No privileged definer at migration time. A separate DBA cutover can assign
-- this one routine to an isolated NOLOGIN role with column privileges.
CREATE FUNCTION system.knowledge_execution_facts(
    execution_key text, tenant bigint, actor bigint, membership bigint, auth_version bigint,
    pending boolean, expected_attempt integer, token uuid, authorization_key bigint, deadline timestamptz)
RETURNS TABLE(execution_config jsonb, source_task_id text)
LANGUAGE plpgsql VOLATILE SECURITY INVOKER SET search_path=pg_catalog,pg_temp AS $facts$
DECLARE lease_deadline timestamptz;
BEGIN
 SELECT e.execution_config::jsonb, e.source_task_id::text, e.lease_expires_at
 INTO execution_config, source_task_id, lease_deadline
 FROM common.task_executions e
 WHERE e.execution_id=execution_key AND e.tenant_id=tenant
   AND e.module='knowledge' AND e.source='knowledge' AND e.task_type='knowledge_batch_index'
   AND e.execution_boundary='bounded' AND e.trigger_type='manual' AND e.max_attempts=1
   AND e.parent_execution_id IS NULL AND e.retry_of_execution_id IS NULL
   AND e.actor_principal_id=actor AND e.triggered_by=actor
   AND e.actor_tenant_membership_id=membership AND e.issued_authorization_version=auth_version
   AND e.source_task_id=e.execution_config->>'batch_id'
   AND ((pending AND expected_attempt=0 AND e.status='pending' AND e.attempt=0
        AND e.execution_authorization_id IS NULL AND e.authorization_expires_at IS NULL
        AND e.lease_token IS NULL AND e.lease_owner IS NULL AND e.lease_expires_at IS NULL)
     OR (NOT pending AND expected_attempt=1 AND e.status='running' AND e.attempt=1
        AND e.lease_token=token AND length(trim(e.lease_owner))>0
        AND e.lease_expires_at>clock_timestamp() AND e.execution_authorization_id=authorization_key
        AND e.authorization_expires_at=deadline AND deadline>clock_timestamp()))
 FOR SHARE OF e;
 -- A conflicting lock can outlive either deadline without changing the row.
 IF FOUND AND (pending OR (lease_deadline>clock_timestamp() AND deadline>clock_timestamp()))
 THEN RETURN NEXT; END IF;
END
$facts$;
REVOKE ALL ON FUNCTION system.knowledge_execution_facts FROM PUBLIC;

-- Preserve 376's independent INSERT guard and compare the frozen JSONB inside
-- the issuing transaction. No additional privileges on the trigger itself.
CREATE OR REPLACE FUNCTION system.validate_knowledge_batch_source() RETURNS trigger
 LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog,pg_temp AS $guard$
BEGIN
 IF NOT EXISTS (SELECT FROM system.knowledge_execution_facts(
    NEW.execution_id::text, NEW.tenant_id, NEW.actor_principal_id, NEW.tenant_membership_id,
    NEW.issued_authorization_version, true, 0, NULL, NULL, NULL) e
    WHERE e.execution_config=NEW.source_read_scope->'knowledge_batch')
 THEN RAISE EXCEPTION 'Knowledge scope requires the exact pending execution' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END
$guard$;
REVOKE ALL ON FUNCTION system.validate_knowledge_batch_source FROM PUBLIC;

COMMIT;
