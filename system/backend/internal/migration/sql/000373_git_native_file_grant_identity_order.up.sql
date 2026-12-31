BEGIN;

-- Git paths also carry a namespace segment. Check the Git grammar before the
-- Iceberg namespace branch so native Git identities are not validated as
-- Iceberg table identities.
ALTER TABLE system.engine_access_grants
 DROP CONSTRAINT source_grant_identity,
 ADD CONSTRAINT source_grant_identity CHECK ((CASE
 WHEN node_recursive IS NULL AND system.valid_source_git_file_path(catalog_path,engine_id) THEN
   action='read' AND approval_mode='independent' AND metadata_target IS NULL AND file_composition IS NULL AND scope_boundary IS NULL
   AND system.valid_source_single_identity(catalog_path,engine_id,item_fingerprint) AND boundary_hash ~ '^[0-9a-f]{64}$'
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
