package kingbase

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/addp/common/engine/plugin"
)

// TestIntegrationKingbaseBusinessWindow verifies the provider-level contract
// against the official Kingbase gate. The deterministic unit test above keeps
// the same boundary check available when the gate is not provisioned locally.
func TestIntegrationKingbaseBusinessWindow(t *testing.T) {
	if os.Getenv("ADDP_KINGBASE_INTEGRATION") != "1" {
		t.Skip("set ADDP_KINGBASE_INTEGRATION=1 to run KingbaseES integration test")
	}

	const schemaName = "addp_kingbase_window_gate"
	const tableName = "business_events"
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	p := &Plugin{}
	dsn, err := p.BuildDSN(kingbaseIntegrationConnInfo())
	if err != nil {
		t.Fatalf("BuildDSN() error = %v", err)
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+schemaName+` CASCADE`); err != nil {
		t.Fatalf("drop stale gate schema: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanupCtx, `DROP SCHEMA IF EXISTS `+schemaName+` CASCADE`)
	}()
	if _, err := db.ExecContext(ctx, `CREATE SCHEMA `+schemaName); err != nil {
		t.Fatalf("create gate schema: %v", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE `+schemaName+`.`+tableName+` (id bigint PRIMARY KEY, occurred_at timestamp without time zone NOT NULL)`); err != nil {
		t.Fatalf("create gate table: %v", err)
	}

	var timezone string
	if err := db.QueryRowContext(ctx, `SELECT current_setting('TimeZone')`).Scan(&timezone); err != nil {
		t.Fatalf("read session timezone: %v", err)
	}
	if timezone != "UTC" {
		t.Fatalf("session timezone = %q, want UTC", timezone)
	}

	start := time.Date(2026, time.December, 31, 23, 59, 59, 123456000, time.UTC)
	end := start.Add(2 * time.Microsecond)
	for id, value := range []time.Time{start, end, end.Add(time.Microsecond)} {
		if _, err := db.ExecContext(ctx, `INSERT INTO `+schemaName+`.`+tableName+` (id, occurred_at) VALUES ($1, $2)`, id+1, value); err != nil {
			t.Fatalf("insert boundary row %d: %v", id, err)
		}
	}
	bound, args, err := plugin.BindSQLRuntimeParameters(p.SQLDialect(),
		`SELECT id FROM `+schemaName+`.`+tableName+` WHERE occurred_at >= :window_start AND occurred_at < :window_end ORDER BY id`,
		plugin.QueryOptions{Parameters: map[string]interface{}{"window_start": start, "window_end": end}},
	)
	if err != nil {
		t.Fatalf("bind business window: %v", err)
	}
	rows, err := db.QueryContext(ctx, bound, args...)
	if err != nil {
		t.Fatalf("read business window: %v", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan business window row: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("business window rows: %v", err)
	}
	if len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("business window ids = %#v, want [1]", ids)
	}
}
