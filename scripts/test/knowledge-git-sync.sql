-- Disposable platform only. Use the actual isolated service roles and schema.
BEGIN;
INSERT INTO system.engines(id,tenant_id,name,engine_type,connection_info,identity_key)
 VALUES (710049,71,'Git fixture','git','{}','{"repo":"fixture"}');
INSERT INTO knowledge.library(tenant,name,owner_membership)
 VALUES (71,'Git fixture',12);
INSERT INTO knowledge.pdf_generation(tenant,library,engine,item,generation,digest,source_format,state,profile,git_blob,git_link)
 SELECT 71,id,710049,9,gen_random_uuid(),'test','markdown','active','',repeat('a',40),gen_random_uuid()
 FROM knowledge.library WHERE tenant=71 AND name='Git fixture';
INSERT INTO knowledge.knowledge_git_publication(revision,tenant,library,engine,item,git_link,initial_generation,
 source_format,item_fingerprint,configured_by,configured_membership)
 SELECT '10000000-0000-4000-8000-000000000001',tenant,library,engine,item,git_link,generation,
 source_format,repeat('a',64),12,13 FROM knowledge.pdf_generation WHERE engine=710049;
INSERT INTO system.knowledge_git_sources(revision,tenant_id,library_id,engine_id,item_id,initial_generation,
 source_format,item_fingerprint,connection_version,boundary_hash,issuer_id,issuer_membership_id,issued_at,reason)
 SELECT revision,tenant,library,engine,item,initial_generation,source_format,item_fingerprint,
 1,repeat('b',64),101,102,clock_timestamp(),'isolated fixture' FROM knowledge.knowledge_git_publication WHERE engine=710049;
SET LOCAL ROLE addp_knowledge;
DO $$
DECLARE rev uuid:='10000000-0000-4000-8000-000000000001'; run jsonb; job uuid; token uuid;
BEGIN
 run:=knowledge.claim_git_sync(rev,gen_random_uuid(),'event');
 IF run IS NULL OR knowledge.claim_git_sync(rev,gen_random_uuid(),'scheduled') IS NOT NULL
 THEN RAISE EXCEPTION 'claim isolation failed'; END IF;
 job:=(run->>'execution_id')::uuid; token:=(run->>'lease_token')::uuid;
 IF NOT EXISTS(SELECT FROM knowledge.git_sync_history(71,(run->>'library_id')::bigint,710049,9,rev)
      WHERE execution_id=job::text AND status='running' AND trigger_type='event'
       AND result IS NULL AND duration_ms IS NULL)
 OR EXISTS(SELECT FROM knowledge.git_sync_history(72,(run->>'library_id')::bigint,710049,9,rev))
 OR has_table_privilege('addp_knowledge','common.task_executions','SELECT')
 THEN RAISE EXCEPTION 'Git execution history escaped its scope'; END IF;
 IF knowledge.step_git_sync(job,token,'published') OR knowledge.step_git_sync(job,gen_random_uuid(),'failed')
 THEN RAISE EXCEPTION 'invalid fence accepted'; END IF;
 BEGIN
   PERFORM knowledge.git_sync_scope(rev);
   RAISE EXCEPTION 'private scope exposed';
 EXCEPTION WHEN insufficient_privilege THEN NULL; END;
 PERFORM set_config('probe.job',job::text,true),set_config('probe.token',token::text,true);
END $$;
RESET ROLE;
DO $$
BEGIN
 IF has_function_privilege('addp_system_runtime','knowledge.git_sync_history(bigint,bigint,bigint,bigint,uuid)','EXECUTE')
 THEN RAISE EXCEPTION 'System must not read Knowledge execution history'; END IF;
END $$;
SET LOCAL ROLE addp_system_runtime;
DO $$
DECLARE job uuid:=current_setting('probe.job'); token uuid:=current_setting('probe.token'); ticket uuid;
BEGIN
 IF system.knowledge_git_access(72,33,job,token,NULL,'issue','') IS NOT NULL
 THEN RAISE EXCEPTION 'wrong tenant'; END IF;
 ticket:=(system.knowledge_git_access(71,33,job,token,NULL,'issue','')->>'authorization_id')::uuid;
 IF ticket IS NULL OR system.knowledge_git_access(71,33,job,token,NULL,'issue','') IS NOT NULL
 OR system.knowledge_git_access(71,34,job,token,ticket,'check','') IS NOT NULL
 OR system.knowledge_git_access(71,33,job,gen_random_uuid(),ticket,'check','') IS NOT NULL
 OR system.knowledge_git_access(71,33,job,token,ticket,'snapshot',repeat('b',40)) IS NULL
 OR system.knowledge_git_access(71,33,job,token,ticket,'snapshot',repeat('c',40)) IS NOT NULL
 THEN RAISE EXCEPTION 'ticket isolation failed'; END IF;
END $$;
SET LOCAL ROLE addp_knowledge;
SELECT knowledge.expire_git_sync();
DO $$
BEGIN
 IF NOT knowledge.step_git_sync(current_setting('probe.job')::uuid,current_setting('probe.token')::uuid,'reserve')
 OR NOT knowledge.step_git_sync(current_setting('probe.job')::uuid,current_setting('probe.token')::uuid,'renew')
 THEN RAISE EXCEPTION 'valid lease denied'; END IF;
END $$;
RESET ROLE;
UPDATE system.knowledge_git_sources SET revoked_at=clock_timestamp(),revoked_by=101,revoke_reason='test'
 WHERE engine_id=710049;
SET LOCAL ROLE addp_knowledge;
DO $$
DECLARE job uuid:=current_setting('probe.job'); token uuid:=current_setting('probe.token');
BEGIN
 IF knowledge.step_git_sync(job,token,'renew') OR knowledge.step_git_sync(job,token,'unchanged')
 OR NOT knowledge.step_git_sync(job,token,'failed') OR knowledge.step_git_sync(job,token,'failed')
 OR knowledge.claim_git_sync('10000000-0000-4000-8000-000000000001',gen_random_uuid(),'scheduled') IS NOT NULL
 THEN RAISE EXCEPTION 'revocation failed'; END IF;
END $$;
ROLLBACK;
