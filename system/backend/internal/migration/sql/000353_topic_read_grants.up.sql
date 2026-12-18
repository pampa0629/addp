BEGIN;

CREATE FUNCTION system.valid_topic_path(path jsonb, engine bigint)
RETURNS boolean LANGUAGE sql IMMUTABLE STRICT SET search_path=pg_catalog AS $$
 SELECT engine>0 AND jsonb_typeof(path->'segments'->1->'name')='string' AND path=jsonb_build_object('version','catalog.path/v1','engine_id',engine,
  'segments',jsonb_build_array(jsonb_build_object('term','service','kind','service','name',''),
   jsonb_build_object('term','topic','kind','topic','name',path->'segments'->1->>'name')))
  AND (path->'segments'->1->>'name') COLLATE "C" ~ '^[A-Za-z0-9._-]{1,249}$'
  AND path->'segments'->1->>'name' NOT IN ('.','..');
$$;

CREATE OR REPLACE FUNCTION system.source_node_covers(node jsonb, recursive boolean, target jsonb)
RETURNS boolean LANGUAGE plpgsql IMMUTABLE STRICT SET search_path=pg_catalog AS $$
DECLARE a integer; b integer; i integer; part jsonb;
BEGIN
 IF system.valid_source_node_path(node,(node->>'engine_id')::bigint) IS NOT TRUE
 OR jsonb_typeof(target) IS DISTINCT FROM 'object' THEN RETURN false; END IF;
 IF jsonb_typeof(target->'segments') IS DISTINCT FROM 'array'
 OR node->'engine_id' IS DISTINCT FROM target->'engine_id' OR target->>'version' IS DISTINCT FROM 'catalog.path/v1'
 OR (SELECT count(*) FROM jsonb_object_keys(target))<>3 THEN RETURN false; END IF;
 a:=jsonb_array_length(node->'segments'); b:=jsonb_array_length(target->'segments');
 IF b<=a OR b>64 OR (NOT recursive AND b<>a+1) THEN RETURN false; END IF;
 FOR i IN 0..a-1 LOOP IF node->'segments'->i<>target->'segments'->i THEN RETURN false; END IF; END LOOP;
 IF node->'segments'->0->>'term'='server' THEN
  part:=target->'segments'->(b-1);
  IF b=2 AND part->>'term'='keyspace' THEN
   RETURN recursive AND system.valid_keyspace_path(target,(node->>'engine_id')::bigint);
  END IF;
  RETURN (b>=3 AND system.valid_source_node_path(jsonb_set(target,'{segments}',(target->'segments')-(b-1)),(node->>'engine_id')::bigint)
    AND (part->>'term'='table' OR (target->'segments'->1->>'term'='database' AND part->>'term'='collection'))
    AND part=jsonb_build_object('term',part->>'term','kind',part->>'term','name',part->>'name')
    AND jsonb_typeof(part->'name')='string'
    AND octet_length(part->>'name') BETWEEN 1 AND CASE WHEN target->'segments'->1->>'term'='namespace' THEN 4096 ELSE 512 END) IS TRUE;
 END IF;
 part:=target->'segments'->(b-1);
 IF node->'segments'->0->>'term'='service' THEN
  IF b=2 AND part->>'term'='topic' THEN
   RETURN recursive AND system.valid_topic_path(target,(node->>'engine_id')::bigint);
  END IF;
  IF b=2 AND part->>'term'='index' THEN
   RETURN recursive AND system.valid_index_path(target,(node->>'engine_id')::bigint);
  END IF;
  IF NOT ((part->>'term'='object' AND part->>'kind'='object') OR (part->>'term'='prefix' AND part->>'kind'='prefix')) IS TRUE THEN RETURN false; END IF;
  RETURN system.valid_source_node_path(jsonb_set(target,ARRAY['segments',(b-1)::text],
    jsonb_build_object('term','prefix','kind','prefix','name',part->'name')),(node->>'engine_id')::bigint) IS TRUE
    AND part=jsonb_build_object('term',part->>'term','kind',part->>'kind','name',part->>'name');
 END IF;

 IF part IS DISTINCT FROM jsonb_build_object('term',part->>'term','kind',part->>'kind','name',part->>'name')
 OR NOT ((part->>'term'='file' AND part->>'kind'='file') OR (part->>'term'='directory' AND part->>'kind'='directory')) IS TRUE THEN RETURN false; END IF;
 RETURN system.valid_source_node_path(jsonb_set(target,ARRAY['segments',(b-1)::text],
   jsonb_build_object('term','directory','kind','directory','name',part->'name')),(node->>'engine_id')::bigint) IS TRUE;
END;
$$;

ALTER TABLE system.engine_access_grants
 DROP CONSTRAINT source_grant_identity,
 ADD CONSTRAINT source_grant_identity CHECK ((CASE
 WHEN scope_boundary->>'format'='parquet' THEN action='read' AND approval_mode='independent' AND node_recursive IS NULL
   AND metadata_target IS NULL AND file_composition IS NULL AND boundary_hash ~ '^[0-9a-f]{64}$'
   AND system.valid_parquet_grant_scope(scope_boundary,catalog_path,engine_id,item_fingerprint)
 WHEN node_recursive IS NULL AND catalog_path->'segments'->1->>'term'='namespace' THEN approval_mode='independent'
   AND metadata_target IS NULL AND scope_boundary IS NULL AND file_composition IS NULL AND boundary_hash ~ '^[0-9a-f]{64}$'
   AND system.valid_iceberg_table_identity(catalog_path,engine_id,item_fingerprint)
 WHEN metadata_target IS NOT NULL THEN action='metadata_read' AND approval_mode IN ('independent','upload_creation') AND node_recursive IS NULL
   AND file_composition IS NULL AND scope_boundary IS NULL AND boundary_hash ~ '^[0-9a-f]{64}$'
   AND system.valid_source_metadata_target(metadata_target,catalog_path,engine_id,item_fingerprint)
 WHEN node_recursive IS NULL AND catalog_path->'segments'->-1->>'term' IN ('index','keyspace','topic') THEN
   action='read' AND approval_mode='independent' AND file_composition IS NULL AND scope_boundary IS NULL
   AND boundary_hash ~ '^[0-9a-f]{64}$' AND (system.valid_index_path(catalog_path,engine_id) OR system.valid_keyspace_path(catalog_path,engine_id) OR system.valid_topic_path(catalog_path,engine_id))
   AND item_fingerprint=encode(sha256(convert_to(engine_id::text || ':' || (catalog_path->'segments'->1->>'name'),'UTF8')),'hex')
 WHEN node_recursive IS NULL THEN system.valid_source_single_identity(catalog_path,engine_id,item_fingerprint) AND boundary_hash ~ '^[0-9a-f]{64}$'
 ELSE approval_mode='independent' AND item_fingerprint='' AND boundary_hash='' AND file_composition IS NULL
   AND scope_boundary IS NULL AND system.valid_source_node_path(catalog_path,engine_id) END) IS TRUE);

COMMIT;
