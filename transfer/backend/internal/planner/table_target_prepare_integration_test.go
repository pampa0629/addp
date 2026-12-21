package planner

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"testing"

	plugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/postgresql"
	"github.com/addp/transfer/internal/executor"
)

func TestIntegrationPlannerTargetPreparationOutcomes(t *testing.T) {
	if os.Getenv("ADDP_POSTGRES_INTEGRATION") != "1" {
		t.Skip("run make test-transfer-postgres for real PostgreSQL target preparation")
	}
	ctx := t.Context()
	conn := plannerIntegrationPostgresConnInfo(t)
	db := openPlannerIntegrationPostgres(t, ctx, &postgresql.PostgreSQLPlugin{}, conn)
	schema := plannerIntegrationPostgresTestSchema(t, ctx, db)
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`CREATE TABLE "%[1]s".source (id bigint); INSERT INTO "%[1]s".source VALUES (1),(2)`, schema)); err != nil {
		t.Fatal(err)
	}
	var previousOID int64
	for _, step := range []struct {
		name        string
		replace     bool
		disposition plugin.TableTargetDisposition
		rows        int
	}{
		{"first create", true, plugin.TableTargetCreated, 2},
		{"replace existing", true, plugin.TableTargetRecreated, 2},
		{"append existing", false, plugin.TableTargetReused, 4},
	} {
		t.Run(step.name, func(t *testing.T) {
			pipeline, err := executor.NewTableTransferExecutor("postgresql", "postgresql", "", "")
			if err != nil {
				t.Fatal(err)
			}
			metrics, err := pipeline.Execute(ctx, executor.TableTransferPlan{
				Source: executor.TableSourcePlan{Kind: executor.TableEndpointNative, ConnInfo: conn, Path: plugin.TabularItemPath(1, plugin.EngineCatalogTermSchema, schema, "source")},
				Target: executor.TableTargetPlan{Kind: executor.TableEndpointNative, ConnInfo: conn, Path: plugin.TabularItemPath(1, plugin.EngineCatalogTermSchema, schema, "target"), DeleteBeforeWrite: step.replace, TableWrite: plugin.BatchWriteOptions{Method: "copy"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if metrics.TargetPreparation.Disposition != step.disposition || metrics.RecordsWritten != 2 {
				t.Fatalf("target operation was not preserved: %+v", metrics)
			}
			if metrics.TargetCreatedAndCommitted != (step.disposition == plugin.TableTargetCreated) {
				t.Fatalf("created-table commit evidence was lost or inferred from replace/append: %s", step.disposition)
			}
			if metrics.SourceReadSet == nil || len(metrics.SourceReadSet.Paths) != 1 || metrics.SourceReadSet.Paths[0].Segments[2].Name != "source" {
				t.Fatalf("actual PG cursor source evidence was lost: %+v", metrics.SourceReadSet)
			}
			var count int
			if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT count(*) FROM "%s".target`, schema)).Scan(&count); err != nil || count != step.rows {
				t.Fatalf("actual rows=%d want=%d error=%v", count, step.rows, err)
			}
			var oid int64
			if err := db.QueryRowContext(ctx, "SELECT $1::regclass::oid", fmt.Sprintf(`"%s".target`, schema)).Scan(&oid); err != nil {
				t.Fatal(err)
			}
			if step.disposition == plugin.TableTargetRecreated && oid == previousOID {
				t.Fatal("replace stopped rebuilding the table")
			}
			if step.disposition == plugin.TableTargetReused && oid != previousOID {
				t.Fatal("append rebuilt the table")
			}
			previousOID = oid
		})
	}

	for _, method := range []string{"copy", "insert"} {
		t.Run("withdraw after first uncommitted batch "+method, func(t *testing.T) {
			pipeline, err := executor.NewTableTransferExecutor("postgresql", "postgresql", "", "")
			if err != nil {
				t.Fatal(err)
			}
			path := plugin.TabularItemPath(1, "schema", schema, "target")
			var native string
			if err := db.QueryRowContext(ctx, `SELECT concat_ws('/',(pg_control_system()).system_identifier,d.oid,n.oid,c.oid)
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace JOIN pg_database d ON d.datname=current_database()
 WHERE n.nspname=$1 AND c.relname='target'`, schema).Scan(&native); err != nil {
				t.Fatal(err)
			}
			denied := errors.New("insert grant revoked")
			batches := 0
			guarded := plugin.WithBoundedWrite(ctx, &plugin.BoundedWrite{Target: path, Version: 1, Mode: "append", OriginalDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(native))), Recheck: func(context.Context) error {
				if batches > 0 {
					return denied
				}
				return nil
			}})
			metrics, err := pipeline.Execute(guarded, executor.TableTransferPlan{
				Source:    executor.TableSourcePlan{Kind: executor.TableEndpointNative, ConnInfo: conn, Path: plugin.TabularItemPath(1, "schema", schema, "source")},
				Target:    executor.TableTargetPlan{Kind: executor.TableEndpointNative, ConnInfo: conn, Path: path, EngineVersion: 1, TableWrite: plugin.BatchWriteOptions{Method: method}},
				BatchSize: 1, ProgressCallback: func(ctx context.Context, p executor.TableProgressEvent) error {
					batches++
					if p.Final || p.CommitMarker != nil {
						t.Error("uncommitted progress published")
					}
					return nil
				},
			})
			if !errors.Is(err, denied) || batches != 1 || metrics == nil || metrics.RecordsRead != 1 || metrics.TargetCreatedAndCommitted {
				t.Fatal("unexpected cancellation", batches, metrics, err)
			}
			var count int
			if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT count(*) FROM "%s".target`, schema)).Scan(&count); err != nil || count != 4 {
				t.Fatal("rolled back rows changed", count, err)
			}
		})
	}
}
