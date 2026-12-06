package postgresql

import (
	"context"
	"crypto/rand"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/engine/plugin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestIntegrationPostgresCatalogPreciseReadOnly(t *testing.T) {
	db, pg, info := openPostgresPrepareIntegration(t, false)
	defer db.Close()
	ctx := t.Context()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	role, schema := "catalog_reader_"+suffix, "catalog_readonly_"+suffix
	workspace := "workspace_" + suffix
	password := rand.Text()
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`CREATE ROLE "%s" LOGIN PASSWORD '%s'`, role, password)); err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, statement := range []string{
			fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schema),
			fmt.Sprintf(`DROP OWNED BY "%s"`, role),
			fmt.Sprintf(`DROP ROLE "%s"`, role),
		} {
			if _, err := db.ExecContext(ctx, statement); err != nil {
				t.Errorf("cleanup catalog reader fixture: %v", err)
			}
		}
		var remains bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname=$1)
			OR EXISTS (SELECT 1 FROM pg_namespace WHERE nspname IN ($2,$3))`, role, schema, workspace).Scan(&remains); err != nil || remains {
			t.Errorf("catalog reader cleanup not proven: remains=%v error=%v", remains, err)
		}
	}()
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`CREATE SCHEMA "%s";
		CREATE TABLE "%s".source (id bigint PRIMARY KEY, value text);
		CREATE TABLE "%s".other (id bigint, value text);
		GRANT USAGE ON SCHEMA "%s" TO "%s";
		GRANT SELECT ON "%s".source TO "%s"`, schema, schema, schema, schema, role, schema, role)); err != nil {
		t.Fatal(err)
	}
	readerInfo := make(plugin.ConnectionInfo, len(info))
	for key, value := range info {
		readerInfo[key] = value
	}
	readerInfo["user"], readerInfo["password"] = role, password
	dsn, err := pg.BuildDSN(readerInfo)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	readerDB, err := reader.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer readerDB.Close()
	var canRead, canWrite bool
	if err := reader.Raw(`SELECT has_table_privilege(?, 'SELECT'), has_table_privilege(?, 'INSERT,UPDATE,DELETE')`, schema+".source", schema+".source").Row().Scan(&canRead, &canWrite); err != nil || !canRead || canWrite {
		t.Fatalf("reader privileges: read=%v write=%v error=%v", canRead, canWrite, err)
	}
	trace := &preciseCatalogQueryTrace{Interface: logger.Default.LogMode(logger.Silent)}
	exactReader := reader.Session(&gorm.Session{Logger: trace})
	summary, err := pg.getTable(ctx, exactReader, schema, "source")
	if err != nil || summary == nil || summary.Name != "source" || len(summary.Fields) != 0 || len(trace.queries) != 1 || !strings.Contains(trace.queries[0], "t.table_name = 'source'") {
		t.Fatalf("precise source summary=%#v error=%v queries=%v", summary, err, trace.queries)
	}
	path := plugin.TabularItemPath(1, plugin.EngineCatalogTermSchema, schema, "source")
	entry, err := pg.ResolvePath(ctx, readerInfo, path)
	if err != nil || entry == nil || entry.Table == nil || len(entry.Table.Fields) != 0 || len(entry.Table.PrimaryKey) != 0 {
		t.Fatalf("resolve must remain lightweight: entry=%#v error=%v", entry, err)
	}
	fields, err := pg.listColumns(ctx, reader, schema, "source")
	if err != nil || len(fields) != 2 || fields[0].Name != "id" || !fields[0].PrimaryKey || fields[0].Nullable || fields[1].PrimaryKey {
		t.Fatalf("SELECT-only catalog fields lost primary key: fields=%#v error=%v", fields, err)
	}
	facts, err := pg.DescribeEngineCatalogFacts(ctx, readerInfo, path, plugin.EngineCatalogFactsOptions{IncludeIndexes: true, IncludeConstraints: true, IncludePartitioning: true})
	if err != nil || facts == nil || facts.Table == nil || !reflect.DeepEqual(facts.Table.PrimaryKey, []string{"id"}) {
		t.Fatalf("SELECT-only table facts lost stable key: facts=%#v error=%v", facts, err)
	}
	if len(facts.Indexes) != 1 || len(facts.Constraints) != 1 || facts.Constraints[0].ConstraintType != plugin.ConstraintTypePrimaryKey || facts.Partitioning != nil {
		t.Fatalf("SELECT-only relational facts missing: %#v", facts)
	}
	fields, err = pg.listColumns(ctx, reader, schema, "other")
	if err != nil || len(fields) != 0 {
		t.Fatalf("ungranted table columns must remain hidden: fields=%#v error=%v", fields, err)
	}
	for _, table := range []string{"other", "missing"} {
		deniedPath := plugin.TabularItemPath(1, plugin.EngineCatalogTermSchema, schema, table)
		if _, err := pg.ResolvePath(ctx, readerInfo, deniedPath); !plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorNotFound) {
			t.Fatalf("unreadable resolve %s: %v", table, err)
		}
		if _, err := pg.DescribeEngineCatalogFacts(ctx, readerInfo, deniedPath, plugin.EngineCatalogFactsOptions{IncludeIndexes: true, IncludeConstraints: true, IncludePartitioning: true}); !plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorNotFound) {
			t.Fatalf("unreadable facts %s: %v", table, err)
		}
	}
	t.Run("SDX system objects stay in their owning schema", func(t *testing.T) {
		if _, err := db.ExecContext(ctx, `CREATE SCHEMA "`+workspace+`"`); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := db.ExecContext(ctx, `DROP SCHEMA "`+workspace+`" CASCADE`); err != nil {
				t.Errorf("remove isolated workspace: %v", err)
			}
		}()
		if _, err := db.ExecContext(ctx, fmt.Sprintf(`
			CREATE TABLE %[1]s.smregister (id int);
			CREATE TABLE %[2]s.smregister (id int);
			CREATE TABLE %[2]s.smfieldinfo (id int);
			CREATE TABLE %[2]s.smdatasourceinfo (id int);
			CREATE TABLE %[2]s.sm_business (id int);
			GRANT USAGE ON SCHEMA %[2]s TO %[3]s;
			GRANT SELECT ON %[1]s.smregister, %[2]s.smregister, %[2]s.smfieldinfo, %[2]s.sm_business TO %[3]s`,
			schema, workspace, role)); err != nil {
			t.Fatal(err)
		}
		root := plugin.EngineCatalogRootPath(pg.EngineCatalogModel(), 1)
		entries, err := pg.listNamespaces(ctx, reader, root)
		if err != nil {
			t.Fatal(err)
		}
		counts := make(map[string]int)
		for _, entry := range entries {
			if entry.LeafCount != nil {
				counts[entry.Name] = *entry.LeafCount
			}
		}
		if counts[schema] != 2 || counts[workspace] != 1 {
			t.Errorf("business count=%d workspace count=%d, want 2 and 1", counts[schema], counts[workspace])
		}
		for _, sc := range []string{schema, workspace} {
			tables, err := pg.listTables(ctx, reader, sc)
			if err != nil {
				t.Fatal(err)
			}
			names := make([]string, 0, len(tables))
			for _, table := range tables {
				names = append(names, table.Name)
			}
			want := []string{"smregister", "source"}
			if sc == workspace {
				want = []string{"sm_business"}
			}
			if !reflect.DeepEqual(names, want) {
				t.Errorf("%s tables=%v, want %v", sc, names, want)
			}
			target := plugin.TabularItemPath(1, plugin.EngineCatalogTermSchema, sc, "smregister")
			_, resolveErr := pg.ResolvePath(ctx, readerInfo, target)
			_, factsErr := pg.DescribeEngineCatalogFacts(ctx, readerInfo, target, plugin.EngineCatalogFactsOptions{})
			for method, err := range map[string]error{"resolve": resolveErr, "facts": factsErr} {
				if sc == schema && err != nil || sc == workspace && !plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorNotFound) {
					t.Errorf("%s %s.smregister: %v", method, sc, err)
				}
			}
		}
		// The same source catalog through a protocol adapter must use only
		// that engine's system-table declarations, even with all SDX markers.
		adapter := NewProtocolCompatiblePlugin(ProtocolIdentity{
			EngineType:             "test_adapter",
			AdditionalSystemTables: []string{"smfieldinfo"},
		})
		adapterEntries, err := adapter.listNamespaces(ctx, reader, root)
		if err != nil {
			t.Fatal(err)
		}
		var adapterCount int
		for _, entry := range adapterEntries {
			if entry.Name == workspace && entry.LeafCount != nil {
				adapterCount = *entry.LeafCount
			}
		}
		tables, err := adapter.listTables(ctx, reader, workspace)
		if err != nil {
			t.Fatal(err)
		}
		names := make(map[string]bool)
		for _, table := range tables {
			names[table.Name] = true
		}
		if adapterCount != 2 || len(tables) != 2 || !names["sm_business"] || !names["smregister"] {
			t.Fatalf("protocol catalog count=%d tables=%v", adapterCount, names)
		}
		table, err := adapter.getTable(ctx, reader, workspace, "smregister")
		if err != nil || table == nil || table.Name != "smregister" {
			t.Fatalf("protocol exact table=%v error=%v", table, err)
		}
		if _, err := db.ExecContext(ctx, `DROP TABLE "`+workspace+`".smdatasourceinfo`); err != nil {
			t.Fatal(err)
		}
		if detected, err := pg.hasSuperMapSDXSystemTables(ctx, reader, workspace); err != nil || detected {
			t.Fatalf("partial evidence across schemas classified as a workspace: detected=%v err=%v", detected, err)
		}
	})
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`REVOKE USAGE ON SCHEMA "%s" FROM "%s"`, schema, role)); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.ResolvePath(ctx, readerInfo, path); !plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorNotFound) {
		t.Fatalf("schema without USAGE must be hidden: %v", err)
	}
}

type preciseCatalogQueryTrace struct {
	logger.Interface
	queries []string
}

func (l *preciseCatalogQueryTrace) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	query, _ := fc()
	l.queries = append(l.queries, query)
}
