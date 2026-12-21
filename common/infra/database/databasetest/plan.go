// Package databasetest contains fixtures for isolated database tests.
package databasetest

import (
	"strings"
	"testing"

	"github.com/addp/common/infra/database"
	"gorm.io/gorm"
)

// Select captures the first matching bound query from a test-owned GORM
// handle. EXPLAIN is run only after the application query has finished.
type Select struct {
	SQL  string
	Args []any
}

func (s *Select) Capture(tx *gorm.DB, fragment string) {
	if s.SQL != "" || tx.Error != nil {
		return
	}
	query := tx.Statement.SQL.String()
	if strings.Contains(query, fragment) {
		s.SQL = query
		s.Args = append([]any(nil), tx.Statement.Vars...)
	}
}

// Explain records optimizer output, not a fixed choice of index. Tiny fixtures
// can legitimately lead to different plans than a populated production store.
func (s Select) Explain(t testing.TB, db *gorm.DB, label string) {
	t.Helper()
	if s.SQL == "" || !database.IsOceanBase(db) {
		t.Fatalf("%s: missing query or wrong database", label)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := pool.QueryContext(t.Context(), "EXPLAIN "+s.SQL, s.Args...)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line)
		plan.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), "TABLE ") {
		t.Fatalf("%s: no table operation in %s", label, plan.String())
	}
	t.Logf("plan=%s\n%s", label, plan.String())
}

func RequireIndex(t testing.TB, db *gorm.DB, table, index, columns string) {
	t.Helper()
	var names []string
	err := db.Raw(`SELECT COLUMN_NAME FROM information_schema.STATISTICS
 WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND INDEX_NAME=? ORDER BY SEQ_IN_INDEX`, table, index).Scan(&names).Error
	if err != nil || strings.Join(names, ",") != columns {
		t.Fatalf("%s.%s expected columns %s, got %v: %v", table, index, columns, names, err)
	}
	t.Logf("index=%s.%s columns=%s", table, index, columns)
}
