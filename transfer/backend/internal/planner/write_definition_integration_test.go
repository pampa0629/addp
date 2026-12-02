package planner

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addp/common/datatype"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/postgresql"
	"github.com/addp/common/format"
	"github.com/addp/transfer/internal/executor"
)

func TestIntegrationPlannerWriteDefinitionBeforeReplace(t *testing.T) {
	if os.Getenv("ADDP_POSTGRES_INTEGRATION") != "1" {
		t.Skip("requires standard PostgreSQL gate")
	}
	ctx := context.Background()
	conn := plannerIntegrationPostgresConnInfo(t)
	pg := &postgresql.PostgreSQLPlugin{}
	db := openPlannerIntegrationPostgres(t, ctx, pg, conn)
	schema := plannerIntegrationPostgresTestSchema(t, ctx, db)
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`CREATE TABLE "%s".source (members integer[]); INSERT INTO "%s".source VALUES (ARRAY[1,2]); CREATE TABLE "%s".target (sentinel text); INSERT INTO "%s".target VALUES ('preserved')`, schema, schema, schema, schema)); err != nil {
		t.Fatal(err)
	}
	var originalOID uint32
	if err := db.QueryRowContext(ctx, `SELECT c.oid FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1 AND c.relname='target'`, schema).Scan(&originalOID); err != nil {
		t.Fatal(err)
	}
	spec := overridableNativeTableSpec()
	spec.Source.Locator = tableLocator(1, schema, "source")
	spec.Target.ParentLocator = schemaLocator(2, schema)
	spec.Target.Name = "target"
	spec.Target.OverridePolicy = ""
	spec.Target.Policy = map[string]interface{}{"apply_mode": "replace"}
	spec.Transforms[0].Fields = []FieldMappingSpec{{Source: "members", Target: "members", TargetType: "array"}}
	caps := pg.Capabilities()
	build, err := BuildTableTransferPlan(spec, StaticEngineResolver{1: {Type: "postgresql", ConnInfo: conn, Capabilities: &caps}, 2: {Type: "postgresql", ConnInfo: conn, Capabilities: &caps}})
	if err != nil {
		t.Fatal(err)
	}
	runner := &executor.TableTransferExecutor{SourceNativeReader: pg, SourceTableSessionProvider: pg, TargetNativePreparer: pg, TargetTableSessionProvider: pg, TargetDeleteProvider: pg}
	if _, err := runner.Execute(ctx, build.Plan); err == nil || !strings.Contains(err.Error(), "array_element_type_unsupported") {
		t.Fatalf("expected pre-effect rejection; got %v", err)
	}
	var sentinel string
	if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT sentinel FROM "%s".target`, schema)).Scan(&sentinel); err != nil || sentinel != "preserved" {
		t.Fatalf("target changed: sentinel=%q err=%v", sentinel, err)
	}
	var sourceCount int
	if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT count(*) FROM "%s".source`, schema)).Scan(&sourceCount); err != nil || sourceCount != 1 {
		t.Fatalf("source changed: %d %v", sourceCount, err)
	}
	report := pg.CheckTableWriteDefinition(engineplugin.TableWriteDefinition{Fields: []engineplugin.TableWriteFieldDefinition{{Target: datatype.FieldInfo{Name: "members", Type: datatype.FieldTypeArray, ElementType: datatype.FieldTypeJSON}}}})
	if report.UnsupportedError() == nil {
		t.Fatal("object array declaration unexpectedly supported")
	}
	if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT sentinel FROM "%s".target`, schema)).Scan(&sentinel); err != nil || sentinel != "preserved" {
		t.Fatalf("pure check changed target: %v", err)
	}
	var finalOID uint32
	if err := db.QueryRowContext(ctx, `SELECT c.oid FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1 AND c.relname='target'`, schema).Scan(&finalOID); err != nil || finalOID != originalOID {
		t.Fatalf("target identity changed: before=%d after=%d error=%v", originalOID, finalOID, err)
	}
}

type delimitedFixtureDirectory struct {
	engineplugin.StoreProvider
	dir string
}

func (f delimitedFixtureDirectory) OpenContent(_ context.Context, _ engineplugin.ConnectionInfo, path engineplugin.EngineCatalogPath, _ engineplugin.ReadOptions) (io.ReadCloser, error) {
	name, err := engineplugin.RequireFileLeafPath(path)
	if err != nil {
		return nil, err
	}
	return os.Open(filepath.Join(f.dir, name))
}

func TestIntegrationPlannerDelimitedHeaderBeforeReplace(t *testing.T) {
	if os.Getenv("ADDP_POSTGRES_INTEGRATION") != "1" {
		t.Skip("run make test-transfer-postgres for real PostgreSQL target replacement")
	}
	ctx := t.Context()
	conn := plannerIntegrationPostgresConnInfo(t)
	pg := &postgresql.PostgreSQLPlugin{}
	db := openPlannerIntegrationPostgres(t, ctx, pg, conn)
	schema := plannerIntegrationPostgresTestSchema(t, ctx, db)
	target := fmt.Sprintf(`"%s".target`, schema)
	if _, err := db.ExecContext(ctx, `CREATE TABLE `+target+` (id integer PRIMARY KEY, label text); INSERT INTO `+target+` VALUES (2,'original B'),(1,'original A')`); err != nil {
		t.Fatal(err)
	}
	readTarget := func() (int64, string) {
		t.Helper()
		var oid int64
		var data string
		if err := db.QueryRowContext(ctx, `SELECT $1::regclass::oid, jsonb_agg(to_jsonb(t) ORDER BY id)::text FROM `+target+` t`, target).Scan(&oid, &data); err != nil {
			t.Fatal(err)
		}
		return oid, data
	}
	originalOID, originalRows := readTarget()
	root := t.TempDir()
	for _, tc := range []struct {
		name             string
		format           format.FormatType
		data, diagnostic string
	}{
		{"empty.csv", format.FormatCSV, "id,,label\n3,1,new\n", "empty table header at column 2"},
		{"duplicate.tsv", format.FormatTSV, "id\tid\n3\t4\n", "duplicate table header at column 2 (first at column 1)"},
		{"valid.csv", format.FormatCSV, "id,label\n3,new\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(root, tc.name), []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			runner, err := executor.NewTableTransferExecutorWithProviders(nil, pg, tc.format, "")
			if err != nil {
				t.Fatal(err)
			}
			runner.SourceContentReader = delimitedFixtureDirectory{dir: root}
			metrics, err := runner.Execute(ctx, executor.TableTransferPlan{BatchSize: 1,
				Source: executor.TableSourcePlan{Kind: executor.TableEndpointEncoded, Path: engineplugin.FileItemPath(1, tc.name), Format: tc.format, Layout: format.LayoutSingle},
				Target: executor.TableTargetPlan{Kind: executor.TableEndpointNative, ConnInfo: conn, Path: engineplugin.TabularItemPath(2, engineplugin.EngineCatalogTermSchema, schema, "target"), DeleteBeforeWrite: true, TableWrite: engineplugin.BatchWriteOptions{Method: "copy"}},
			})
			if tc.diagnostic != "" {
				if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
					t.Fatalf("expected %q, got %v", tc.diagnostic, err)
				}
				oid, rows := readTarget()
				if oid != originalOID || rows != originalRows {
					t.Fatalf("target changed after rejection: oid %d -> %d, rows %s -> %s", originalOID, oid, originalRows, rows)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			oid, rows := readTarget()
			if metrics.RecordsWritten != 1 || oid == originalOID || rows != `[{"id": 3, "label": "new"}]` {
				t.Fatalf("valid replacement: written=%d oid=%d rows=%s", metrics.RecordsWritten, oid, rows)
			}
		})
	}
}
