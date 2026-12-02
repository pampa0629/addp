package duckdb

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
	"github.com/google/uuid"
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
	var reader map[string]string
	rawReader, err := os.ReadFile(os.Getenv("ADDP_ICEBERG_READER"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(rawReader, &reader); err != nil {
		t.Fatal(err)
	}
	catalog, err := icebergrest.Open(ctx, icebergrest.Connection{URI: os.Getenv("POLARIS_TEST_URI") + "/api/catalog", Warehouse: "lake-fixture",
		ClientID: reader["client_id"], ClientSecret: reader["client_secret"], Scope: "PRINCIPAL_ROLE:table_reader", Bucket: "lake-fixture", Prefix: "warehouse"})
	if err != nil {
		t.Fatal(err)
	}
	approved, err := uuid.Parse(reader["table_uuid"])
	if err != nil {
		t.Fatal(err)
	}
	id := icebergrest.Identifier{Namespace: []string{"science"}, Name: "observations"}
	lease, err := catalog.LoadReadLease(ctx, id, approved, nil)
	if err != nil || lease.Version.SnapshotID != versions.Last {
		t.Fatalf("current version: %v", err)
	}
	access, key, token := lease.S3Credentials()
	read := &client.IcebergRuntimeRead{TableUUID: approved.String(), Version: lease.Version, Location: lease.Table.Metadata.Location, ExpiresAt: lease.ExpiresAt, AccessKey: access, SecretKey: key, SessionToken: token, Endpoint: os.Getenv("ADDP_ICEBERG_MINIO_ENDPOINT"), Region: "us-east-1"}
	if source := os.Getenv("ADDP_ICEBERG_LEASE_FILE"); source != "" {
		data, err := os.ReadFile(source)
		if err != nil || json.Unmarshal(data, read) != nil || read.TableUUID != approved.String() || read.Version != lease.Version {
			t.Fatal("invalid delegated lease")
		}
	}
	if page, err := ReadIcebergPage(ctx, read, 0, 1, FederatedSessionOptions{MemoryLimit: "256MB", Threads: 1}); err == nil || page != nil {
		t.Fatal("single-thread reader should be unavailable")
	}
	for _, threads := range []int{2, 4} {
		page, err := ReadIcebergPage(ctx, read, 0, 1, FederatedSessionOptions{MemoryLimit: "256MB", Threads: threads})
		if err != nil || len(page.Query.Rows) != 1 || page.Query.Rows[0]["name"] != "A" || page.HasMore || page.Version != lease.Version {
			t.Fatalf("snapshot page with %d threads: %v", threads, err)
		}
	}
	if err = mountIcebergReadLease(ctx, conn, read); err != nil {
		t.Fatal(err)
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
		bound, err := catalog.LoadReadLease(ctx, id, approved, &plugin.IcebergReadVersion{SnapshotID: tc.snapshot, MetadataLocation: tc.metadata})
		if err != nil {
			t.Fatal(err)
		}
		if tc.snapshot == versions.First {
			past := *read
			past.Version = bound.Version
			for offset, want := range tc.values {
				page, err := ReadIcebergPage(ctx, &past, offset, 1, FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2})
				if err != nil || len(page.Query.Rows) != 1 || page.Query.Rows[0][tc.field] != want || page.HasMore != (offset+1 < len(tc.values)) {
					t.Fatalf("historical page %d: %v", offset, err)
				}
			}
		}
		rows, err := conn.QueryContext(ctx, "SELECT "+tc.field+" FROM iceberg_scan(?,snapshot_from_id=?) ORDER BY 1", bound.Version.MetadataLocation, bound.Version.SnapshotID)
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
