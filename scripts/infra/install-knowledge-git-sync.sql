-- Optional, once per platform database, after install-knowledge-execution-scope.sql.
-- Neither runtime gets access to the other owner's tables or to the execution table.
BEGIN;
SET LOCAL search_path=pg_catalog,pg_temp;
DO $$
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
   THEN RAISE EXCEPTION 'expected isolated runtime role %',login; END IF;
 END LOOP;
 IF has_schema_privilege('addp_knowledge','system','USAGE')
    OR has_schema_privilege('addp_system_runtime','knowledge','USAGE')
    OR NOT EXISTS (SELECT FROM pg_trigger WHERE tgrelid='common.task_executions'::regclass
        AND tgfoid='knowledge.guard_execution_transition()'::regprocedure AND tgenabled IN ('O','A'))
 THEN RAISE EXCEPTION 'install Knowledge execution isolation first'; END IF;
END $$;

CREATE ROLE addp_git_sync_owner NOLOGIN NOINHERIT;
GRANT USAGE ON SCHEMA common,knowledge,system TO addp_git_sync_owner;
GRANT USAGE ON SEQUENCE common.task_executions_id_seq TO addp_git_sync_owner;
-- Row locks require UPDATE on at least one column. This role has no members.
GRANT SELECT(id,tenant_id,connection_version,engine_type,deleted_at,lifecycle_state),UPDATE(id)
 ON system.engines TO addp_git_sync_owner;
GRANT SELECT(revision,tenant_id,library_id,engine_id,item_id,connection_version,item_fingerprint,
 initial_generation,source_format,revoked_at,expires_at),UPDATE(revision)
 ON system.knowledge_git_sources TO addp_git_sync_owner;
GRANT SELECT,UPDATE(stopped_at) ON knowledge.knowledge_git_publication TO addp_git_sync_owner;
GRANT SELECT(tenant,library,engine,item,generation,git_link,git_blob,git_predecessor,source_format,state),
 UPDATE(state,failure_code,writer_open) ON knowledge.pdf_generation TO addp_git_sync_owner;
GRANT SELECT(generation,operation) ON knowledge.knowledge_index_delivery TO addp_git_sync_owner;
GRANT SELECT(tenant_id,execution_id,module,source,task_type,source_task_id,execution_boundary,trigger_type,
 max_attempts,execution_config,metadata,status,started_at,attempt,lease_owner,lease_token,lease_expires_at),
 INSERT(tenant_id,execution_id,module,source,task_type,source_task_id,execution_boundary,trigger_type,
 max_attempts,execution_config,metadata,status,created_at,updated_at),
 UPDATE(status,started_at,attempt,lease_owner,lease_token,lease_expires_at,completed_at,execution_time_ms,
 metadata,updated_at,progress) ON common.task_executions TO addp_git_sync_owner;

-- Private helper. Bind the immutable publication, live association and approval.
CREATE FUNCTION knowledge.git_sync_scope(rev uuid) RETURNS jsonb
 LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
DECLARE scope jsonb; expiry timestamptz;
BEGIN
 SELECT jsonb_build_object('revision',p.revision,'tenant_id',p.tenant,'library_id',p.library,
    'engine_id',p.engine,'item_id',p.item,'initial_generation',p.initial_generation,
    'item_fingerprint',p.item_fingerprint,'source_format',p.source_format,'git_link',p.git_link,
    'generation',g.generation,'git_blob',g.git_blob,'connection_version',s.connection_version),
    s.expires_at INTO scope,expiry
 FROM knowledge.knowledge_git_publication p
 JOIN knowledge.pdf_generation g USING(tenant,library,engine,item,git_link,source_format)
 JOIN system.engines e ON e.id=p.engine AND e.tenant_id=p.tenant
 JOIN system.knowledge_git_sources s ON s.revision=p.revision AND s.tenant_id=p.tenant
    AND s.library_id=p.library AND s.engine_id=p.engine AND s.item_id=p.item
    AND s.initial_generation=p.initial_generation AND s.item_fingerprint=p.item_fingerprint
    AND s.source_format=p.source_format AND s.connection_version=e.connection_version
 WHERE p.revision=rev AND p.stopped_at IS NULL AND g.state='active' AND g.git_blob IS NOT NULL
   AND e.engine_type='git' AND e.deleted_at IS NULL AND e.lifecycle_state='active' AND s.revoked_at IS NULL
 FOR SHARE OF p,g,e,s;
 IF expiry<=clock_timestamp() THEN RETURN NULL; END IF;
 RETURN scope;
END $$;

CREATE FUNCTION knowledge.claim_git_sync(rev uuid, worker uuid, cause text) RETURNS jsonb
 LANGUAGE plpgsql SECURITY DEFINER STRICT SET search_path=pg_catalog,pg_temp AS $$
DECLARE scope jsonb; job uuid:=gen_random_uuid(); token uuid:=gen_random_uuid(); stamp timestamptz;
BEGIN
 IF cause NOT IN ('scheduled','event') THEN RETURN NULL; END IF;
 PERFORM 1 FROM knowledge.knowledge_git_publication WHERE revision=rev FOR UPDATE SKIP LOCKED;
 IF NOT FOUND THEN RETURN NULL; END IF;
 IF EXISTS (SELECT FROM common.task_executions WHERE module='knowledge' AND source='knowledge'
     AND task_type='knowledge_git_sync' AND source_task_id=rev::text AND status IN ('running','pending'))
 THEN RETURN NULL; END IF;
 scope:=knowledge.git_sync_scope(rev);
 IF scope IS NULL THEN RETURN NULL; END IF;
 stamp:=clock_timestamp();
 INSERT INTO common.task_executions(tenant_id,execution_id,module,source,task_type,source_task_id,
    execution_boundary,trigger_type,max_attempts,execution_config,metadata,status,created_at,updated_at)
 VALUES ((scope->>'tenant_id')::bigint,job::text,'knowledge','knowledge','knowledge_git_sync',rev::text,
    'bounded',cause,1,scope,'{}','pending',stamp,stamp);
 UPDATE common.task_executions SET status='running',attempt=1,started_at=stamp,lease_owner=worker::text,
    lease_token=token,lease_expires_at=stamp+interval '60 seconds' WHERE execution_id=job::text;
 RETURN scope || jsonb_build_object('execution_id',job,'lease_token',token);
END $$;

-- A timed-out writer may still have an outstanding search request. Preserve its
-- durable delivery barrier even if the publication has since been withdrawn.
CREATE FUNCTION knowledge.expire_git_sync() RETURNS void
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE expired record; submitted boolean;
BEGIN
 FOR expired IN
    UPDATE common.task_executions SET status='timeout',completed_at=clock_timestamp(),updated_at=clock_timestamp(),
       execution_time_ms=extract(epoch FROM clock_timestamp()-started_at)*1000,
       lease_owner=NULL,lease_token=NULL,lease_expires_at=NULL
    WHERE module='knowledge' AND source='knowledge' AND task_type='knowledge_git_sync'
       AND status='running' AND lease_expires_at<=clock_timestamp()
    RETURNING execution_id,execution_config
 LOOP
    -- Delivery.reserve locks the generation before recording a write. Take
    -- that same lock, then use a new snapshot to see a just-committed receipt.
    PERFORM 1 FROM knowledge.pdf_generation g WHERE g.generation=expired.execution_id::uuid
      AND g.state='building' AND g.git_predecessor=(expired.execution_config->>'generation')::uuid
      AND g.git_link=(expired.execution_config->>'git_link')::uuid FOR UPDATE;
    IF FOUND THEN
       SELECT EXISTS(SELECT FROM knowledge.knowledge_index_delivery d
          WHERE d.generation=expired.execution_id::uuid AND d.operation='write') INTO submitted;
       UPDATE knowledge.pdf_generation SET state='failed',writer_open=submitted,
          failure_code=CASE WHEN submitted THEN 'index_write_unknown' ELSE 'publication_failed' END
       WHERE generation=expired.execution_id::uuid;
    END IF;
 END LOOP;
END $$;

-- Only System can issue the per-execution reference. It is not a bearer
-- credential. All subsequent operations require the same service and lease.
CREATE FUNCTION system.knowledge_git_access(tenant bigint, principal bigint, job uuid, token uuid,
    ticket uuid, op text, blob text) RETURNS jsonb
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE run record; scope jsonb; facts jsonb;
BEGIN
 SELECT execution_config,metadata,lease_expires_at,started_at INTO run FROM common.task_executions
 WHERE tenant_id=tenant AND execution_id=job::text AND module='knowledge' AND source='knowledge'
   AND task_type='knowledge_git_sync' AND status='running' AND attempt=1 AND lease_token=token
   AND source_task_id=execution_config->>'revision' FOR UPDATE;
 IF NOT FOUND OR principal IS NULL OR principal<=0 THEN RETURN NULL; END IF;
 scope:=knowledge.git_sync_scope((run.execution_config->>'revision')::uuid);
 IF scope IS DISTINCT FROM run.execution_config OR scope IS NULL OR run.lease_expires_at IS NULL
    OR run.lease_expires_at<=clock_timestamp()
    OR run.started_at+interval '15 minutes'<=clock_timestamp() THEN RETURN NULL; END IF;
 facts:=run.metadata;
 IF op='issue' AND ticket IS NULL AND facts='{}'::jsonb THEN
    facts:=jsonb_build_object('authorization_id',gen_random_uuid(),'principal',principal,
                              'expires_at',run.started_at+interval '15 minutes');
 ELSIF ticket IS NULL OR facts->>'authorization_id' IS DISTINCT FROM ticket::text
    OR facts->>'principal' IS DISTINCT FROM principal::text THEN RETURN NULL;
 ELSIF op='snapshot' AND blob ~ '^[a-f0-9]{40}([a-f0-9]{24})?$' AND NOT facts ? 'blob' THEN
    facts:=facts || jsonb_build_object('blob',blob);
 ELSIF op IS DISTINCT FROM 'check' THEN RETURN NULL;
 END IF;
 IF facts<>run.metadata THEN
   UPDATE common.task_executions SET metadata=facts,updated_at=clock_timestamp() WHERE execution_id=job::text;
 END IF;
 RETURN scope || facts;
END $$;

CREATE FUNCTION knowledge.step_git_sync(job uuid, token uuid, op text) RETURNS boolean
 LANGUAGE plpgsql SECURITY DEFINER STRICT SET search_path=pg_catalog,pg_temp AS $$
DECLARE run record; scope jsonb; stamp timestamptz; deadline timestamptz;
BEGIN
 SELECT execution_config,metadata,lease_expires_at,started_at INTO run FROM common.task_executions
 WHERE execution_id=job::text AND module='knowledge' AND source='knowledge' AND task_type='knowledge_git_sync'
    AND status='running' AND attempt=1 AND lease_token=token FOR UPDATE;
 IF NOT FOUND OR op NOT IN ('reserve','renew','failed','unchanged','published') THEN RETURN false; END IF;
 deadline:=run.started_at+interval '15 minutes';
 IF op<>'failed' THEN
   scope:=knowledge.git_sync_scope((run.execution_config->>'revision')::uuid);
   IF scope IS NULL OR NOT run.metadata ? 'authorization_id' THEN RETURN false; END IF;
   IF op='published' THEN
     IF scope IS DISTINCT FROM (run.execution_config || jsonb_build_object(
          'generation',job,'git_blob',run.metadata->>'blob')) THEN RETURN false; END IF;
   ELSIF scope IS DISTINCT FROM run.execution_config THEN RETURN false;
   END IF;
 END IF;
 stamp:=clock_timestamp();
 IF run.lease_expires_at IS NULL OR run.lease_expires_at<=stamp OR deadline<=stamp THEN RETURN false; END IF;
 IF op='reserve' THEN
   RETURN run.metadata ? 'blob';
 ELSIF op='renew' THEN
   UPDATE common.task_executions SET lease_expires_at=least(stamp+interval '60 seconds',deadline),
      updated_at=stamp WHERE execution_id=job::text;
 ELSE
   UPDATE common.task_executions SET status=CASE WHEN op='failed' THEN 'failed' ELSE 'success' END,
     progress=CASE WHEN op='failed' THEN 0 ELSE 100 END,completed_at=stamp,updated_at=stamp,
     execution_time_ms=extract(epoch FROM stamp-started_at)*1000,metadata=metadata||jsonb_build_object('result',op),
     lease_owner=NULL,lease_token=NULL,lease_expires_at=NULL WHERE execution_id=job::text;
 END IF;
 RETURN true;
END $$;

DO $$
DECLARE routine regprocedure;
BEGIN
 FOREACH routine IN ARRAY ARRAY['knowledge.git_sync_scope(uuid)'::regprocedure,
   'knowledge.claim_git_sync(uuid,uuid,text)'::regprocedure,'knowledge.expire_git_sync()'::regprocedure,
   'knowledge.step_git_sync(uuid,uuid,text)'::regprocedure,
   'system.knowledge_git_access(bigint,bigint,uuid,uuid,uuid,text,text)'::regprocedure] LOOP
   EXECUTE format('ALTER FUNCTION %s OWNER TO addp_git_sync_owner',routine);
   EXECUTE format('REVOKE ALL ON FUNCTION %s FROM PUBLIC',routine);
 END LOOP;
END $$;
GRANT EXECUTE ON FUNCTION knowledge.claim_git_sync,knowledge.expire_git_sync,knowledge.step_git_sync TO addp_knowledge;
GRANT EXECUTE ON FUNCTION system.knowledge_git_access TO addp_system_runtime;
COMMIT;
