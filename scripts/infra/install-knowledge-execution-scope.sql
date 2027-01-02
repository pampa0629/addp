-- One-time DBA cutover after System 379, Common execution 016 and Knowledge
-- installation in the same database. Never run during backend/worker startup.
BEGIN;
SET LOCAL search_path=pg_catalog,pg_temp;
DO $check$
DECLARE login name;
BEGIN
 FOREACH login IN ARRAY ARRAY['addp_system_runtime','addp_knowledge'] LOOP
   IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname=login AND rolcanlogin
        AND NOT (rolsuper OR rolcreaterole OR rolbypassrls OR rolreplication))
     OR EXISTS (SELECT FROM pg_auth_members WHERE member=login::regrole OR roleid=login::regrole)
     OR has_database_privilege(login,current_database(),'CREATE')
     OR has_schema_privilege(login,'common','CREATE')
     OR has_schema_privilege(login,'system','CREATE')
     OR has_schema_privilege(login,'knowledge','CREATE')
     OR has_any_column_privilege(login,'common.task_executions','SELECT,INSERT,UPDATE,REFERENCES')
     OR has_table_privilege(login,'common.task_executions','DELETE,TRUNCATE,TRIGGER')
     OR has_any_column_privilege(login,'common.knowledge_task_executions','SELECT,INSERT,UPDATE,REFERENCES')
     OR has_table_privilege(login,'common.knowledge_task_executions','DELETE,TRUNCATE,TRIGGER')
   THEN RAISE EXCEPTION 'expected isolated runtime role %',login; END IF;
 END LOOP;
 IF has_schema_privilege('addp_knowledge','system','USAGE')
    OR has_schema_privilege('addp_system_runtime','knowledge','USAGE')
    OR NOT EXISTS (SELECT FROM pg_trigger WHERE tgrelid='system.execution_authorizations'::regclass
        AND tgfoid='system.validate_knowledge_batch_source()'::regprocedure
        AND tgname='trg_knowledge_batch_source' AND tgenabled IN ('O','A'))
 THEN RAISE EXCEPTION 'unexpected private schema or issuance guard'; END IF;
END
$check$;

-- FOR SHARE needs UPDATE on a column. Neither login gets the role or the base table.
CREATE ROLE addp_knowledge_fact_owner NOLOGIN NOINHERIT;
GRANT USAGE ON SCHEMA common TO addp_knowledge_fact_owner;
GRANT SELECT(execution_config,source_task_id,execution_id,tenant_id,module,source,task_type,
 execution_boundary,trigger_type,parent_execution_id,retry_of_execution_id,actor_principal_id,
 actor_tenant_membership_id,issued_authorization_version,triggered_by,max_attempts,status,
 attempt,execution_authorization_id,authorization_expires_at,lease_token,lease_owner,lease_expires_at),
 UPDATE(updated_at) ON common.task_executions TO addp_knowledge_fact_owner;
ALTER FUNCTION system.knowledge_execution_facts OWNER TO addp_knowledge_fact_owner;
ALTER FUNCTION system.knowledge_execution_facts SECURITY DEFINER;
REVOKE ALL ON FUNCTION system.knowledge_execution_facts FROM PUBLIC;
GRANT EXECUTE ON FUNCTION system.knowledge_execution_facts TO addp_system_runtime;

-- The runtime cannot supply a synthetic reference, extend its deadline or
-- reuse another batch's sealed scope. No callable System API for Knowledge.
CREATE ROLE addp_knowledge_binding_owner NOLOGIN NOINHERIT;
GRANT USAGE ON SCHEMA system TO addp_knowledge_binding_owner;
GRANT SELECT(id,audience,execution_id,tenant_id,actor_principal_id,tenant_membership_id,
 issued_authorization_version,expires_at,source_read_scope,sealed_at,revoked_at)
 ON system.execution_authorizations TO addp_knowledge_binding_owner;
CREATE FUNCTION system.guard_knowledge_binding() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $bind$
BEGIN
 IF NOT EXISTS (SELECT FROM system.execution_authorizations a
     WHERE a.id=NEW.execution_authorization_id AND a.audience='knowledge'
       AND a.execution_id::text=NEW.execution_id AND a.tenant_id=NEW.tenant_id
       AND a.actor_principal_id=NEW.actor_principal_id AND a.tenant_membership_id=NEW.actor_tenant_membership_id
       AND a.issued_authorization_version=NEW.issued_authorization_version
       AND a.expires_at=NEW.authorization_expires_at AND a.expires_at>clock_timestamp()
       AND a.source_read_scope->'knowledge_batch'=NEW.execution_config
       AND a.sealed_at IS NOT NULL AND a.revoked_at IS NULL)
 THEN RAISE EXCEPTION 'invalid Knowledge authorization' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END
$bind$;
ALTER FUNCTION system.guard_knowledge_binding() OWNER TO addp_knowledge_binding_owner;
REVOKE ALL ON FUNCTION system.guard_knowledge_binding() FROM PUBLIC;
CREATE TRIGGER knowledge_execution_binding BEFORE UPDATE ON common.task_executions
 FOR EACH ROW WHEN (current_user='addp_knowledge' AND
   (NEW.execution_authorization_id IS DISTINCT FROM OLD.execution_authorization_id
    OR (NEW.status='running' AND (NEW.lease_expires_at IS DISTINCT FROM OLD.lease_expires_at
       OR NEW.metadata IS DISTINCT FROM OLD.metadata))))
 EXECUTE FUNCTION system.guard_knowledge_binding();

-- Invoker checks private outcome and checkpoint facts on the same connection.
-- Only the explicit transition columns below are writable through the view.
CREATE FUNCTION knowledge.guard_execution_transition() RETURNS trigger
 LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog,pg_temp AS $transition$
DECLARE
 batch_state text;
 canceled boolean;
 unsettled boolean;
 slots jsonb;
 prior jsonb;
BEGIN
 SELECT b.state,b.cancel_requested,b.unknown_remote_writes INTO batch_state,canceled,unsettled
 FROM knowledge.knowledge_batch b WHERE b.tenant=NEW.tenant_id AND b.batch::text=NEW.source_task_id
   AND b.library::text=NEW.execution_config->>'library_id' FOR SHARE;
 IF NOT FOUND THEN RAISE EXCEPTION 'missing Knowledge batch' USING ERRCODE='23514'; END IF;
 IF TG_OP='INSERT' THEN
   IF NEW.status='pending' AND batch_state='planned' AND NOT canceled AND NOT unsettled
      AND NEW.metadata='{"knowledge_reservations":{}}'::jsonb
      AND NEW.execution_config->>'version'='1'
      AND jsonb_array_length(NEW.execution_config->'entries') BETWEEN 1 AND 100
   THEN RETURN NEW; END IF;
 ELSIF OLD.status='pending' AND OLD.attempt=0 AND NEW.attempt=0
     AND NEW.started_at IS NULL AND NEW.execution_time_ms IS NULL
     AND num_nonnulls(NEW.lease_owner,NEW.lease_token,NEW.lease_expires_at)=0
     AND NEW.metadata=OLD.metadata AND NEW.error_details IS NULL THEN
   IF NEW.status='pending' AND NEW.completed_at IS NULL AND batch_state='planned'
      AND NOT canceled AND NOT unsettled AND OLD.execution_authorization_id IS NULL
      AND NEW.execution_authorization_id IS NOT NULL THEN RETURN NEW; END IF;
   IF NEW.status='cancelled' AND NEW.completed_at IS NOT NULL AND batch_state='canceled'
      AND canceled AND NOT unsettled AND NEW.execution_authorization_id IS NOT DISTINCT FROM OLD.execution_authorization_id
      AND NEW.authorization_expires_at IS NOT DISTINCT FROM OLD.authorization_expires_at THEN RETURN NEW; END IF;
 ELSIF NEW.attempt=1 AND NEW.execution_authorization_id=OLD.execution_authorization_id
     AND NEW.authorization_expires_at=OLD.authorization_expires_at THEN
   IF NEW.status='running' AND NEW.completed_at IS NULL AND NEW.execution_time_ms IS NULL
      AND NEW.started_at IS NOT NULL AND NEW.error_details IS NULL AND NEW.lease_token IS NOT NULL
      AND length(trim(NEW.lease_owner))>0 AND NEW.lease_expires_at>clock_timestamp()
      AND (NEW.authorization_expires_at>clock_timestamp()
           -- Interrupt may fence a failed private write after authorization
           -- expires. A timestamp-only lease fence cannot renew or reserve.
           OR (OLD.status='running' AND NEW.lease_expires_at=OLD.lease_expires_at AND NEW.metadata=OLD.metadata)) THEN
     IF OLD.status='pending' AND OLD.attempt=0 AND batch_state='running' AND NOT canceled
        AND NOT unsettled AND NEW.metadata=OLD.metadata THEN RETURN NEW; END IF;
     IF OLD.status='running' AND OLD.lease_expires_at>clock_timestamp()
        AND NEW.lease_owner=OLD.lease_owner AND NEW.lease_token=OLD.lease_token
        AND NEW.started_at=OLD.started_at THEN
       IF NEW.metadata=OLD.metadata AND (NEW.lease_expires_at=OLD.lease_expires_at
          OR (batch_state='running' AND NOT canceled AND NOT unsettled)) THEN RETURN NEW; END IF;
       slots := NEW.metadata->'knowledge_reservations';
       prior := OLD.metadata->'knowledge_reservations';
       IF batch_state='running' AND NOT canceled AND NOT unsettled
          AND NEW.lease_expires_at=OLD.lease_expires_at
          AND NEW.metadata=jsonb_build_object('knowledge_reservations',slots)
          AND jsonb_typeof(slots)='object' AND slots @> prior
          AND (SELECT count(*) FROM jsonb_object_keys(slots))=(SELECT count(*)+1 FROM jsonb_object_keys(prior))
          AND EXISTS (SELECT FROM jsonb_each(slots) s
            JOIN knowledge.pdf_generation g ON g.generation::text=s.key
            JOIN jsonb_to_recordset(NEW.execution_config->'entries')
               d(engine_id bigint,item_id bigint,source_digest text,format text)
               ON (g.engine,g.item,g.digest,g.source_format)=(d.engine_id,d.item_id,d.source_digest,d.format)
            WHERE NOT prior ? s.key AND s.value='true'::jsonb AND g.state='building' AND g.writer_open
              AND g.tenant=NEW.tenant_id AND g.library::text=NEW.execution_config->>'library_id')
       THEN RETURN NEW; END IF;
     END IF;
   ELSIF OLD.status='running' AND NEW.started_at=OLD.started_at AND NEW.metadata=OLD.metadata
      AND NEW.completed_at IS NOT NULL AND NEW.execution_time_ms>=0
      AND num_nonnulls(NEW.lease_owner,NEW.lease_token,NEW.lease_expires_at)=0 THEN
     IF OLD.lease_expires_at<=clock_timestamp() AND NEW.status='failed'
        AND NEW.error_details='{"code":"knowledge_batch_lease_expired"}'::jsonb THEN RETURN NEW; END IF;
     IF OLD.lease_expires_at>clock_timestamp() AND NOT unsettled AND NEW.error_details IS NULL
        AND ((NEW.status='cancelled' AND canceled AND batch_state='canceled')
          OR (NEW.status='success' AND batch_state='succeeded')
          OR (NEW.status='failed' AND batch_state IN ('failed','partial_failed'))) THEN RETURN NEW; END IF;
   END IF;
 END IF;
 RAISE EXCEPTION 'invalid Knowledge execution transition' USING ERRCODE='23514';
END
$transition$;
REVOKE ALL ON FUNCTION knowledge.guard_execution_transition FROM PUBLIC;
CREATE TRIGGER knowledge_execution_transition BEFORE INSERT OR UPDATE ON common.task_executions
 FOR EACH ROW WHEN (current_user='addp_knowledge') EXECUTE FUNCTION knowledge.guard_execution_transition();

GRANT USAGE ON SCHEMA common TO addp_knowledge;
GRANT USAGE ON SEQUENCE common.task_executions_id_seq TO addp_knowledge;
GRANT SELECT,
 INSERT(tenant_id,execution_id,module,source,task_type,source_task_id,trigger_type,execution_boundary,
        max_attempts,actor_principal_id,actor_tenant_membership_id,issued_authorization_version,
        triggered_by,execution_config,metadata,status,created_at,updated_at),
 UPDATE(execution_authorization_id,authorization_expires_at,updated_at,status,started_at,attempt,
        lease_owner,lease_token,lease_expires_at,completed_at,execution_time_ms,metadata,error_details)
 ON common.knowledge_task_executions TO addp_knowledge;
COMMIT;
