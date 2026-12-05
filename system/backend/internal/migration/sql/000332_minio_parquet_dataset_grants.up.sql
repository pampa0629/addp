BEGIN;

-- Apply the existing object-catalog grammar to the dataset's bucket/prefix.
-- Object names and node Grants do not acquire a dataset scope.
CREATE FUNCTION system.valid_parquet_grant_scope(scope jsonb, path jsonb, engine bigint, fingerprint text)
RETURNS boolean LANGUAGE plpgsql IMMUTABLE STRICT SET search_path=pg_catalog AS $$
DECLARE segments jsonb := path->'segments';
        leaf jsonb;
        full_name text;
BEGIN
 IF scope IS DISTINCT FROM jsonb_build_object('format','parquet','rule_version',1,'root',path)
    OR jsonb_typeof(segments) IS DISTINCT FROM 'array' THEN RETURN false; END IF;
 IF jsonb_array_length(segments) < 2 THEN RETURN false; END IF;
 IF jsonb_array_length(segments)=2 AND segments->-1->>'term'='bucket' THEN
   leaf := jsonb_set(path,'{segments}',segments || '{"term":"object","kind":"object","name":"_"}'::jsonb);
 ELSIF jsonb_array_length(segments)>2 AND segments->-1->>'term'='prefix' THEN
   IF segments->-1 IS DISTINCT FROM jsonb_build_object('term','prefix','kind','prefix','name',segments->-1->>'name')
      THEN RETURN false; END IF;
   leaf := jsonb_set(path,'{segments,-1}',jsonb_build_object('term','object','kind','object','name',segments->-1->>'name'));
 ELSE RETURN false;
 END IF;
 IF system.valid_source_object_path(leaf,engine) IS NOT TRUE THEN RETURN false; END IF;
 SELECT string_agg(part.value->>'name','/' ORDER BY part.ordinality) INTO full_name
 FROM jsonb_array_elements(segments) WITH ORDINALITY AS part(value, ordinality) WHERE part.ordinality>1;
 RETURN fingerprint=encode(sha256(convert_to(engine::text||':'||full_name,'UTF8')),'hex');
END;
$$;

ALTER TABLE system.engine_access_grants
 DROP CONSTRAINT source_grant_identity,
 ADD CONSTRAINT source_grant_identity CHECK ((CASE
 WHEN scope_boundary->>'format'='parquet' THEN action='read' AND approval_mode='independent' AND node_recursive IS NULL
   AND metadata_target IS NULL AND file_composition IS NULL AND boundary_hash ~ '^[0-9a-f]{64}$'
   AND system.valid_parquet_grant_scope(scope_boundary,catalog_path,engine_id,item_fingerprint)
 WHEN catalog_path->'segments'->1->>'term'='namespace' THEN approval_mode='independent' AND node_recursive IS NULL
   AND metadata_target IS NULL AND scope_boundary IS NULL AND file_composition IS NULL AND boundary_hash ~ '^[0-9a-f]{64}$'
   AND system.valid_iceberg_table_identity(catalog_path,engine_id,item_fingerprint)
 WHEN metadata_target IS NOT NULL THEN action='metadata_read' AND approval_mode IN ('independent','upload_creation') AND node_recursive IS NULL
   AND file_composition IS NULL AND scope_boundary IS NULL AND boundary_hash ~ '^[0-9a-f]{64}$'
   AND system.valid_source_metadata_target(metadata_target,catalog_path,engine_id,item_fingerprint)
 WHEN node_recursive IS NULL THEN system.valid_source_single_identity(catalog_path,engine_id,item_fingerprint) AND boundary_hash ~ '^[0-9a-f]{64}$'
 ELSE approval_mode='independent' AND item_fingerprint='' AND boundary_hash='' AND file_composition IS NULL
   AND scope_boundary IS NULL AND system.valid_source_node_path(catalog_path,engine_id) END) IS TRUE),
 DROP CONSTRAINT source_grant_whole_scope,
 ADD CONSTRAINT source_grant_whole_scope CHECK ((CASE
 WHEN metadata_target IS NOT NULL THEN scope_boundary IS NULL
 WHEN scope_boundary->>'format'='parquet' THEN system.valid_parquet_grant_scope(scope_boundary,catalog_path,engine_id,item_fingerprint)
 WHEN system.valid_source_whole_scope_path(catalog_path,engine_id) THEN approval_mode='independent' AND scope_boundary IS NOT NULL
   AND file_composition IS NULL AND scope_boundary=jsonb_build_object('format','filegdb','rule_version',1,'root',catalog_path)
 ELSE scope_boundary IS NULL END) IS TRUE);

COMMIT;
