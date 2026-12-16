package execution

import (
	"reflect"
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Compile the actual GORM predicates without dialing a server. JSON paths and
// values must remain separately bound, including nested paths and quotes.
func TestExecutionQuerySQL(t *testing.T) {
	for _, tc := range []struct {
		driver             gorm.Dialector
		path, guard, match string
	}{
		{mysql.New(mysql.Config{SkipInitializeWithVersion: true}), "$.receipt.id", "JSON_TYPE(JSON_EXTRACT(execution_config, ?)) = 'STRING'", "CAST(JSON_UNQUOTE(JSON_EXTRACT(execution_config, ?)) AS BINARY) IN (?,?)"},
		{postgres.Open(""), "receipt.id", "jsonb_typeof(execution_config #> string_to_array($1, '.')) = 'string'", "execution_config #>> string_to_array($2, '.') IN ($3,$4)"},
	} {
		t.Run(tc.driver.Name(), func(t *testing.T) {
			db, err := gorm.Open(tc.driver, &gorm.Config{DisableAutomaticPing: true, DryRun: true, Logger: logger.Discard})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			stmt := WithConfigString(db.Model(&TaskExecution{}), "receipt.id", "中文'?", "null").Find(&[]TaskExecution{})
			sql := stmt.Statement.SQL.String()
			if stmt.Error != nil || !strings.Contains(sql, tc.guard+" AND "+tc.match) || !reflect.DeepEqual(stmt.Statement.Vars, []any{tc.path, tc.path, "中文'?", "null"}) {
				t.Fatalf("predicate %s vars %v err=%v", sql, stmt.Statement.Vars, stmt.Error)
			}
			condition := WithoutContinuousMetadataSQL(db)
			guard := "jsonb_exists(metadata, 'continuous')"
			if db.Dialector.Name() == "mysql" {
				guard = "JSON_TYPE(JSON_EXTRACT(metadata, '$.continuous'))"
			}
			if !strings.Contains(condition, guard) {
				t.Fatalf("unexpected mode predicate %q", condition)
			}
			// Capture the production date and read-scope predicates before the
			// dry-run row callback. The SQLite result fixture has no INTERVAL syntax.
			var trend string
			var args []any
			if err := db.Callback().Row().Before("gorm:row").Register("test:trend-sql", func(q *gorm.DB) {
				trend = q.Statement.SQL.String()
				args = q.Statement.Vars
			}); err != nil {
				t.Fatal(err)
			}
			ctx := WithReadScopes(t.Context(), []ReadScope{{Module: ModuleMeta, TenantID: 7, PrincipalID: 19, Grants: []ReadGrant{{TaskType: TaskTypeScan, OwnAdHoc: true}}}})
			_, err = NewTaskExecutionRepository(db).GetTrendData(ctx, 7, ModuleMeta, 14)
			cutoff := "NOW() - INTERVAL '1 day' * $2"
			if tc.driver.Name() == "mysql" {
				cutoff = "DATE_SUB(NOW(6), INTERVAL ? DAY)"
			}
			if err != gorm.ErrDryRunModeUnsupported || !strings.Contains(trend, cutoff) ||
				!strings.Contains(trend, "GROUP BY DATE(created_at)") || !strings.Contains(trend, "source_task_id IS NULL AND triggered_by =") ||
				!reflect.DeepEqual(args, []any{7, 14, ModuleMeta, ModuleMeta, 7, ModuleMeta, TaskTypeScan, int64(19)}) {
				t.Fatalf("trend query %s vars=%v error=%v", trend, args, err)
			}
		})
	}
}

func testConfigStringTypes(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, tc := range []struct {
		metadata any
		absent   bool
	}{
		{nil, true}, {`{}`, true}, {`{"continuous":null}`, false}, {`{"continuous":{}}`, false},
	} {
		source := "(SELECT ? AS metadata) AS sample"
		if db.Dialector.Name() == "postgres" {
			source = "(SELECT CAST(? AS jsonb) AS metadata) AS sample"
		}
		var count int64
		err := db.Table(source, tc.metadata).Where(WithoutContinuousMetadataSQL(db)).Count(&count).Error
		if err != nil || (count == 1) != tc.absent {
			t.Errorf("metadata %v: count=%d, want absent=%v, err=%v", tc.metadata, count, tc.absent, err)
		}
	}
	for _, tc := range []struct {
		literal, value string
		match          bool
	}{
		{`"[1]"`, "[1]", true}, {`[1]`, "[1]", false}, {`{}`, "{}", false},
		{`"null"`, "null", true}, {`null`, "null", false},
		{`"7"`, "7", true}, {`7`, "7", false}, {`true`, "true", false},
		{`"中文A"`, "中文a", false}, {`"中文A "`, "中文A", false},
		{`"中文'?"`, "中文'?", true},
	} {
		raw := `{"receipt":{"id":` + tc.literal + `}}`
		source := "(SELECT ? AS execution_config) AS sample"
		if db.Dialector.Name() == "postgres" {
			source = "(SELECT CAST(? AS jsonb) AS execution_config) AS sample"
		}
		var count int64
		err := WithConfigString(db.Table(source, raw), "receipt.id", tc.value).Count(&count).Error
		if err != nil || (count == 1) != tc.match {
			t.Errorf("JSON %s filter %q: count=%d, want match=%v, err=%v", tc.literal, tc.value, count, tc.match, err)
		}
	}
}
