package postgis

import (
	"context"
	"errors"

	"github.com/addp/common/dbbridge"
	"github.com/addp/common/models"
	"github.com/jackc/pgx/v5"
)

var ErrDelegation = errors.New("PostGIS table read delegation failed")
var ErrBinding = errors.New("PostGIS source requires a read-only login")

type Delegation struct {
	ProvisionUser, ProvisionPassword string
}

type TableRead func(context.Context, *models.Engine, Delegation, string, string, string) error

// EnsureTableRead checks the actual store login against the bound source. Only
// a dedicated delegation login may invoke the source owner's scoped function.
func EnsureTableRead(ctx context.Context, source *models.Engine, store Delegation, schema, table, reader string) error {
	db, err := dbbridge.GetOrCreatePool(source, dbbridge.DefaultPoolConfig())
	if err != nil {
		return err
	}
	var readable, writable bool
	err = db.WithContext(ctx).Raw(`
		SELECT has_table_privilege(r.oid, c.oid, 'SELECT')
		       AND has_schema_privilege(r.oid, n.oid, 'USAGE')
		       AND has_database_privilege(r.oid, current_database(), 'CONNECT'),
		       has_table_privilege(r.oid, c.oid, 'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
		       OR has_any_column_privilege(r.oid, c.oid, 'INSERT,UPDATE,REFERENCES')
		       OR r.rolsuper OR r.rolcreaterole OR pg_has_role(r.oid, c.relowner, 'MEMBER')
		FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		CROSS JOIN pg_catalog.pg_roles r
		WHERE n.nspname = ? AND c.relname = ? AND r.rolname = ?
		  AND c.relkind = 'r' AND NOT c.relrowsecurity
		  AND NOT EXISTS (SELECT FROM pg_catalog.pg_inherits WHERE inhparent = c.oid)
		  AND EXISTS (
		      SELECT FROM pg_catalog.pg_attribute a
		      JOIN pg_catalog.pg_type t ON t.oid = a.atttypid
		      JOIN pg_catalog.pg_depend d ON d.objid = t.oid AND d.classid = 'pg_type'::regclass AND d.deptype = 'e'
		      JOIN pg_catalog.pg_extension e ON e.oid = d.refobjid AND d.refclassid = 'pg_extension'::regclass
		      WHERE e.extname = 'postgis' AND t.typname IN ('geometry','geography')
		        AND a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		  )`, schema, table, reader).Row().Scan(&readable, &writable)
	if err != nil {
		return err
	}
	if writable {
		return ErrBinding
	}
	if readable {
		return nil
	}
	if store.ProvisionUser == "" || store.ProvisionUser == reader {
		return ErrDelegation
	}
	dsn, err := dbbridge.BuildDSN(source)
	if err != nil {
		return err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return errors.New("invalid PostgreSQL source configuration")
	}
	cfg.User, cfg.Password = store.ProvisionUser, store.ProvisionPassword
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return ErrDelegation
	}
	defer conn.Close(ctx)
	fn := pgx.Identifier{store.ProvisionUser, "ensure_table_read"}.Sanitize()
	_, err = conn.Exec(ctx, "SELECT "+fn+"($1,$2,$3)", schema, table, reader)
	if err != nil {
		return errors.Join(ErrDelegation, err)
	}
	return nil
}
