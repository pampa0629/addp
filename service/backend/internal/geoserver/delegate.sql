-- Run once as the data owner in the source database, using psql -v ON_ERROR_STOP=1
-- -v caller=<dedicated login> -v reader=<GeoServer store login> -v source_schema=<schema>.
-- The caller has LOGIN only. Its namesake schema and function belong to the installer.
BEGIN;
CREATE SCHEMA :"caller";
REVOKE ALL ON SCHEMA :"caller" FROM PUBLIC;
GRANT USAGE ON SCHEMA :"caller" TO :"caller";
CREATE FUNCTION :"caller".ensure_table_read(source_namespace text, source_table text, store_reader text)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    target oid;
BEGIN
    IF source_namespace IS DISTINCT FROM current_setting('addp.source_schema') OR
       store_reader IS DISTINCT FROM current_setting('addp.store_reader') THEN
        RAISE EXCEPTION 'GeoServer store outside delegated scope';
    END IF;
    SELECT c.oid INTO STRICT target FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
     WHERE n.nspname=source_namespace AND c.relname=source_table AND c.relkind='r' AND NOT c.relrowsecurity
       AND NOT EXISTS (SELECT FROM pg_inherits WHERE inhparent=c.oid)
       AND EXISTS (SELECT FROM pg_attribute a JOIN pg_type t ON a.atttypid=t.oid
                   JOIN pg_depend d ON d.classid='pg_type'::regclass AND d.objid=t.oid AND d.deptype='e'
                   JOIN pg_extension e ON d.refclassid='pg_extension'::regclass AND d.refobjid=e.oid
                   WHERE e.extname='postgis' AND t.typname IN ('geometry','geography')
                     AND a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped);
    EXECUTE format('LOCK TABLE ONLY %I.%I IN ACCESS SHARE MODE', source_namespace, source_table);
    IF to_regclass(format('%I.%I',source_namespace,source_table)) IS DISTINCT FROM target THEN
        RAISE EXCEPTION 'Source table changed';
    END IF;
    IF has_table_privilege(store_reader,target,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER') OR
       has_any_column_privilege(store_reader,target,'INSERT,UPDATE,REFERENCES') OR
       EXISTS (SELECT FROM pg_roles r JOIN pg_class c ON c.oid=target WHERE r.rolname=store_reader
               AND (r.rolsuper OR r.rolcreaterole OR pg_has_role(r.oid,c.relowner,'MEMBER'))) THEN
        RAISE EXCEPTION 'GeoServer store requires a read-only login';
    END IF;
    IF NOT has_schema_privilege(store_reader,source_namespace,'USAGE') THEN
        EXECUTE format('GRANT USAGE ON SCHEMA %I TO %I',source_namespace,store_reader);
    END IF;
    IF NOT has_table_privilege(store_reader,target,'SELECT') THEN
        EXECUTE format('GRANT SELECT ON TABLE %I.%I TO %I',source_namespace,source_table,store_reader);
    END IF;
END
$$;
ALTER FUNCTION :"caller".ensure_table_read(text,text,text) SET addp.source_schema TO :'source_schema';
ALTER FUNCTION :"caller".ensure_table_read(text,text,text) SET addp.store_reader TO :'reader';
REVOKE ALL ON FUNCTION :"caller".ensure_table_read(text,text,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION :"caller".ensure_table_read(text,text,text) TO :"caller";
GRANT CONNECT ON DATABASE :"DBNAME" TO :"reader", :"caller";
COMMIT;
