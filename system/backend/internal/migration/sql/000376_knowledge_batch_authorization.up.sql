BEGIN;

-- Only the existing Knowledge runtime consumes a Knowledge execution. No user or source grants.
CREATE TEMP TABLE knowledge_batch_holders ON COMMIT DROP AS
SELECT p.id, p.authorization_version FROM system.principals p
WHERE EXISTS (SELECT 1 FROM system.service_principals sp WHERE sp.id=p.id AND sp.name='addp-knowledge')
 OR EXISTS (SELECT 1 FROM system.role_assignments a JOIN system.roles r ON r.id=a.role_id
 WHERE a.principal_id=p.id AND a.status='active' AND r.role_key='tenant.knowledge_runtime' AND r.tenant_id IS NULL);

INSERT INTO system.role_permissions(role_id,permission_id,source_type)
SELECT r.id,p.id,'product' FROM system.roles r JOIN system.permissions p
 ON p.permission_key='system.execution_authorization.execute' AND p.status='active'
WHERE r.role_key='tenant.knowledge_runtime' AND r.tenant_id IS NULL AND r.status='active';

-- Invalidate only once even when catalog triggers are active during upgrade.
UPDATE system.principals p SET authorization_version=p.authorization_version+1, updated_at=now()
 FROM knowledge_batch_holders h WHERE p.id=h.id AND p.authorization_version=h.authorization_version;

ALTER TABLE system.execution_authorizations DROP CONSTRAINT execution_authorizations_audience_check,
 ADD CONSTRAINT execution_authorizations_audience_check CHECK
 (audience IN ('model','quality','develop','transfer','service','duckdb','ontology','manager','cleanup','spark','trino','knowledge'));

ALTER TABLE system.execution_authorizations DROP CONSTRAINT execution_authorizations_source_read_scope_check,
 ADD CONSTRAINT execution_authorizations_source_read_scope_check CHECK (
  (source_read_scope IS NULL AND audience NOT IN ('manager','knowledge')) OR ((
   audience='manager' AND source_type='user' AND internal_task IS NULL
   AND source_notebook_session_authorization_id IS NULL
   AND source_execution_attempt IS NULL AND source_execution_lease_token IS NULL
   AND ((jsonb_typeof(source_read_scope)='object'
     AND source_read_scope ?& ARRAY['config_digest','read_set']
     AND source_read_scope-ARRAY['config_digest','read_set']='{}'::jsonb
     AND jsonb_typeof(source_read_scope->'config_digest')='string'
     AND source_read_scope->>'config_digest' ~ '^[0-9a-f]{64}$'
     AND jsonb_typeof(source_read_scope->'read_set')='object'
     AND (source_read_scope->'read_set')-ARRAY['paths']='{}'::jsonb
     AND jsonb_typeof(source_read_scope->'read_set'->'paths')='array'
     AND jsonb_array_length(source_read_scope->'read_set'->'paths') BETWEEN 1 AND 200)
    OR system.valid_manager_file_scope(source_read_scope))
  ) IS TRUE) OR ((
   audience='transfer' AND source_type='user' AND internal_task IS NULL AND cleanup_scope IS NULL
   AND source_notebook_session_authorization_id IS NULL
   AND source_execution_attempt IS NULL AND source_execution_lease_token IS NULL
   AND (system.valid_filegdb_export_source_scope(source_read_scope) OR system.valid_transfer_object_source_scope(source_read_scope))
  ) IS TRUE) OR ((
   audience='knowledge' AND source_type='user' AND internal_task IS NULL AND cleanup_scope IS NULL
   AND source_notebook_session_authorization_id IS NULL AND develop_file_scope IS NULL
   AND source_execution_attempt IS NULL AND source_execution_lease_token IS NULL
   AND jsonb_typeof(source_read_scope)='object'
   AND source_read_scope - ARRAY['config_digest','knowledge_batch','engine_versions']='{}'::jsonb
   AND source_read_scope->>'config_digest' ~ '^[0-9a-f]{64}$'
   AND jsonb_typeof(source_read_scope->'engine_versions')='object'
   AND source_read_scope->'knowledge_batch'->>'version'='1'
   AND jsonb_array_length(source_read_scope->'knowledge_batch'->'entries') BETWEEN 1 AND 100
  ) IS TRUE));

-- Retain the previous insert guards for every other audience and the
-- existing immutable scope guard on all updates.
DROP TRIGGER trg_execution_source_read_scope ON system.execution_authorizations;
CREATE TRIGGER trg_execution_source_read_scope BEFORE INSERT ON system.execution_authorizations
 FOR EACH ROW WHEN (NEW.audience <> 'knowledge') EXECUTE FUNCTION system.validate_execution_source_read_scope();
CREATE TRIGGER trg_execution_source_read_scope_update BEFORE UPDATE ON system.execution_authorizations
 FOR EACH ROW EXECUTE FUNCTION system.validate_execution_source_read_scope();

CREATE FUNCTION system.validate_knowledge_batch_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM common.task_executions e
   WHERE e.execution_id=NEW.execution_id::text AND e.tenant_id=NEW.tenant_id
    AND e.module='knowledge' AND e.source='knowledge' AND e.task_type='knowledge_batch_index'
    AND e.execution_boundary='bounded' AND e.trigger_type='manual' AND e.parent_execution_id IS NULL
    AND e.source_task_id=e.execution_config->>'batch_id' AND e.max_attempts=1 AND e.status='pending' AND e.attempt=0
    AND e.execution_authorization_id IS NULL AND e.authorization_expires_at IS NULL
    AND e.lease_token IS NULL AND e.lease_owner IS NULL AND e.lease_expires_at IS NULL
    AND e.triggered_by=NEW.actor_principal_id AND e.actor_principal_id=NEW.actor_principal_id
    AND e.actor_tenant_membership_id=NEW.tenant_membership_id AND e.issued_authorization_version=NEW.issued_authorization_version
    AND e.execution_config=NEW.source_read_scope->'knowledge_batch' FOR SHARE OF e)
 THEN RAISE EXCEPTION 'Knowledge scope requires the exact pending execution' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER trg_knowledge_batch_source BEFORE INSERT ON system.execution_authorizations
 FOR EACH ROW WHEN (NEW.audience='knowledge') EXECUTE FUNCTION system.validate_knowledge_batch_source();

CREATE OR REPLACE FUNCTION system.validate_manager_source_engine_scope() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE auth system.execution_authorizations; scope_engine bigint;
BEGIN
 SELECT * INTO auth FROM system.execution_authorizations WHERE id=NEW.authorization_id;
 IF auth.source_read_scope IS NULL THEN RETURN NEW; END IF;
 IF auth.audience='knowledge' THEN
  IF NEW.effects=ARRAY['read']::text[] AND EXISTS (
    SELECT 1 FROM jsonb_array_elements(auth.source_read_scope->'knowledge_batch'->'entries') d
    WHERE d->>'engine_id'=NEW.engine_id::text
  ) THEN RETURN NEW; END IF;
  RAISE EXCEPTION 'unexpected Knowledge source or effect' USING ERRCODE='23514';
 END IF;
 IF auth.source_read_scope ? 'object_source' THEN
  scope_engine := (auth.source_read_scope->'object_source'->'binding'->'native_target'->>'engine_id')::bigint;
  IF (NEW.engine_id=scope_engine AND NEW.effects=ARRAY['read']::text[])
   OR (NEW.engine_id=(auth.source_read_scope->>'target_engine_id')::bigint AND NEW.effects=ARRAY['write']::text[]) THEN RETURN NEW; END IF;
  RAISE EXCEPTION 'object source scope cannot grant other engines or effects' USING ERRCODE='23514';
 END IF;
 IF auth.audience='transfer' THEN
  scope_engine := (auth.source_read_scope->'filegdb_source'->'binding'->'native_target'->>'engine_id')::bigint;
 ELSE
  scope_engine := system.manager_source_engine_id(auth.source_read_scope);
 END IF;
 IF NEW.effects IS DISTINCT FROM ARRAY['read']::text[] OR NEW.engine_id IS DISTINCT FROM scope_engine THEN
  RAISE EXCEPTION 'source scope cannot grant other engines or effects' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$;
COMMIT;
