package service

import (
	"testing"

	"github.com/addp/common/engine/plugin"
)

func TestClickHouseTableServiceUsesDatabaseCatalogNamespace(t *testing.T) {
	if got := sourceCatalogNamespaceTerm("clickhouse"); got != plugin.EngineCatalogTermDatabase {
		t.Fatalf("ClickHouse source namespace = %q, want %q", got, plugin.EngineCatalogTermDatabase)
	}
	if got := sourceCatalogNamespaceTerm("postgresql"); got != plugin.EngineCatalogTermSchema {
		t.Fatalf("PostgreSQL source namespace = %q, want %q", got, plugin.EngineCatalogTermSchema)
	}
}
