package icebergrest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func TestTableInfoPreservesNativeDeclarations(t *testing.T) {
	var table Table
	const schema = `{"fields":[{"id":23,"name":"number","type":"long","write-default":9223372036854775807}],"schema-id":0,"type":"struct"}`
	const partition = `{"fields":[],"spec-id":0}`
	table.Metadata.Schemas = []json.RawMessage{json.RawMessage(schema)}
	table.Metadata.Specs = []json.RawMessage{json.RawMessage(partition)}
	info, err := table.tableInfo("numbers")
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(datatype.TableInfoPayload(info))
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Native struct {
			Schema struct {
				Fields []struct {
					ID      int   `json:"id"`
					Default int64 `json:"write-default"`
				} `json:"fields"`
			} `json:"schema"`
			Partition struct {
				Fields []any `json:"fields"`
			} `json:"partition_spec"`
		} `json:"native"`
	}
	if err := json.Unmarshal(payload, &stored); err != nil {
		t.Fatal(err)
	}
	fields, parts := stored.Native.Schema.Fields, stored.Native.Partition.Fields
	if len(fields) != 1 || fields[0].ID != 23 || fields[0].Default != 9223372036854775807 || parts == nil || len(parts) != 0 {
		t.Fatalf("declarations did not survive serialization: %s", payload)
	}
}

func TestDiscovery(t *testing.T) {
	const parent = "a.b"
	pages := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload any
		switch r.URL.Path {
		case "/v1/oauth/tokens":
			if r.Method != "POST" || r.FormValue("client_secret") != "secret" {
				t.Error("invalid credentials request")
			}
			payload = map[string]string{"access_token": "fixture", "token_type": "bearer"}
		case "/v1/config":
			if r.URL.Query().Get("warehouse") != "lake" {
				t.Error("missing warehouse")
			}
			payload = map[string]any{"defaults": map[string]string{"prefix": "old"}, "overrides": map[string]string{"prefix": "catalog/lake"}}
		case "/v1/catalog/lake/namespaces":
			if r.URL.Query().Get("parent") != parent {
				t.Error("changed literal dot")
			}
			pages++
			if r.URL.Query().Get("pageToken") == "" {
				payload = map[string]any{"namespaces": [][]string{{parent, "one"}}, "next-page-token": "next+"}
			} else if r.URL.Query().Get("pageToken") == "next+" {
				payload = map[string]any{"namespaces": [][]string{{parent, "two"}}}
			} else {
				t.Error("invalid page token")
				http.Error(w, "invalid token", 400)
				return
			}
		case "/v1/catalog/lake/namespaces/a.b\x1ftwo/tables":
			payload = map[string]any{"identifiers": []Identifier{{[]string{parent, "two"}, "station.v2"}}}
		default:
			http.NotFound(w, r)
			return
		}
		if r.URL.Path != "/v1/oauth/tokens" && r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing authorization")
		}
		json.NewEncoder(w).Encode(payload)
	}))
	defer server.Close()
	ctx := context.Background()
	c, err := Open(ctx, Connection{URI: server.URL, ClientID: "client", ClientSecret: "secret", Warehouse: "lake", Bucket: "b"})
	if err != nil {
		t.Fatal(err)
	}
	ns, err := c.Namespaces(ctx, []string{parent})
	if err != nil || pages != 2 || len(ns) != 2 || !slices.Equal(ns[1], []string{parent, "two"}) {
		t.Fatalf("namespaces %v, %v", ns, err)
	}
	ids, err := c.Tables(ctx, ns[1])
	if err != nil || len(ids) != 1 || ids[0].Name != "station.v2" {
		t.Fatalf("identifiers %v, %v", ids, err)
	}
}

func TestBoundStorage(t *testing.T) {
	c := Catalog{bucket: "lake", prefix: "sales"}
	for _, tc := range []struct {
		uri     string
		allowed bool
	}{
		{"s3://lake/sales/t/metadata/1.json", true}, {"s3://lake/sales_old/t", false}, {"s3://lake/sales/%2e%2e/private", false},
		{"s3://other/sales/t", false}, {"file:///sales/t", false}, {"s3://user@lake/sales/t", false},
	} {
		if c.contains(tc.uri) != tc.allowed {
			t.Errorf("wrong warehouse decision for %s", tc.uri)
		}
	}
}

func TestPolarisDiscovery(t *testing.T) {
	uri := os.Getenv("POLARIS_TEST_URI")
	if uri == "" {
		t.Skip("run make test-common-iceberg-rest")
	}
	ctx := context.Background()
	c, err := Open(ctx, Connection{URI: uri + "/api/catalog", Warehouse: "lake-fixture", ClientID: "root", ClientSecret: os.Getenv("POLARIS_BOOTSTRAP_SECRET"), Scope: "PRINCIPAL_ROLE:ALL", Bucket: "lake-fixture", Prefix: "warehouse"})
	if err != nil {
		t.Fatal(err)
	}
	ns, err := c.Namespaces(ctx, nil)
	if err != nil || len(ns) != 1 || !slices.Equal(ns[0], []string{"science"}) {
		t.Fatalf("namespaces %v: %v", ns, err)
	}
	ids, err := c.Tables(ctx, ns[0])
	if err != nil || len(ids) != 1 || ids[0].Name != "observations" {
		t.Fatalf("tables %v: %v", ids, err)
	}
	table, err := c.LoadTable(ctx, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if table.Metadata.Snapshot != nil && *table.Metadata.Snapshot != -1 {
		t.Fatal("expected an empty table")
	}
	facts, err := table.tableInfo(ids[0].Name)
	if err != nil || len(facts.Fields) != 1 || facts.Fields[0].Name != "station" || facts.Native["partition_spec"] == nil || facts.Native["schema_id"] != 0 {
		t.Fatalf("native fields or partition spec missing: %#v, %v", facts, err)
	}
	t.Logf("loaded %s at %s", table.Metadata.UUID, table.MetadataLocation)
}

func TestCatalogRejectsInvalidPagination(t *testing.T) {
	for _, body := range []string{`{"namespaces":[["unrelated","child"]]}`, `{"namespaces":[],"next-page-token":"same"}`, `{}`} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		c := Catalog{base: s.URL, http: s.Client(), separator: "\x1f"}
		items, err := c.Namespaces(context.Background(), []string{"science"})
		s.Close()
		if err == nil || items != nil {
			t.Fatalf("accepted incomplete listing %s", body)
		}
	}
}

func TestWarehouseOverlap(t *testing.T) {
	bound := WarehouseBinding{StorageEngineID: 17, Bucket: "lake", Prefix: "warehouse/sales"}
	for _, tc := range []struct {
		other WarehouseBinding
		want  bool
	}{
		{WarehouseBinding{17, "lake", ""}, true}, {WarehouseBinding{17, "lake", "warehouse"}, true},
		{WarehouseBinding{17, "lake", "warehouse/sales/region"}, true}, {bound, true},
		{WarehouseBinding{17, "lake", "warehouse/sales_archive"}, false},
		{WarehouseBinding{18, "lake", "warehouse/sales"}, false}, {WarehouseBinding{17, "other", "warehouse/sales"}, false},
	} {
		if bound.Overlaps(tc.other) != tc.want || tc.other.Overlaps(bound) != tc.want {
			t.Fatalf("wrong overlap for %+v", tc.other)
		}
	}
}

func TestPolarisReadOnlyLease(t *testing.T) {
	file := os.Getenv("ADDP_ICEBERG_READER")
	if file == "" {
		t.Skip("run make test-common-iceberg-rest")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var reader map[string]string
	if err = json.Unmarshal(raw, &reader); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	c, err := Open(ctx, Connection{URI: os.Getenv("POLARIS_TEST_URI") + "/api/catalog", ClientID: reader["client_id"], ClientSecret: reader["client_secret"], Scope: "PRINCIPAL_ROLE:table_reader", Warehouse: "lake-fixture", Bucket: "lake-fixture", Prefix: "warehouse"})
	if err != nil {
		t.Fatal(err)
	}
	approved, err := uuid.Parse(reader["table_uuid"])
	if err != nil {
		t.Fatal(err)
	}
	lease, err := c.LoadReadLease(ctx, Identifier{[]string{"science"}, "observations"}, approved, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, secret, token := lease.S3Credentials()
	store, err := minio.New(os.Getenv("ADDP_ICEBERG_S3_ENDPOINT"), &minio.Options{Creds: credentials.NewStaticV4(key, secret, token), Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	object := strings.TrimPrefix(lease.Table.MetadataLocation, "s3://lake-fixture/")
	metadata, err := store.GetObject(ctx, "lake-fixture", object, minio.GetObjectOptions{})
	if err != nil {
		t.Fatalf("read of own table failed: %v", err)
	}
	defer metadata.Close()
	var body struct {
		UUID uuid.UUID `json:"table-uuid"`
	}
	if err := json.NewDecoder(metadata).Decode(&body); err != nil || body.UUID != approved {
		t.Fatalf("read of own table metadata did not yield the approved UUID: %v", err)
	}
	_, err = store.StatObject(ctx, "lake-fixture", strings.TrimPrefix(reader["sibling"], "s3://lake-fixture/"), minio.StatObjectOptions{})
	if minio.ToErrorResponse(err).StatusCode != 403 {
		t.Fatalf("sibling metadata: want 403, got %v", err)
	}
	_, err = store.PutObject(ctx, "lake-fixture", strings.TrimPrefix(lease.Table.Metadata.Location, "s3://lake-fixture/")+"/write-probe", strings.NewReader("x"), 1, minio.PutObjectOptions{})
	if minio.ToErrorResponse(err).StatusCode != 403 {
		t.Fatalf("write to own table: want 403, got %v", err)
	}
	t.Log("read the approved table metadata with an expiring lease, sibling read and table write both returned 403")
}

func TestInvalidPhysicalBindingCannotWidenTheWarehouse(t *testing.T) {
	for _, prefix := range []any{nil, 0, true, "one//two", "../outside"} {
		if _, err := Binding(map[string]any{"storage_engine_id": 3, "bucket": "lake", "prefix": prefix}); err == nil {
			t.Errorf("accepted invalid prefix %#v", prefix)
		}
	}
}

func TestPinnedReadRequiresOriginalTableSnapshotAndMetadata(t *testing.T) {
	table := Table{MetadataLocation: "s3://b/t/metadata/two.json"}
	approved := uuid.New()
	table.Metadata.UUID, table.Metadata.Location = approved, "s3://b/t"
	snap := int64(2)
	table.Metadata.Snapshot = &snap
	table.Metadata.Snapshots = []snapshotRef{{1}, {2}}
	old := plugin.IcebergReadVersion{SnapshotID: 1, MetadataLocation: "s3://b/t/metadata/one.json"}
	table.Metadata.MetadataLog = []metadataLogEntry{{old.MetadataLocation}}
	if got, err := table.bindReadVersion(approved, &old); err != nil || got != old {
		t.Fatal(got, err)
	}
	if _, err := table.bindReadVersion(uuid.New(), &old); err == nil {
		t.Fatal("accepted replacement table")
	}
	table.Metadata.MetadataLog = nil
	if _, err := table.bindReadVersion(approved, &old); err == nil {
		t.Fatal("accepted removed metadata")
	}
	table.Metadata.MetadataLog = []metadataLogEntry{{old.MetadataLocation}}
	table.Metadata.Snapshots = []snapshotRef{{2}}
	if _, err := table.bindReadVersion(approved, &old); err == nil {
		t.Fatal("accepted expired snapshot")
	}
}

func TestPinnedFieldsRequireExactMetadata(t *testing.T) {
	const table = "01234567-0000-4000-8000-111111111111"
	const raw = `{"format-version":2,"table-uuid":"01234567-0000-4000-8000-111111111111",
 "current-snapshot-id":32,"snapshots":[{"snapshot-id":31},{"snapshot-id":32}],
 "current-schema-id":1,"schemas":[{"type":"struct","schema-id":0,"fields":[{"id":1,"name":"phone","type":"string"}]},
 {"type":"struct","schema-id":1,"fields":[{"id":5,"name":"phone","type":"string"},{"id":3,"name":"station","type":"string"}]}],
 "default-spec-id":0,"partition-specs":[{"spec-id":0,"fields":[]}]}`
	numeric := strings.Replace(raw, `"name":"station","type":"string"`, `"name":"station","type":"decimal(19, 2)"`, 1)
	decimal, err := PinnedFields([]byte(numeric), table, 32)
	if err != nil || len(decimal) != 2 || decimal[1].Precision != 19 || decimal[1].Scale != 2 {
		t.Fatal("lost pinned Decimal", err)
	}
	if _, err := PinnedFields([]byte(strings.Replace(numeric, "decimal(19, 2)", "decimal(19)", 1)), table, 32); err == nil {
		t.Fatal("accepted missing scale")
	}
	fields, err := PinnedFields([]byte(raw), table, 32)
	if err != nil || len(fields) != 2 || fields[0].Iceberg == nil || fields[0].Iceberg.FieldID != 5 || fields[0].Iceberg.TableUUID != table {
		t.Fatalf("pinned fields = %+v, %v", fields, err)
	}
	for _, tc := range []struct {
		data, uuid string
		id         int64
	}{
		{raw, table, 31}, {raw, table, -1}, {raw, uuid.NewString(), 32},
		{strings.Replace(raw, `"id":3`, `"id":5`, 1), table, 32},
		{strings.Replace(raw, `"id":3`, `"id":0`, 1), table, 32},
		{strings.Replace(raw, `"snapshot-id":32`, `"snapshot-id":33`, 1), table, 32},
	} {
		if _, err := PinnedFields([]byte(tc.data), tc.uuid, tc.id); err == nil {
			t.Fatal("invalid pinned identity accepted")
		}
	}
}
