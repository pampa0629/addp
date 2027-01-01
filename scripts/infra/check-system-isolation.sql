-- PostgreSQL 15. Inspect one non-System runtime login, including dormant grants.
-- Run in the platform database with psql -X -v peer=... -f check-system-isolation.sql.
\set ON_ERROR_STOP on
BEGIN READ ONLY;
SET LOCAL search_path = pg_catalog;
SET LOCAL addp.peer = :'peer';
DO $check$
DECLARE
    peer oid;
    ns oid := 'system'::regnamespace;
    reachable oid[];
BEGIN
    SELECT oid INTO STRICT peer FROM pg_roles
    WHERE rolname::text = current_setting('addp.peer') AND rolcanlogin;
    IF to_regclass('system.principals') IS NULL OR to_regclass('system.audit_logs') IS NULL THEN
        RAISE EXCEPTION 'System installation not found';
    END IF;

    -- MEMBER includes NOINHERIT memberships. Check the role itself even if its
    -- table privileges have been revoked: an owner can grant them back.
    SELECT array_agg(oid) INTO reachable FROM pg_roles
    WHERE oid = peer OR pg_has_role(peer, oid, 'MEMBER');
    IF EXISTS (SELECT FROM pg_roles WHERE oid = ANY(reachable) AND
        (rolsuper OR rolcreaterole OR rolbypassrls OR rolreplication
         OR rolname IN ('pg_read_all_data','pg_write_all_data','pg_read_server_files',
                        'pg_write_server_files','pg_execute_server_program')))
       OR EXISTS (SELECT FROM pg_database WHERE datname = current_database() AND datdba = ANY(reachable)) THEN
        RAISE EXCEPTION 'privileged runtime role';
    END IF;
    IF EXISTS (SELECT FROM pg_namespace WHERE oid = ns AND
               (nspowner = ANY(reachable) OR EXISTS (
                   SELECT FROM aclexplode(nspacl) WHERE grantee = 0 OR grantee = ANY(reachable)))) THEN
        RAISE EXCEPTION 'System schema access';
    END IF;
    IF EXISTS (SELECT FROM pg_class c WHERE c.relnamespace = ns
               AND c.relkind IN ('r','p','v','m','f','S') AND (
                   c.relowner = ANY(reachable) OR EXISTS (
                       SELECT FROM aclexplode(c.relacl) WHERE grantee = 0 OR grantee = ANY(reachable))
                   OR EXISTS (SELECT FROM pg_attribute a CROSS JOIN LATERAL aclexplode(a.attacl) acl
                              WHERE a.attrelid = c.oid AND NOT a.attisdropped
                              AND (acl.grantee = 0 OR acl.grantee = ANY(reachable))))) THEN
        RAISE EXCEPTION 'System relation or column access';
    END IF;
    -- Check every creator, including global defaults that apply to future System objects.
    IF EXISTS (SELECT FROM pg_default_acl d CROSS JOIN LATERAL aclexplode(d.defaclacl) acl
               WHERE d.defaclnamespace IN (0, ns) AND d.defaclobjtype IN ('r','S')
               AND (acl.grantee = 0 OR acl.grantee = ANY(reachable))) THEN
        RAISE EXCEPTION 'System default table or sequence access';
    END IF;
END
$check$;
ROLLBACK;
