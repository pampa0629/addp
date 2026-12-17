package schema_test

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	"gorm.io/gorm"
)

// Compare only structural attributes. Cardinalities, object IDs and the current
// auto-increment counter legitimately change between installations.
type catalogColumn struct {
	Name, Type, Definition, Nullable      string
	Default, Collation, Expression, Extra sql.NullString
	Length, Precision                     sql.NullInt64
}

type catalogIndex struct {
	Unique  bool
	Columns []string
}

type catalogTable struct {
	Columns []catalogColumn
	Indexes map[string]catalogIndex
}

func readCatalog(db *gorm.DB, table string) (catalogTable, error) {
	result := catalogTable{Indexes: make(map[string]catalogIndex)}
	m := db.Migrator()
	if m.CurrentDatabase() != "common" || !m.HasTable(table) {
		return result, fmt.Errorf("Migrator cannot see common.%s", table)
	}
	rows, err := db.Raw(`SELECT column_name,data_type,column_type,is_nullable,extra,
		column_default,collation_name,generation_expression,character_maximum_length,datetime_precision
		FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=?
		ORDER BY ordinal_position`, table).Rows()
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var c catalogColumn
		if err := rows.Scan(&c.Name, &c.Type, &c.Definition, &c.Nullable, &c.Extra,
			&c.Default, &c.Collation, &c.Expression, &c.Length, &c.Precision); err != nil {
			return result, err
		}
		result.Columns = append(result.Columns, c)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	cols, err := m.ColumnTypes(table)
	if err != nil {
		return result, err
	}
	if len(cols) == 0 || len(cols) != len(result.Columns) {
		return result, fmt.Errorf("%s column count: GORM=%d catalog=%d", table, len(cols), len(result.Columns))
	}
	for i, col := range cols {
		c := result.Columns[i]
		nullable, ok := col.Nullable()
		definition, typed := col.ColumnType()
		if col.Name() != c.Name || !strings.EqualFold(col.DatabaseTypeName(), c.Type) ||
			!typed || definition != c.Definition || !ok || nullable != (c.Nullable == "YES") {
			return result, fmt.Errorf("%s column %d disagrees with Migrator: %+v", table, i, c)
		}
		if value, present := col.DefaultValue(); present != c.Default.Valid || (present && value != c.Default.String && "'"+value+"'" != c.Default.String) {
			return result, fmt.Errorf("%s.%s default mismatch: Migrator=%q/%t, catalog=%v", table, c.Name, value, present, c.Default)
		}
		if length, valid := col.Length(); c.Length.Valid && (!valid || length != c.Length.Int64) {
			return result, fmt.Errorf("%s.%s length mismatch", table, c.Name)
		}
		if precision, _, valid := col.DecimalSize(); c.Precision.Valid && (!valid || precision != c.Precision.Int64) {
			return result, fmt.Errorf("%s.%s fractional precision mismatch", table, c.Name)
		}
	}
	rows, err = db.Raw(`SELECT index_name,non_unique,seq_in_index,column_name
		FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name=?
		ORDER BY index_name,seq_in_index`, table).Rows()
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, column string
		var nonUnique, position int
		if err := rows.Scan(&name, &nonUnique, &position, &column); err != nil {
			return result, err
		}
		idx := result.Indexes[name]
		if position != len(idx.Columns)+1 || (position > 1 && idx.Unique != (nonUnique == 0)) {
			return result, fmt.Errorf("inconsistent index metadata for %s.%s at %d", table, name, position)
		}
		idx.Unique = nonUnique == 0
		idx.Columns = append(idx.Columns, column)
		result.Indexes[name] = idx
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	indexes, err := m.GetIndexes(table)
	if err != nil {
		return result, err
	}
	if len(indexes) == 0 || len(indexes) != len(result.Indexes) {
		return result, fmt.Errorf("%s index count: GORM=%d catalog=%d", table, len(indexes), len(result.Indexes))
	}
	for _, index := range indexes {
		idx, found := result.Indexes[index.Name()]
		unique, ok := index.Unique()
		if !found || index.Table() != table || !ok || unique != idx.Unique || !slices.Equal(index.Columns(), idx.Columns) {
			return result, fmt.Errorf("%s.%s differs from Migrator: %+v", table, index.Name(), idx)
		}
	}
	return result, nil
}

func commonCatalog(t *testing.T, db *gorm.DB) map[string]catalogTable {
	t.Helper()
	tables := make(map[string]catalogTable)
	for _, name := range []string{"startup_schema_revision", "task_executions", "execution_events", "background_runtime_heartbeats"} {
		table, err := readCatalog(db, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		tables[name] = table
	}
	for _, check := range []struct {
		table, index string
		unique       bool
		columns      []string
	}{
		{"task_executions", "uq_cleanup_parent_owner", true, []string{"cleanup_parent_id", "module"}},
		{"task_executions", "idx_task_executions_running_lease", false, []string{"module", "execution_boundary", "status", "lease_expires_at", "id"}},
		{"execution_events", "idx_execution_events_cursor", false, []string{"tenant_id", "execution_id", "id"}},
		{"background_runtime_heartbeats", "idx_background_runtime_identity", false, []string{"module", "role", "runtime_name"}},
	} {
		if idx := tables[check.table].Indexes[check.index]; idx.Unique != check.unique || !slices.Equal(idx.Columns, check.columns) {
			t.Fatalf("%s.%s unexpected index %+v", check.table, check.index, idx)
		}
	}
	task := tables["task_executions"]
	if !slices.ContainsFunc(task.Columns, func(c catalogColumn) bool {
		return c.Name == "cleanup_parent_id" && strings.Contains(strings.ToLower(c.Expression.String), "parent_execution_id")
	}) ||
		!slices.ContainsFunc(task.Columns, func(c catalogColumn) bool {
			return c.Name == "lease_expires_at" && c.Precision.Int64 == 6 && c.Nullable == "YES"
		}) {
		t.Fatal("missing generated cleanup parent or nullable microsecond lease")
	}
	return tables
}

// Common first supported the MySQL dialect at v3. Use a separate probe owner
// for a real two-revision migration without inventing a historical Common v2.
func TestOceanBaseSchemaDiscovery(t *testing.T) {
	if oceanBaseCommonPhase(t) != "discovery" {
		t.Fatal("expected discovery phase")
	}
	if runtimeCredentialsPresent() {
		t.Fatal("deployment received runtime credentials")
	}
	var nodes []*gorm.DB
	for _, host := range commonHosts(t) {
		t.Setenv("ADDP_MYSQL_HOST", host)
		db, err := bootstrap.OpenPlatformInstallation(database.Config{}, "common")
		nodes = append(nodes, checkOceanBaseCommonConnection(t, db, err))
	}
	before := commonCatalog(t, nodes[0])
	if err := schema.InitializeCommon(nodes[1]); err != nil {
		t.Fatal(err)
	}
	for i, node := range nodes {
		if err := schema.Require(node, "common", schema.CommonVersion); err != nil {
			t.Fatal(err)
		}
		for name, got := range commonCatalog(t, node) {
			if !reflect.DeepEqual(got, before[name]) {
				t.Fatalf("node %d common.%s changed after repeat installation: %+v vs %+v", i, name, got, before[name])
			}
		}
	}
	t.Log("repeated InitializeCommon on node 2; four Common tables agree on all three nodes")
	checkUpgrade(t, nodes)
}

const (
	probe         = "ob_schema_probe"
	clean         = "ob_schema_clean"
	revisionIndex = "uq_probe_revision"
)

func checkUpgrade(t *testing.T, nodes []*gorm.DB) {
	t.Helper()
	first, second, third := nodes[0], nodes[1], nodes[2]
	err := schema.MigrateMySQL(first, probe, 1, func(db *gorm.DB) error {
		return db.Exec("CREATE TABLE ob_schema_probe (id BIGINT PRIMARY KEY, label VARCHAR(32) NOT NULL)").Error
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Exec("INSERT INTO ob_schema_probe VALUES(71,'升级前')").Error; err != nil {
		t.Fatal(err)
	}
	if err := first.Exec(`CREATE TABLE ob_schema_clean (id BIGINT PRIMARY KEY, label VARCHAR(32) NOT NULL,
		revision INT NOT NULL DEFAULT 7, UNIQUE KEY uq_probe_revision (label,revision))`).Error; err != nil {
		t.Fatal(err)
	}
	want, err := readCatalog(first, clean)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyProbe(want); err != nil {
		t.Fatal(err)
	}
	verify := func(db *gorm.DB) error {
		got, err := readCatalog(db, probe)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("upgraded schema differs from fresh installation: %+v vs %+v", got, want)
		}
		return nil
	}
	interrupted := errors.New("interrupted after ADD COLUMN")
	apply := func(db *gorm.DB) error {
		if !db.Migrator().HasColumn(probe, "revision") {
			if err := db.Exec("ALTER TABLE ob_schema_probe ADD COLUMN revision INT NOT NULL DEFAULT 7").Error; err != nil {
				return err
			}
			return interrupted
		}
		return db.Exec("CREATE UNIQUE INDEX uq_probe_revision ON ob_schema_probe (label,revision)").Error
	}
	if err := schema.MigrateMySQLVerified(second, probe, 2, apply, verify); !errors.Is(err, interrupted) {
		t.Fatalf("missing DDL interruption: %v", err)
	}
	for i, node := range nodes {
		var version, pending, revision int
		if err := node.Raw("SELECT version,pending_version FROM startup_schema_revision WHERE owner=?", probe).Row().Scan(&version, &pending); err != nil || version != 1 || pending != 2 {
			t.Fatalf("node %d revision %d/%d: %v", i, version, pending, err)
		}
		for _, v := range []int64{1, 2} {
			if err := schema.RequireMySQL(node, probe, v); err == nil || !strings.Contains(err.Error(), "unfinished MySQL migration to version 2") {
				t.Fatalf("node %d version %d pending check: %v", i, v, err)
			}
		}
		part, err := readCatalog(node, probe)
		if err != nil || len(part.Columns) != 3 || len(part.Indexes) != 1 || !node.Migrator().HasColumn(probe, "revision") || node.Migrator().HasIndex(probe, revisionIndex) {
			t.Fatalf("node %d unexpected interrupted structure %+v: %v", i, part, err)
		}
		if err := node.Raw("SELECT revision FROM ob_schema_probe WHERE id=71 AND label='升级前'").Row().Scan(&revision); err != nil || revision != 7 {
			t.Fatalf("node %d preexisting row default %d: %v", i, revision, err)
		}
	}
	t.Log("v1/pending 2 visible on all nodes after ADD COLUMN; both worker versions refused")
	if err := schema.MigrateMySQLVerified(third, probe, 2, apply, verify); err != nil {
		t.Fatal(err)
	}
	noDDL := func(*gorm.DB) error { return errors.New("repeated upgrade ran DDL") }
	if err := schema.MigrateMySQLVerified(first, probe, 2, noDDL, verify); err != nil {
		t.Fatal(err)
	}
	for i, node := range nodes {
		if err := schema.RequireMySQL(node, probe, 2); err != nil {
			t.Fatal(err)
		}
		if err := verify(node); err != nil || !node.Migrator().HasIndex(probe, revisionIndex) {
			t.Fatalf("node %d final index: %v", i, err)
		}
	}
	t.Log("resumed via node 3, v2/0 and fresh-install metadata match on all nodes")
	// A current version with a lost index must not pass on revision alone.
	if err := third.Exec("DROP INDEX uq_probe_revision ON ob_schema_probe").Error; err != nil {
		t.Fatal(err)
	}
	err = schema.MigrateMySQLVerified(first, probe, 2, noDDL, verify)
	if err == nil || !strings.Contains(err.Error(), "upgraded schema differs") {
		t.Fatalf("missing index was not detected: %v", err)
	}
	for i, node := range nodes {
		if err := schema.RequireMySQL(node, probe, 2); err == nil || !strings.Contains(err.Error(), "unfinished MySQL migration to version 2") {
			t.Fatalf("node %d accepted drift: %v", i, err)
		}
	}
	if err := schema.MigrateMySQLVerified(second, probe, 2, apply, verify); err != nil {
		t.Fatal(err)
	}
	for i, node := range nodes {
		if err := schema.RequireMySQL(node, probe, 2); err != nil {
			t.Fatal(err)
		}
		if err := verify(node); err != nil {
			t.Fatal(err)
		}
		var revision int
		if err := node.Raw("SELECT revision FROM ob_schema_probe WHERE id=71 AND label='升级前'").Row().Scan(&revision); err != nil || revision != 7 {
			t.Fatalf("node %d lost upgraded row %d: %v", i, revision, err)
		}
	}
	t.Log("missing index marked v2 pending; repair preserved the original row and matched fresh DDL")
	if err := first.Exec("DROP TABLE ob_schema_probe, ob_schema_clean").Error; err != nil {
		t.Fatal(err)
	}
	if err := first.Exec("DELETE FROM startup_schema_revision WHERE owner=?", probe).Error; err != nil {
		t.Fatal(err)
	}
}

func verifyProbe(table catalogTable) error {
	if len(table.Columns) != 3 || table.Columns[0].Name != "id" || table.Columns[0].Type != "bigint" ||
		table.Columns[1].Name != "label" || table.Columns[1].Type != "varchar" || table.Columns[1].Length.Int64 != 32 ||
		table.Columns[2].Name != "revision" || table.Columns[2].Type != "int" || table.Columns[2].Nullable != "NO" || table.Columns[2].Default.String != "7" {
		return fmt.Errorf("unexpected upgrade columns: %+v", table.Columns)
	}
	if pk := table.Indexes["PRIMARY"]; !pk.Unique || !slices.Equal(pk.Columns, []string{"id"}) || len(table.Indexes) != 2 {
		return fmt.Errorf("unexpected primary key or index count: %+v", table.Indexes)
	}
	idx := table.Indexes[revisionIndex]
	if !idx.Unique || !slices.Equal(idx.Columns, []string{"label", "revision"}) {
		return fmt.Errorf("unexpected %s: %+v", revisionIndex, idx)
	}
	return nil
}
