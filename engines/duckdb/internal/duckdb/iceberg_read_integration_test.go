package duckdb

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/addp/common/models"
)

func TestIcebergSnapshotReads(t *testing.T) {
	raw := os.Getenv("ADDP_ICEBERG_READ_RECEIPT")
	if raw == "" {
		t.Skip("run make test-common-iceberg-rest")
	}
	var versions struct {
		First, Last   int64
		Metadata      string
		FirstMetadata string `json:"first_metadata"`
	}
	if err := json.Unmarshal([]byte(raw), &versions); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if os.Getenv("DUCKDB_EXTENSION_DIRECTORY") == "" {
		dir := t.TempDir()
		platform, err := CurrentPlatform(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = PrepareRequiredExtensions(ctx, http.DefaultClient, OfficialExtensionRepository, platform, dir); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DUCKDB_EXTENSION_DIRECTORY", dir)
	}
	db, err := OpenDB()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	engine := models.Engine{ID: 1, EngineType: "minio", ConnectionInfo: models.ConnectionInfo{"endpoint": os.Getenv("ADDP_ICEBERG_MINIO_ENDPOINT"), "access_key": os.Getenv("MINIO_ROOT_USER"), "secret_key": os.Getenv("MINIO_ROOT_PASSWORD")}}
	if err := MountObjectStorage(ctx, conn, engine); err != nil {
		t.Fatal(err)
	}
	for _, extension := range []string{"avro", "iceberg"} {
		if err := ensureDuckDBExtension(ctx, conn, extension, extension); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		metadata string
		snapshot int64
		field    string
		values   []string
	}{
		{versions.FirstMetadata, versions.First, "station", []string{"A", "B"}},
		{versions.Metadata, versions.Last, "name", []string{"A"}},
	} {
		rows, err := conn.QueryContext(ctx, "SELECT "+tc.field+" FROM iceberg_scan(?,snapshot_from_id=?) ORDER BY 1", tc.metadata, tc.snapshot)
		if err != nil {
			t.Fatal(err)
		}
		var values []string
		for rows.Next() {
			var value string
			if err := rows.Scan(&value); err != nil {
				t.Fatal(err)
			}
			values = append(values, value)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		if !slices.Equal(values, tc.values) {
			t.Fatalf("snapshot %d: got %v, want %v", tc.snapshot, values, tc.values)
		}
	}
}
