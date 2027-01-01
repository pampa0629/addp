BEGIN;

-- Keep archived grants restorable. The INSERT guard below only accepts typed
-- fingerprints for new exact Git grants. No grant or revocation is rewritten.
CREATE FUNCTION system.git_file_fingerprint(path jsonb, engine bigint)
RETURNS text LANGUAGE sql IMMUTABLE STRICT SET search_path=pg_catalog AS $$
 SELECT encode(sha256(convert_to(engine::text || ':' || string_agg(
   CASE WHEN value->>'term'='ref' THEN (value->>'kind') || ':' ||
     replace(replace(value->>'name','%','%25'),'/','%2F')
   ELSE value->>'name' END, '/' ORDER BY ordinality), 'UTF8')), 'hex')
 FROM jsonb_array_elements(path->'segments') WITH ORDINALITY WHERE ordinality>1
$$;

CREATE OR REPLACE FUNCTION system.valid_source_single_identity(path jsonb, engine bigint, fingerprint text)
RETURNS boolean LANGUAGE sql IMMUTABLE STRICT SET search_path = pg_catalog AS $$
 SELECT CASE
 WHEN system.valid_source_git_file_path(path,engine) AND fingerprint=system.git_file_fingerprint(path,engine) THEN true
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
 IF NEW.catalog_path->'segments'->0->>'term'='service'
    AND NEW.catalog_path->'segments'->1->>'term'='namespace' THEN
  IF EXISTS (SELECT FROM jsonb_array_elements(NEW.catalog_path->'segments') AS part
     WHERE part->>'term'='ref' AND (part->>'name' ~ '(^|/)([.]{0,2})(/|$)|:'
       OR (part->>'kind'='commit' AND part->>'name' !~ '^([0-9a-f]{40}|[0-9a-f]{64})$')))
     OR (NEW.node_recursive IS NULL AND NEW.item_fingerprint IS DISTINCT FROM
         system.git_file_fingerprint(NEW.catalog_path, NEW.engine_id)) THEN
   RAISE EXCEPTION 'Git grant requires a typed ref identity'
     USING ERRCODE='23514',CONSTRAINT='source_grant_identity';
  END IF;
 END IF;
 RETURN NEW;
END;
$$;

COMMIT;
