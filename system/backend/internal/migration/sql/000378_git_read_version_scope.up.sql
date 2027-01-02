ALTER TABLE system.engine_access_grants
    ADD COLUMN version_scope text NOT NULL DEFAULT 'current',
    ADD CONSTRAINT source_grant_version_scope CHECK (
        version_scope = 'current' OR (
            version_scope = 'history' AND action = 'read' AND approval_mode = 'independent'
            AND (catalog_path #>> '{segments,0,term}') IS NOT DISTINCT FROM 'service'
            AND (node_recursive IS NOT NULL OR system.valid_source_git_file_path(catalog_path, engine_id) IS TRUE)
        )
    );
