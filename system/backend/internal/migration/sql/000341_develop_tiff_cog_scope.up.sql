BEGIN;

CREATE OR REPLACE FUNCTION system.valid_develop_file_scope(scope jsonb)
RETURNS boolean LANGUAGE plpgsql IMMUTABLE STRICT SET search_path=pg_catalog AS $$
DECLARE source jsonb; target jsonb; engine bigint; has_tiff boolean := false; has_geopackage boolean := false; has_geojson boolean := false;
BEGIN
 IF jsonb_typeof(scope) IS DISTINCT FROM 'object'
  OR NOT scope ?& ARRAY['schema_version','intent_digest','expected_attempt','timeout_seconds','sources']
  OR scope-ARRAY['schema_version','intent_digest','expected_attempt','timeout_seconds','sources','targets']<>'{}'::jsonb
  OR scope->>'schema_version' IS DISTINCT FROM 'develop.file-bound-scope/v2'
  OR jsonb_typeof(scope->'intent_digest') IS DISTINCT FROM 'string'
  OR scope->>'intent_digest' !~ '^[0-9a-f]{64}$'
  OR scope->'expected_attempt' IS DISTINCT FROM '1'::jsonb
  OR jsonb_typeof(scope->'timeout_seconds') IS DISTINCT FROM 'number'
  OR scope->>'timeout_seconds' !~ '^[1-9][0-9]*$'
  OR (scope->>'timeout_seconds')::numeric>9223372036
  OR jsonb_typeof(scope->'sources') IS DISTINCT FROM 'array'
  OR jsonb_array_length(scope->'sources')=0 THEN RETURN false; END IF;
 FOR source IN SELECT value FROM jsonb_array_elements(scope->'sources') LOOP
  IF jsonb_typeof(source) IS DISTINCT FROM 'object'
   OR NOT source ?& ARRAY['target','format','item_fingerprint','boundary_hash','engine_version']
   OR source-ARRAY['target','format','item_fingerprint','boundary_hash','engine_version']<>'{}'::jsonb
   OR jsonb_typeof(source->'format') IS DISTINCT FROM 'string'
   OR source->>'format' NOT IN ('geopackage','geojson','tiff')
   OR jsonb_typeof(source->'item_fingerprint') IS DISTINCT FROM 'string'
   OR jsonb_typeof(source->'boundary_hash') IS DISTINCT FROM 'string'
   OR source->>'boundary_hash' !~ '^[0-9a-f]{64}$'
   OR jsonb_typeof(source->'engine_version') IS DISTINCT FROM 'string'
   OR source->>'engine_version' !~ '^[1-9][0-9]{0,18}$'
   OR (source->>'engine_version')::numeric>9223372036854775807
   OR (scope ? 'targets' AND source->>'format'='geojson') THEN RETURN false; END IF;
  engine:=(source->'target'->>'engine_id')::bigint;
  IF ((source->>'format' IN ('geopackage','tiff') AND system.valid_source_file_path(source->'target',engine)) OR (source->>'format'='geojson' AND system.valid_source_object_path(source->'target',engine))) IS NOT TRUE
   OR system.valid_source_single_identity(source->'target',engine,source->>'item_fingerprint') IS NOT TRUE THEN RETURN false; END IF;
  has_tiff := has_tiff OR source->>'format'='tiff';
  has_geopackage := has_geopackage OR source->>'format'='geopackage';
  has_geojson := has_geojson OR source->>'format'='geojson';
 END LOOP;
 IF has_tiff AND has_geojson THEN RETURN false; END IF;
 IF (SELECT count(DISTINCT value->'target') FROM jsonb_array_elements(scope->'sources'))<>jsonb_array_length(scope->'sources')
  OR (SELECT count(DISTINCT value->>'item_fingerprint') FROM jsonb_array_elements(scope->'sources'))<>jsonb_array_length(scope->'sources') THEN RETURN false; END IF;
 IF scope ? 'targets' THEN
  IF jsonb_typeof(scope->'targets') IS DISTINCT FROM 'array' OR jsonb_array_length(scope->'targets')=0 THEN RETURN false; END IF;
  IF (SELECT count(DISTINCT value->'target') FROM jsonb_array_elements(scope->'targets'))<>jsonb_array_length(scope->'targets') THEN RETURN false; END IF;
  FOR target IN SELECT value FROM jsonb_array_elements(scope->'targets') LOOP
  IF jsonb_typeof(target) IS DISTINCT FROM 'object' OR NOT target ?& ARRAY['target','mode','engine_version']
   OR target-ARRAY['target','mode','engine_version']<>'{}'::jsonb OR target->>'mode' IS DISTINCT FROM 'fail'
   OR jsonb_typeof(target->'engine_version') IS DISTINCT FROM 'string'
   OR target->>'engine_version' !~ '^[1-9][0-9]{0,18}$'
   OR (target->>'engine_version')::numeric>9223372036854775807 THEN RETURN false; END IF;
  engine:=(target->'target'->>'engine_id')::bigint;
  IF system.valid_source_file_path(target->'target',engine) IS NOT TRUE
   OR NOT ((lower(target->'target'->'segments'->(-1)->>'name') ~ '[.]gpkg$'
            AND (has_geopackage OR jsonb_array_length(scope->'targets')=1))
           OR (has_tiff AND lower(target->'target'->'segments'->(-1)->>'name') ~ '[.]tiff?$'))
   THEN RETURN false; END IF;
  END LOOP;
 END IF;
 IF has_tiff AND NOT has_geopackage THEN
  RETURN (jsonb_array_length(scope->'sources') BETWEEN 1 AND 2
          AND jsonb_array_length(scope->'targets') >= 1) IS TRUE;
 END IF;
 RETURN true;
EXCEPTION WHEN invalid_text_representation OR numeric_value_out_of_range THEN RETURN false;
END;
$$;

COMMIT;
