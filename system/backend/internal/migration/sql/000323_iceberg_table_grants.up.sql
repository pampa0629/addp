BEGIN;

-- Table names use Go net/url.PathEscape on each native segment. The Grant's
-- boundary_hash also binds its UUID, as attested by the current Meta owner.
CREATE FUNCTION system.valid_iceberg_table_identity(path jsonb, engine bigint, fingerprint text)
RETURNS boolean LANGUAGE plpgsql IMMUTABLE STRICT SET search_path=pg_catalog AS $$
DECLARE segments jsonb := path->'segments'; part jsonb; name_bytes bytea; b integer;
        part_name text; full_name text := ''; expected_term text; i integer; j integer;
BEGIN
 IF engine <= 0 OR path->>'engine_id' IS DISTINCT FROM engine::text OR path->>'version' IS DISTINCT FROM 'catalog.path/v1'
    OR jsonb_typeof(segments) IS DISTINCT FROM 'array' THEN RETURN false; END IF;
 IF jsonb_array_length(segments) NOT BETWEEN 3 AND 64 OR segments->0 IS DISTINCT FROM '{"term":"server","kind":"server","name":""}'::jsonb THEN RETURN false; END IF;
 FOR i IN 1..jsonb_array_length(segments)-1 LOOP
   part := segments->i;
   expected_term := CASE WHEN i=jsonb_array_length(segments)-1 THEN 'table' ELSE 'namespace' END;
   part_name := part->>'name';
   IF part_name IS NULL OR part_name='' OR part IS DISTINCT FROM jsonb_build_object('term',expected_term,'kind',expected_term,'name',part_name) THEN RETURN false; END IF;
   IF i>1 THEN full_name := full_name || '/'; END IF;
   name_bytes := convert_to(part_name,'UTF8');
   FOR j IN 0..length(name_bytes)-1 LOOP
     b := get_byte(name_bytes,j);
     IF (b BETWEEN 48 AND 57) OR (b BETWEEN 65 AND 90) OR (b BETWEEN 97 AND 122) OR b IN (36,38,43,45,46,58,61,64,95,126) THEN
       full_name := full_name || chr(b);
     ELSE
       full_name := full_name || '%' || upper(lpad(to_hex(b),2,'0'));
     END IF;
   END LOOP;
   IF length(full_name)>4096 THEN RETURN false; END IF;
 END LOOP;
 RETURN fingerprint = encode(sha256(convert_to(engine::text || ':' || full_name,'UTF8')), 'hex');
END;
$$;

ALTER TABLE system.engine_access_grants
 DROP CONSTRAINT source_grant_identity,
 ADD CONSTRAINT source_grant_identity CHECK ((CASE
 WHEN catalog_path->'segments'->1->>'term'='namespace' THEN approval_mode='independent' AND node_recursive IS NULL
   AND metadata_target IS NULL AND scope_boundary IS NULL AND file_composition IS NULL AND boundary_hash ~ '^[0-9a-f]{64}$'
   AND system.valid_iceberg_table_identity(catalog_path,engine_id,item_fingerprint)
 WHEN metadata_target IS NOT NULL THEN action='metadata_read' AND approval_mode IN ('independent','upload_creation') AND node_recursive IS NULL
   AND file_composition IS NULL AND scope_boundary IS NULL AND boundary_hash ~ '^[0-9a-f]{64}$'
   AND system.valid_source_metadata_target(metadata_target,catalog_path,engine_id,item_fingerprint)
 WHEN node_recursive IS NULL THEN system.valid_source_single_identity(catalog_path,engine_id,item_fingerprint) AND boundary_hash ~ '^[0-9a-f]{64}$'
 ELSE approval_mode='independent' AND item_fingerprint='' AND boundary_hash='' AND file_composition IS NULL
   AND scope_boundary IS NULL AND system.valid_source_node_path(catalog_path,engine_id) END) IS TRUE);

COMMIT;
