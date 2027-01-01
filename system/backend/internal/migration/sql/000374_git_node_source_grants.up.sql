BEGIN;

-- Keep the exact FileGDB identity from 253 alongside the Git extension in 372.
CREATE OR REPLACE FUNCTION system.valid_source_single_identity(path jsonb, engine bigint, fingerprint text)
RETURNS boolean LANGUAGE sql IMMUTABLE STRICT SET search_path = pg_catalog AS $$
 SELECT CASE
 WHEN system.valid_source_git_file_path(path, engine) OR system.valid_source_file_path(path, engine) OR system.valid_source_object_path(path, engine)
   OR system.valid_source_whole_scope_path(path, engine) THEN
  fingerprint ~ '^[0-9a-f]{64}$' AND fingerprint = encode(sha256(convert_to(engine::text || ':' ||
    (SELECT string_agg(value->>'name', '/' ORDER BY ordinality)
     FROM jsonb_array_elements(path->'segments') WITH ORDINALITY WHERE ordinality > 1), 'UTF8')), 'hex')
 ELSE (jsonb_typeof(path) = 'object' AND path->>'version' = 'catalog.path/v1'
 AND path->>'engine_id' = engine::text AND engine > 0
 AND jsonb_typeof(path->'segments') = 'array' AND jsonb_array_length(path->'segments') = 3
 AND path->'segments'->0->>'term' = 'server' AND path->'segments'->0->>'kind' = 'server'
 AND path->'segments'->0->>'name' = '' AND path->'segments'->1->>'kind' = 'namespace'
 AND ((path->'segments'->1->>'term' IN ('schema','database') AND path->'segments'->2->>'term' = 'table' AND path->'segments'->2->>'kind' = 'table')
   OR (path->'segments'->1->>'term' = 'database' AND path->'segments'->2->>'term' = 'collection' AND path->'segments'->2->>'kind' = 'collection'))
 AND length(path->'segments'->1->>'name') > 0 AND length(path->'segments'->2->>'name') > 0
 AND fingerprint ~ '^[0-9a-f]{64}$' AND fingerprint = encode(sha256(convert_to(engine::text || ':' ||
   (path->'segments'->1->>'name') || '.' || (path->'segments'->2->>'name'), 'UTF8')), 'hex')) IS TRUE END
$$;

CREATE OR REPLACE FUNCTION system.valid_source_node_path(path jsonb, engine bigint)
RETURNS boolean LANGUAGE plpgsql IMMUTABLE STRICT SET search_path=pg_catalog AS $$
DECLARE parts jsonb; part jsonb; n integer; i integer; term text; previous_term text;
BEGIN
 IF engine<=0 OR jsonb_typeof(path) IS DISTINCT FROM 'object' THEN RETURN false; END IF;
 IF path->>'version' IS DISTINCT FROM 'catalog.path/v1' OR path->'engine_id' IS DISTINCT FROM to_jsonb(engine)
 OR jsonb_typeof(path->'segments') IS DISTINCT FROM 'array' OR (SELECT count(*) FROM jsonb_object_keys(path))<>3 THEN RETURN false; END IF;
 parts:=path->'segments'; n:=jsonb_array_length(parts);
 IF n<1 OR n>64 THEN RETURN false; END IF;
 IF parts->0=jsonb_build_object('term','server','kind','server','name','') THEN
  IF parts->1->>'term'='namespace' THEN
   IF n>=64 THEN RETURN false; END IF;
   FOR i IN 1..n-1 LOOP
    part:=parts->i;
    IF part IS DISTINCT FROM jsonb_build_object('term','namespace','kind','namespace','name',part->>'name')
       OR jsonb_typeof(part->'name') IS DISTINCT FROM 'string' OR octet_length(part->>'name') NOT BETWEEN 1 AND 4096
    THEN RETURN false; END IF;
   END LOOP;
   RETURN true;
  END IF;
  RETURN (n=1 OR (n=2 AND parts->1->>'term' IN ('schema','database')
   AND parts->1=jsonb_build_object('term',parts->1->>'term','kind','namespace','name',parts->1->>'name')
   AND jsonb_typeof(parts->1->'name')='string' AND length(parts->1->>'name')>0 AND octet_length(parts->1->>'name')<=512)) IS TRUE;
 END IF;
 IF parts->0=jsonb_build_object('term','service','kind','service','name','') THEN
  -- Git has at least one namespace. Each valid prefix is a node, never a file.
  IF parts->1->>'term'='namespace' THEN
   previous_term:='service';
   FOR i IN 1..n-1 LOOP
    part:=parts->i;
    term:=part->>'term';
    IF NOT (CASE term
      WHEN 'namespace' THEN previous_term IN ('service','namespace')
      WHEN 'repository' THEN previous_term='namespace'
      WHEN 'ref' THEN previous_term='repository'
      WHEN 'directory' THEN previous_term IN ('ref','directory')
      ELSE false END) THEN RETURN false; END IF;
    IF part IS DISTINCT FROM jsonb_build_object('term',term,'kind',part->>'kind','name',part->>'name')
       OR (CASE WHEN term='ref' THEN part->>'kind' IN ('branch','tag','commit')
                ELSE part->>'kind'=term END) IS NOT TRUE
       OR jsonb_typeof(part->'name') IS DISTINCT FROM 'string'
       OR octet_length(part->>'name') NOT BETWEEN 1 AND 4096
       OR part->>'name' IN ('.','..') OR strpos(part->>'name',chr(92))>0
       OR (term<>'ref' AND strpos(part->>'name','/')>0)
       OR part->>'name' ~ '[[:cntrl:]]' THEN RETURN false; END IF;
    previous_term:=term;
   END LOOP;
   RETURN true;
  END IF;
  FOR i IN 1..n-1 LOOP
   part:=parts->i; term:=CASE WHEN i=1 THEN 'bucket' ELSE 'prefix' END;
   IF part IS DISTINCT FROM jsonb_build_object('term',term,'kind',term,'name',part->>'name')
    OR jsonb_typeof(part->'name') IS DISTINCT FROM 'string' OR length(part->>'name')=0 OR octet_length(part->>'name')>4096
    OR part->>'name' IN ('.','..') OR strpos(part->>'name','/')>0 OR strpos(part->>'name',E'\\')>0 THEN RETURN false; END IF;
  END LOOP;
  RETURN true;
 END IF;
 IF parts->0 IS DISTINCT FROM jsonb_build_object('term','root','kind','root','name','') THEN RETURN false; END IF;
 FOR part IN SELECT value FROM jsonb_array_elements(parts) WITH ORDINALITY AS p(value,pos) WHERE pos>1 LOOP
  IF part IS DISTINCT FROM jsonb_build_object('term','directory','kind','directory','name',part->>'name') OR jsonb_typeof(part->'name') IS DISTINCT FROM 'string' OR length(part->>'name')=0
   OR octet_length(part->>'name')>4096 OR part->>'name' IN ('.','..') OR strpos(part->>'name','/')>0 OR strpos(part->>'name',E'\\')>0 THEN RETURN false; END IF;
 END LOOP;
 RETURN true;
END;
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
  -- Require the complete Git grammar after the typed prefix and depth checks.
  IF target->'segments'->1->>'term'='namespace' THEN
   RETURN system.valid_source_git_file_path(target,(node->>'engine_id')::bigint) IS TRUE
     AND system.valid_source_node_path(jsonb_set(target,'{segments}',(target->'segments')-(b-1)),(node->>'engine_id')::bigint);
  END IF;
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

-- A Git directory must not inherit the time-bounded NFS create action.
CREATE OR REPLACE FUNCTION system.guard_node_source_grant() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF NEW.node_recursive IS FALSE AND NEW.catalog_path->'segments'->0->>'term'='service'
    AND jsonb_array_length(NEW.catalog_path->'segments')=1 THEN
  RAISE EXCEPTION 'service root requires recursive node scope'
    USING ERRCODE='23514',CONSTRAINT='source_grant_node_engine';
 END IF;
 IF NEW.node_recursive IS NOT NULL AND NEW.catalog_path->'segments'->0->>'term'='service'
    AND NEW.catalog_path->'segments'->1->>'term'='namespace' AND NEW.action NOT IN ('read','metadata_read') THEN
  RAISE EXCEPTION 'Git node grants are read-only'
    USING ERRCODE='23514',CONSTRAINT='source_grant_node_engine';
 END IF;
 RETURN NEW;
END;
$$;

COMMIT;
