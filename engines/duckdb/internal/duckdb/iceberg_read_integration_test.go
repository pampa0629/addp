package duckdb

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
	"github.com/google/uuid"
)

func TestIcebergFieldBinding(t *testing.T) {
	id := uuid.NewString()
	pinned := []datatype.FieldInfo{
		{Name: "a", Type: datatype.FieldTypeInt, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 12}},
		{Name: "b", Type: datatype.FieldTypeInt, Nullable: true, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 7}},
	}
	a := datatype.FieldInfo{Name: "a", Type: datatype.FieldTypeInt, Nullable: true, NativeType: "INTEGER"}
	b := datatype.FieldInfo{Name: "b", Type: datatype.FieldTypeInt}
	output := []datatype.FieldInfo{b, a}
	if err := bindIcebergFields(output, pinned); err != nil {
		t.Fatal(err)
	}
	for i, got := range output {
		want := pinned[1-i]
		if got.Name != want.Name || got.Nullable != want.Nullable || got.Iceberg == nil || *got.Iceberg != *want.Iceberg {
			t.Fatalf("binding for %s: %+v", want.Name, got)
		}
	}
	if output[1].NativeType != "INTEGER" {
		t.Fatal("lost DuckDB output type")
	}
	for name, columns := range map[string][]datatype.FieldInfo{
		"missing":    {a},
		"duplicate":  {a, a},
		"wrong case": {a, {Name: "B", Type: datatype.FieldTypeInt}},
		"wrong type": {a, {Name: "b", Type: datatype.FieldTypeBigInt}},
	} {
		if err := bindIcebergFields(columns, pinned); !errors.Is(err, client.ErrIcebergReadChanged) {
			t.Errorf("%s should reject delivery, got %v", name, err)
		}
	}
}

func TestIcebergSnapshotReads(t *testing.T) {
	raw := os.Getenv("ADDP_ICEBERG_READ_RECEIPT")
	if raw == "" {
		t.Skip("run make test-common-iceberg-rest")
	}
	var versions struct {
		First, Last     int64
		Metadata        string
		FirstMetadata   string `json:"first_metadata"`
		RenamedMetadata string `json:"renamed_metadata"`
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
	assertIdentity := func(page *client.IcebergPage, column string) {
		t.Helper()
		fields := page.Query.Fields
		if len(fields) != 1 || fields[0].Name != column || fields[0].Iceberg == nil ||
			fields[0].Iceberg.TableUUID != approved.String() || fields[0].Iceberg.FieldID != 1 ||
			fields[0].Type != datatype.FieldTypeString || !fields[0].Nullable {
			t.Fatalf("wrong Iceberg identity for %s: %+v", column, fields)
		}
	}
	for _, threads := range []int{2, 4} {
		page, err := ReadIcebergPage(ctx, read, 0, 1, FederatedSessionOptions{MemoryLimit: "256MB", Threads: threads})
		if err != nil || len(page.Query.Rows) != 1 || page.Query.Rows[0]["name"] != "A" || page.HasMore || page.Version != lease.Version {
			t.Fatalf("snapshot page with %d threads: %v", threads, err)
		}
		assertIdentity(page, "name")
	}
	mismatched := *read
	mismatched.Version.SnapshotID = versions.First
	if page, err := ReadIcebergPage(ctx, &mismatched, 0, 1, FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2}); page != nil || !errors.Is(err, client.ErrIcebergReadChanged) {
		t.Fatalf("accepted a snapshot from another metadata version: %v", err)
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
		{versions.RenamedMetadata, versions.First, "name", []string{"A", "B"}},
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
				assertIdentity(page, tc.field)
			}
		}
		rows, err := conn.QueryContext(ctx, "SELECT "+tc.field+" FROM iceberg_scan(?) ORDER BY 1", bound.Version.MetadataLocation)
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
