-- Only the disposable platform installer creates these roles. Seed a sibling
-- with the deployer and exercise the installed policies under each runtime.
BEGIN;
INSERT INTO knowledge.library(tenant,name,owner_membership) VALUES (71,'probe',12);
INSERT INTO knowledge.knowledge_batch(batch,tenant,library,state,plan,item_states)
 VALUES ('10000000-0000-4000-8000-000000000001',71,1,'planned','{}','{}');
INSERT INTO common.task_executions(tenant_id,execution_id,module,source,task_type,trigger_type,status,created_at,updated_at)
 VALUES (71,'scope-peer','transfer','transfer','sync','manual','pending',now(),now());

SET LOCAL ROLE addp_knowledge;
INSERT INTO common.knowledge_task_executions
 (tenant_id,execution_id,module,source,task_type,source_task_id,trigger_type,execution_boundary,
  max_attempts,actor_principal_id,actor_tenant_membership_id,issued_authorization_version,
  triggered_by,execution_config,metadata,status,created_at,updated_at)
 VALUES (71,'10000000-0000-4000-8000-000000000002','knowledge','knowledge','knowledge_batch_index',
 '10000000-0000-4000-8000-000000000001','manual','bounded',1,11,12,13,11,
 '{"version":1,"library_id":1,"batch_id":"10000000-0000-4000-8000-000000000001","entries":[{"item_id":1}]}',
 '{"knowledge_reservations":{}}','pending',now(),now());
DO $test$
BEGIN
 IF EXISTS (SELECT FROM common.knowledge_task_executions WHERE execution_id='scope-peer')
   OR has_any_column_privilege(current_user,'common.task_executions','SELECT,INSERT,UPDATE')
   OR has_column_privilege(current_user,'common.knowledge_task_executions','execution_config','UPDATE')
   OR has_column_privilege(current_user,'common.knowledge_task_executions','actor_principal_id','UPDATE')
   OR has_table_privilege(current_user,'common.knowledge_task_executions','DELETE')
 THEN RAISE EXCEPTION 'Knowledge scope leak'; END IF;
 UPDATE common.knowledge_task_executions SET updated_at=now() WHERE execution_id='scope-peer';
 IF FOUND THEN RAISE EXCEPTION 'peer changed'; END IF;
 BEGIN
   UPDATE common.knowledge_task_executions SET status='success' WHERE tenant_id=71;
   RAISE EXCEPTION 'forged terminal state';
 EXCEPTION WHEN check_violation THEN NULL; END;
 BEGIN
   UPDATE common.knowledge_task_executions SET execution_authorization_id=1,
     authorization_expires_at=now()+interval '1 hour' WHERE tenant_id=71;
   RAISE EXCEPTION 'forged authorization';
 EXCEPTION WHEN check_violation THEN NULL; END;
END
$test$;
SET LOCAL ROLE addp_system_runtime;
DO $test$
DECLARE key text := '10000000-0000-4000-8000-000000000002';
BEGIN
 IF NOT EXISTS (SELECT FROM system.knowledge_execution_facts(key,71,11,12,13,true,0,NULL,NULL,NULL))
    OR EXISTS (SELECT FROM system.knowledge_execution_facts(key,72,11,12,13,true,0,NULL,NULL,NULL))
    OR EXISTS (SELECT FROM system.knowledge_execution_facts(key,71,11,99,13,true,0,NULL,NULL,NULL))
    OR EXISTS (SELECT FROM system.knowledge_execution_facts(key,71,11,12,14,true,0,NULL,NULL,NULL))
    OR EXISTS (SELECT FROM system.knowledge_execution_facts(key,71,11,12,13,false,1,NULL,NULL,NULL))
    OR has_any_column_privilege(current_user,'common.task_executions','SELECT,INSERT,UPDATE')
    OR has_any_column_privilege(current_user,'common.knowledge_task_executions','SELECT,INSERT,UPDATE')
 THEN RAISE EXCEPTION 'unexpected System execution visibility'; END IF;
END
$test$;
ROLLBACK;
