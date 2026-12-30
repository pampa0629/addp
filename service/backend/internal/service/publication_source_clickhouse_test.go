package service

import (
	"testing"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/service/internal/models"
)

func TestClickHouseTableServiceUsesDatabaseCatalogNamespace(t *testing.T) {
	if got := sourceCatalogNamespaceTerm("clickhouse"); got != plugin.EngineCatalogTermDatabase {
		t.Fatalf("ClickHouse source namespace = %q, want %q", got, plugin.EngineCatalogTermDatabase)
	}
	if got := sourceCatalogNamespaceTerm("postgresql"); got != plugin.EngineCatalogTermSchema {
		t.Fatalf("PostgreSQL source namespace = %q, want %q", got, plugin.EngineCatalogTermSchema)
	}
}

func TestQuerySourceClickHouseUsesFrozenDatabaseTablePath(t *testing.T) {
	q := &models.QueryService{
		ID:             53,
		SourceRevision: "revision-53",
		ConfigType:     "table",
		EngineID:       func() *uint { v := uint(40); return &v }(),
		SchemaName:     "business",
		TargetTable:    "sales_data",
		ServiceName:    "clickhouse-item-53",
		DataConfig: models.JSONB{
			models.QueryServiceSourceSnapshotKey: map[string]any{
				"source":              map[string]any{"item_id": 53, "item_fingerprint": "item-53"},
				"source_engine_type":  "clickhouse",
				"dependency_hash":     "dependency-53",
				"captured_at":         "2026-12-30T00:00:00Z",
				"verification_status": "verified",
				"table": map[string]any{"name": "sales_data", "fields": []any{
					map[string]any{"name": "id", "type": "bigint", "nullable": false, "primary_key": true},
				}},
			},
			"allowed_fields": []string{"id"},
		},
		Protocols: models.JSONB{"rest_api": map[string]any{"enabled": true}},
	}

	source, err := querySource(q)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := source.Target.StringPath(), "business/sales_data"; got != want {
		t.Fatalf("ClickHouse source target = %q, want %q", got, want)
	}
	if source.Target.Segments[1].Term != plugin.EngineCatalogTermDatabase {
		t.Fatalf("ClickHouse source term = %q, want %q", source.Target.Segments[1].Term, plugin.EngineCatalogTermDatabase)
	}
	if source.ItemID != 53 || source.Revision != "revision-53" {
		t.Fatalf("source identity = %#v", source)
	}
	if source.DefinitionHash == "" {
		t.Fatal("ClickHouse source definition hash is empty")
	}
}

func TestQuerySourceRejectsClickHouseSnapshotWithoutEngineType(t *testing.T) {
	q := &models.QueryService{
		ID:             53,
		SourceRevision: "revision-53",
		ConfigType:     "table",
		EngineID:       func() *uint { v := uint(40); return &v }(),
		SchemaName:     "business",
		TargetTable:    "sales_data",
		ServiceName:    "clickhouse-item-53",
		DataConfig: models.JSONB{models.QueryServiceSourceSnapshotKey: map[string]any{
			"source":              map[string]any{"item_id": 53, "item_fingerprint": "item-53"},
			"dependency_hash":     "dependency-53",
			"captured_at":         "2026-12-30T00:00:00Z",
			"verification_status": "verified",
		}},
	}
	source, err := querySource(q)
	if err != nil {
		t.Fatal(err)
	}
	if got := source.Target.Segments[1].Term; got != plugin.EngineCatalogTermSchema {
		t.Fatalf("legacy snapshot namespace = %q, want schema fallback", got)
	}
}
