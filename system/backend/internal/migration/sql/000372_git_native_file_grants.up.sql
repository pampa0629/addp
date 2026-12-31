BEGIN;

-- Git file grants use the provider-owned service -> namespace(s) -> repository
-- -> ref -> directory* -> file catalog grammar. Ref names may contain '/'
-- because that is part of a Git ref, while tree names remain one segment.
CREATE FUNCTION system.valid_source_git_file_path(path jsonb, engine bigint)
RETURNS boolean LANGUAGE plpgsql IMMUTABLE STRICT SET search_path = pg_catalog AS $$
DECLARE
 segment jsonb;
 position integer := 1;
 total integer;
BEGIN
 IF jsonb_typeof(path) <> 'object'
    OR path - ARRAY['version','engine_id','segments'] <> '{}'::jsonb
    OR path->>'version' IS DISTINCT FROM 'catalog.path/v1'
    OR path->>'engine_id' IS DISTINCT FROM engine::text
    OR engine <= 0
    OR jsonb_typeof(path->'segments') IS DISTINCT FROM 'array' THEN
   RETURN false;
 END IF;

 total := jsonb_array_length(path->'segments');
 -- service, namespace, repository, ref and file are the minimum five levels.
 IF total < 5 OR total > 64
    OR path->'segments'->0 IS DISTINCT FROM '{"term":"service","kind":"service","name":""}'::jsonb THEN
   RETURN false;
 END IF;

 -- Validate the ordered grammar explicitly. Namespace is repeated, followed
 -- by one repository, one ref, zero or more directories, and one file.
 WHILE position < total AND path->'segments'->position->>'term' = 'namespace' LOOP
  segment := path->'segments'->position;
  IF segment - ARRAY['term','kind','name'] <> '{}'::jsonb
     OR NOT segment ?& ARRAY['term','kind','name']
     OR segment->>'kind' IS DISTINCT FROM 'namespace'
     OR jsonb_typeof(segment->'name') IS DISTINCT FROM 'string'
     OR segment->>'name' = '' OR segment->>'name' IN ('.','..')
     OR octet_length(segment->>'name') > 4096
     OR strpos(segment->>'name', '/') > 0
     OR strpos(segment->>'name', chr(92)) > 0
     OR segment->>'name' ~ '[[:cntrl:]]' THEN RETURN false; END IF;
  position := position + 1;
 END LOOP;
 IF position + 2 >= total THEN RETURN false; END IF;
 segment := path->'segments'->position;
 IF segment - ARRAY['term','kind','name'] <> '{}'::jsonb
     OR NOT segment ?& ARRAY['term','kind','name']
    OR segment->>'term' IS DISTINCT FROM 'repository' OR segment->>'kind' IS DISTINCT FROM 'repository'
    OR jsonb_typeof(segment->'name') IS DISTINCT FROM 'string' OR segment->>'name' = ''
    OR segment->>'name' IN ('.','..') OR octet_length(segment->>'name') > 4096
    OR strpos(segment->>'name', '/') > 0 OR strpos(segment->>'name', chr(92)) > 0
    OR segment->>'name' ~ '[[:cntrl:]]' THEN RETURN false; END IF;
 position := position + 1;
 segment := path->'segments'->position;
 IF segment - ARRAY['term','kind','name'] <> '{}'::jsonb
     OR NOT segment ?& ARRAY['term','kind','name']
    OR segment->>'term' IS DISTINCT FROM 'ref' OR segment->>'kind' NOT IN ('branch','tag','commit')
    OR jsonb_typeof(segment->'name') IS DISTINCT FROM 'string' OR segment->>'name' = ''
    OR segment->>'name' IN ('.','..') OR octet_length(segment->>'name') > 4096
    OR strpos(segment->>'name', chr(92)) > 0 OR segment->>'name' ~ '[[:cntrl:]]' THEN RETURN false; END IF;
 position := position + 1;
 WHILE position < total - 1 LOOP
  segment := path->'segments'->position;
  IF segment - ARRAY['term','kind','name'] <> '{}'::jsonb
     OR NOT segment ?& ARRAY['term','kind','name']
     OR segment->>'term' IS DISTINCT FROM 'directory' OR segment->>'kind' IS DISTINCT FROM 'directory'
     OR jsonb_typeof(segment->'name') IS DISTINCT FROM 'string' OR segment->>'name' = ''
     OR segment->>'name' IN ('.','..') OR octet_length(segment->>'name') > 4096
     OR strpos(segment->>'name', '/') > 0 OR strpos(segment->>'name', chr(92)) > 0
     OR segment->>'name' ~ '[[:cntrl:]]' THEN RETURN false; END IF;
  position := position + 1;
 END LOOP;
 segment := path->'segments'->(total - 1);
 IF segment - ARRAY['term','kind','name'] <> '{}'::jsonb
     OR NOT segment ?& ARRAY['term','kind','name']
    OR segment->>'term' IS DISTINCT FROM 'file' OR segment->>'kind' IS DISTINCT FROM 'file'
    OR jsonb_typeof(segment->'name') IS DISTINCT FROM 'string' OR segment->>'name' = ''
    OR segment->>'name' IN ('.','..') OR octet_length(segment->>'name') > 4096
    OR strpos(segment->>'name', '/') > 0 OR strpos(segment->>'name', chr(92)) > 0
    OR segment->>'name' ~ '[[:cntrl:]]' THEN RETURN false; END IF;
 RETURN (SELECT octet_length(string_agg(value->>'name', '/' ORDER BY ordinality)) <= 4096
   FROM jsonb_array_elements(path->'segments') WITH ORDINALITY WHERE ordinality > 1);
END;
$$;

CREATE OR REPLACE FUNCTION system.valid_source_single_identity(path jsonb, engine bigint, fingerprint text)
RETURNS boolean LANGUAGE sql IMMUTABLE STRICT SET search_path = pg_catalog AS $$
 SELECT CASE
 WHEN system.valid_source_git_file_path(path, engine) OR system.valid_source_file_path(path, engine) OR system.valid_source_object_path(path, engine) THEN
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
 WHEN node_recursive IS NULL AND system.valid_source_git_file_path(catalog_path,engine_id) THEN
   action='read' AND approval_mode='independent' AND metadata_target IS NULL AND file_composition IS NULL AND scope_boundary IS NULL
   AND system.valid_source_single_identity(catalog_path,engine_id,item_fingerprint) AND boundary_hash ~ '^[0-9a-f]{64}$'
 WHEN node_recursive IS NULL THEN system.valid_source_single_identity(catalog_path,engine_id,item_fingerprint) AND boundary_hash ~ '^[0-9a-f]{64}$'
 ELSE approval_mode='independent' AND item_fingerprint='' AND boundary_hash='' AND file_composition IS NULL
   AND scope_boundary IS NULL AND system.valid_source_node_path(catalog_path,engine_id) END) IS TRUE);

ALTER TABLE system.engine_access_grants
 DROP CONSTRAINT source_grant_file_composition,
 ADD CONSTRAINT source_grant_file_composition CHECK ((CASE
 WHEN metadata_target IS NOT NULL THEN file_composition IS NULL
 WHEN system.valid_source_object_path(catalog_path,engine_id) AND file_composition IS NULL THEN approval_mode='independent'
 WHEN system.valid_source_git_file_path(catalog_path,engine_id) THEN approval_mode='independent' AND action='read' AND file_composition IS NULL
 WHEN system.valid_source_file_path(catalog_path,engine_id) OR system.valid_source_object_path(catalog_path,engine_id)
 THEN approval_mode IN ('independent','upload_creation','task_production')
   AND file_composition IS NOT NULL
   AND system.valid_source_file_composition(file_composition,catalog_path,engine_id)
 ELSE file_composition IS NULL END) IS TRUE);

COMMIT;
