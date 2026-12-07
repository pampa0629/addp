BEGIN;

-- source_grant_identity continues to check the exact typed path and fingerprint.
ALTER TABLE system.engine_access_grants
 DROP CONSTRAINT source_grant_whole_scope,
 ADD CONSTRAINT source_grant_whole_scope CHECK ((CASE
 WHEN metadata_target IS NOT NULL THEN scope_boundary IS NULL
 WHEN scope_boundary->>'format'='native_dataset' THEN
   approval_mode='independent' AND action IN ('metadata_read','read') AND node_recursive IS NULL
   AND file_composition IS NULL AND catalog_path=jsonb_build_object(
     'version','catalog.path/v1','engine_id',engine_id,'segments',jsonb_build_array(
       jsonb_build_object('term','server','kind','server','name',''),
       jsonb_build_object('term','schema','kind','namespace','name',catalog_path->'segments'->1->>'name'),
       jsonb_build_object('term','table','kind','table','name',catalog_path->'segments'->2->>'name')))
   AND scope_boundary=jsonb_build_object('format','native_dataset','rule_version',1,'root',catalog_path)
 WHEN scope_boundary->>'format'='parquet' THEN system.valid_parquet_grant_scope(scope_boundary,catalog_path,engine_id,item_fingerprint)
 WHEN system.valid_source_whole_scope_path(catalog_path,engine_id) THEN approval_mode='independent' AND scope_boundary IS NOT NULL
   AND file_composition IS NULL AND scope_boundary=jsonb_build_object('format','filegdb','rule_version',1,'root',catalog_path)
 ELSE scope_boundary IS NULL END) IS TRUE);

COMMIT;
