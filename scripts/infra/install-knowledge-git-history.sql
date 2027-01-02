-- Optional read projection, once after install-knowledge-git-sync.sql.
BEGIN;
SET LOCAL search_path=pg_catalog,pg_temp;
GRANT SELECT(execution_time_ms) ON common.task_executions TO addp_git_sync_owner;
CREATE FUNCTION knowledge.git_sync_history(bigint,bigint,bigint,bigint,uuid)
 RETURNS TABLE(execution_id text,trigger_type text,status text,result text,started_at timestamptz,duration_ms bigint)
 LANGUAGE sql STABLE STRICT SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 SELECT t.execution_id::text,t.trigger_type::text,t.status::text,
        CASE WHEN t.metadata->>'result' IN ('published','unchanged','failed') THEN t.metadata->>'result' END,
        t.started_at,t.execution_time_ms::bigint
 FROM knowledge.knowledge_git_publication p
 JOIN knowledge.pdf_generation g USING(tenant,library,engine,item,git_link,source_format)
 JOIN common.task_executions t ON t.tenant_id=p.tenant AND t.source_task_id=p.revision::text
 WHERE p.tenant=$1 AND p.library=$2 AND p.engine=$3 AND p.item=$4 AND p.revision=$5
   AND p.stopped_at IS NULL AND g.state='active'
   AND t.module='knowledge' AND t.source='knowledge' AND t.task_type='knowledge_git_sync'
   AND t.execution_config @> jsonb_build_object('revision',p.revision,'git_link',p.git_link,
      'tenant_id',p.tenant,'library_id',p.library,'engine_id',p.engine,'item_id',p.item)
 ORDER BY t.started_at DESC NULLS LAST,t.execution_id DESC LIMIT 20
$$;
ALTER FUNCTION knowledge.git_sync_history(bigint,bigint,bigint,bigint,uuid) OWNER TO addp_git_sync_owner;
REVOKE ALL ON FUNCTION knowledge.git_sync_history(bigint,bigint,bigint,bigint,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION knowledge.git_sync_history(bigint,bigint,bigint,bigint,uuid) TO addp_knowledge;
COMMIT;
