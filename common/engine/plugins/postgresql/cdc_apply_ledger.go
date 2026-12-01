package postgresql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/addp/common/engine/plugin"
)

func (p *PostgreSQLPlugin) CheckCDCTarget(ctx context.Context, conn plugin.ConnectionInfo, schema, table string, requireAbsent bool) error {
	dsn, err := p.BuildDSN(conn)
	if err != nil {
		return err
	}
	db, err := sql.Open(p.sqlDriverName(), dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := checkPostgresCDCApplyLedger(ctx, db); err != nil || !requireAbsent {
		return err
	}
	var exists, usable bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_catalog.pg_class c WHERE c.relnamespace=n.oid AND c.relname=$2),
        has_schema_privilege(n.oid,'USAGE') FROM pg_catalog.pg_namespace n WHERE n.nspname=$1`, schema, table).Scan(&exists, &usable); err != nil {
		return err
	}
	if !usable {
		return fmt.Errorf("CDC target schema inaccessible")
	}
	if exists {
		return plugin.ErrCDCTargetExists
	}
	return nil
}

func checkPostgresCDCApplyLedger(ctx context.Context, db *sql.DB) error {
	const name = "addp_transfer.apply_positions"
	var columns, keys string
	var usable bool
	err := db.QueryRowContext(ctx, `SELECT
		array_to_string(ARRAY(SELECT a.attname || ':' || pg_catalog.format_type(a.atttypid,a.atttypmod) || ':' || a.attnotnull::text
			FROM pg_catalog.pg_attribute a WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped ORDER BY a.attnum),'|'),
		array_to_string(ARRAY(SELECT a.attname FROM pg_catalog.pg_index i
			CROSS JOIN LATERAL unnest(i.indkey) WITH ORDINALITY k(num,ord)
			JOIN pg_catalog.pg_attribute a ON a.attrelid=i.indrelid AND a.attnum=k.num
			WHERE i.indrelid=c.oid AND i.indisprimary AND i.indisvalid ORDER BY k.ord), ','),
		has_schema_privilege(n.oid,'USAGE') AND has_table_privilege(c.oid,'SELECT')
			AND has_table_privilege(c.oid,'INSERT') AND has_table_privilege(c.oid,'UPDATE')
		FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
		WHERE n.nspname='addp_transfer' AND c.relname='apply_positions' AND c.relkind='r'`).Scan(&columns, &keys, &usable)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("required PostgreSQL CDC table %s is missing or is not a base table", name)
	}
	if err != nil {
		return fmt.Errorf("inspect PostgreSQL CDC table %s: %w", name, err)
	}
	if !usable {
		return fmt.Errorf("insufficient privileges on PostgreSQL CDC table %s", name)
	}
	const expected = `apply_identity:uuid:true|source_identity:text:true|target_identity:text:true|partition:text:true|position_type:character varying(50):true|position_version:character varying(20):true|next_offset:bigint:true|created_at:timestamp with time zone:true|updated_at:timestamp with time zone:true`
	if columns != expected || keys != "apply_identity,partition" {
		return fmt.Errorf("incompatible columns or primary key on PostgreSQL CDC table %s", name)
	}
	return nil
}
