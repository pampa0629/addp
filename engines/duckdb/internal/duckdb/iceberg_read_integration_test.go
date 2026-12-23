package duckdb

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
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
	selection, ok := datatype.FreezeIcebergFields(id, pinned)
	if !ok {
		t.Fatal("invalid fixture fields")
	}
	slices.Reverse(selection)
	lease := &client.IcebergRuntimeRead{TableUUID: id, FieldSelection: selection, ExplicitProjection: true}
	_, expected, err := icebergProjection(lease, pinned)
	if err != nil {
		t.Fatal(err)
	}
	output := []datatype.FieldInfo{b, a}
	if err := bindIcebergFields(&QueryResult{Columns: []string{"b", "a"}, Fields: output}, expected); err != nil {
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
		"missing":     {a},
		"wrong order": {b, a},
		"duplicate":   {a, a},
		"wrong case":  {a, {Name: "B", Type: datatype.FieldTypeInt}},
		"wrong type":  {a, {Name: "b", Type: datatype.FieldTypeBigInt}},
	} {
		if err := bindIcebergFields(&QueryResult{Columns: []string{"a", "b"}, Fields: columns}, pinned); !errors.Is(err, client.ErrIcebergReadChanged) {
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
	source := os.Getenv("ADDP_ICEBERG_LEASE_FILE")
	data, err := os.ReadFile(source)
	read := &client.IcebergRuntimeRead{}
	if err != nil || json.Unmarshal(data, read) != nil || read.TableUUID != approved.String() || read.Version != lease.Version || read.ExplicitProjection {
		t.Fatal("invalid delegated lease")
	}
	t.Run("projection", func(t *testing.T) {
		testIcebergProjectedPages(t, ctx, filepath.Join(filepath.Dir(source), "projection-lease.json"))
	})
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
	var empty struct{ Metadata string }
	initial, err := os.ReadFile(filepath.Join(filepath.Dir(source), "table.json"))
	if err != nil || json.Unmarshal(initial, &empty) != nil || empty.Metadata == "" {
		t.Fatal("missing initial table metadata")
	}
	emptyRead := *read
	emptyRead.Version = plugin.IcebergReadVersion{MetadataLocation: empty.Metadata, SnapshotID: -1}
	t.Run("integer stats", func(t *testing.T) {
		testIcebergIntegerStats(t, ctx, filepath.Dir(source))
		testIcebergDecimalStats(t, ctx, filepath.Dir(source))
	})
	t.Run("native aggregates", func(t *testing.T) {
		options := FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2}
		for key, want := range map[string][]any{
			"and":   {int64(2), int64(2), int64(9007199254740993), int64(9007199254740994)},
			"all":   {int64(7), int64(6), int64(9007199254740991), int64(9007199254740996)},
			"null":  {int64(1), int64(0), nil, nil},
			"large": {int64(10001), int64(10001), int64(0), int64(10000)},
			"empty": {int64(0), int64(0), nil, nil},
		} {
			var agg client.IcebergRuntimeRead
			raw, err := os.ReadFile(filepath.Join(filepath.Dir(source), "aggregate_"+key+"-lease.json"))
			if err != nil || json.Unmarshal(raw, &agg) != nil || agg.Aggregate == nil {
				t.Fatal("invalid aggregate lease")
			}
			page, err := ReadIcebergPage(ctx, &agg, 0, 1, options)
			if err != nil || page.HasMore || page.Version != agg.Version || !agg.Filter.MatchesApplied(page.AppliedGroups) || !agg.Aggregate.MatchesApplied(page.AppliedKeys, page.AppliedMeasures) || len(page.Query.Rows) != 1 || !slices.Equal(page.Query.Columns, []string{"n", "observed", "lo", "hi"}) {
				t.Fatalf("aggregate %s: %v", key, err)
			}
			for i, f := range page.Query.Fields {
				if f.Type != datatype.FieldTypeBigInt || f.Nullable != (i >= 2) || f.Iceberg != nil || page.Query.Rows[0][f.Name] != want[i] {
					t.Fatalf("aggregate %s field %d: %T %v", key, i, page.Query.Rows[0][f.Name], page.Query.Rows[0][f.Name])
				}
			}
		}
		t.Run("ordered group keys", func(t *testing.T) {
			base := int64(9007199254740991)
			pairs := [][]any{{"high", "A", base + 1}, {"high", nil, nil}, {"low", "B", base + 2}, {nil, "C", base + 3}, {nil, "E", base + 4}, {nil, "F", base + 5}, {nil, "G", base}}
			var multi, integers [][]any
			for _, pair := range pairs {
				value := pair[2]
				n := int64(1)
				if value == nil {
					n = 0
				}
				multi = append(multi, []any{pair[0], pair[1], int64(1), n, value, value})
			}
			for i := base; i <= base+5; i++ {
				integers = append(integers, []any{i, int64(1), int64(1), i, i})
			}
			integers = append(integers, []any{nil, int64(1), int64(0), nil, nil})
			for key, want := range map[string][][]any{
				"single": {{"high", int64(2), int64(1), base + 1, base + 1}, {"low", int64(1), int64(1), base + 2, base + 2}, {nil, int64(4), int64(4), base, base + 5}},
				"multi":  multi, "and": multi[2:4], "empty": {}, "integer": integers,
				"large": {{"large", nil, int64(10001), int64(10001), int64(0), int64(10000)}}, "overflow": nil,
			} {
				var grouped client.IcebergRuntimeRead
				raw, err := os.ReadFile(filepath.Join(filepath.Dir(source), "group_"+key+"-lease.json"))
				if err != nil || json.Unmarshal(raw, &grouped) != nil || grouped.Aggregate == nil || len(grouped.Aggregate.Keys) == 0 {
					t.Fatal("missing grouped lease", key)
				}
				page, err := ReadIcebergPage(ctx, &grouped, 0, grouped.GroupLimit, options)
				if key == "overflow" {
					if page != nil || !errors.Is(err, client.ErrIcebergReadChanged) {
						t.Fatal("partial group result", err)
					}
					continue
				}
				if err != nil || page.HasMore || page.Version != grouped.Version || !grouped.Filter.MatchesApplied(page.AppliedGroups) || !grouped.Aggregate.MatchesApplied(page.AppliedKeys, page.AppliedMeasures) || len(page.Query.Rows) != len(want) {
					t.Fatalf("group %s: %v", key, err)
				}
				var names []string
				for i, k := range grouped.Aggregate.Keys {
					f := page.Query.Fields[i]
					if f.Iceberg == nil || f.Iceberg.FieldID != k.FieldID || f.Nullable != k.Nullable || f.Type != k.Type {
						t.Fatal("wrong key identity", key)
					}
					names = append(names, k.Name)
				}
				if !slices.Equal(page.Query.Columns, append(names, "n", "observed", "lo", "hi")) {
					t.Fatal("wrong grouped columns", key)
				}
				for i, row := range want {
					for j, name := range page.Query.Columns {
						if got, ok := page.Query.Rows[i][name]; !ok || got != row[j] {
							t.Fatalf("%s row %d field %s got %v want %v", key, i, name, got, row[j])
						}
					}
				}
			}
		})
		for version, want := range map[plugin.IcebergReadVersion]int64{read.Version: 1, emptyRead.Version: 0, {SnapshotID: versions.First, MetadataLocation: versions.FirstMetadata}: 2} {
			counted := *read
			counted.Version = version
			counted.FieldSelection = nil
			counted.Aggregate = &client.IcebergAggregate{Measures: []client.IcebergMeasure{{Op: "count_rows", Alias: "n"}}}
			page, err := ReadIcebergPage(ctx, &counted, 0, 1, options)
			if err != nil || page.Query.Rows[0]["n"] != want {
				t.Fatalf("snapshot count expected %d, got %v %v", want, page, err)
			}
		}
	})
	emptyPage, err := ReadIcebergPage(ctx, &emptyRead, 0, 1, FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2})
	if err != nil || len(emptyPage.Query.Rows) != 0 || emptyPage.HasMore || emptyPage.Version != emptyRead.Version {
		t.Fatalf("empty table: %v", err)
	}
	assertIdentity(emptyPage, "station")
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
			projected := past
			projected.ExplicitProjection = true
			page, err := ReadIcebergPage(ctx, &projected, 0, 1, FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2})
			if err != nil || page.Version != bound.Version || len(page.Query.Rows) != 1 || page.Query.Rows[0]["name"] != "A" || !page.HasMore {
				t.Fatalf("projected historical page: %v", err)
			}
			assertIdentity(page, "name")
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

func testIcebergProjectedPages(t *testing.T, ctx context.Context, path string) {
	var read client.IcebergRuntimeRead
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &read) != nil || !read.ExplicitProjection || len(read.FieldSelection) != 2 {
		t.Fatal("invalid delegated projection")
	}
	options := FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2}
	expected := []map[string]any{
		{"metric": "high", "site": "A"}, {"metric": "high", "site": nil},
		{"metric": "low", "site": "B"}, {"metric": nil, "site": "C"},
		{"metric": nil, "site": "E"}, {"metric": nil, "site": "F"}, {"metric": nil, "site": "G"},
	}
	for offset, want := range append(expected, nil) {
		page, err := ReadIcebergPage(ctx, &read, offset, 1, options)
		if err != nil || page.HasMore != (offset+1 < len(expected)) || page.Version != read.Version || page.TableUUID != read.TableUUID ||
			!slices.Equal(page.Query.Columns, []string{"metric", "site"}) || len(page.Query.Fields) != 2 {
			t.Fatalf("projection page %d: %v", offset, err)
		}
		for i, id := range []int{2, 1} {
			field := page.Query.Fields[i]
			if field.Name != page.Query.Columns[i] || field.Iceberg == nil || field.Iceberg.FieldID != id ||
				field.Iceberg.TableUUID != read.TableUUID || !field.Nullable || field.Type != datatype.FieldTypeString {
				t.Fatalf("wrong projected field %d: %+v", i, field)
			}
		}
		if want == nil {
			if len(page.Query.Rows) != 0 {
				t.Fatal("non-empty page past the end")
			}
		} else if len(page.Query.Rows) != 1 || !maps.Equal(page.Query.Rows[0], want) {
			t.Fatalf("unexpected projected values on page %d", offset)
		}
	}
	for _, tc := range []struct {
		name string
		ids  []int
	}{{"filtered", []int{4}}, {"and", []int{4, 3}}, {"reversed", []int{3, 4}}} {
		t.Run(tc.name, func(t *testing.T) {
			var filtered client.IcebergRuntimeRead
			raw, err := os.ReadFile(filepath.Join(filepath.Dir(path), tc.name+"-lease.json"))
			if err != nil || json.Unmarshal(raw, &filtered) != nil || filtered.Filter == nil || len(filtered.Filter.Groups) != len(tc.ids) {
				t.Fatal("missing filter lease")
			}
			for offset, want := range []map[string]any{expected[2], expected[3], nil} {
				page, err := ReadIcebergPage(ctx, &filtered, offset, 1, options)
				if err != nil || !filtered.Filter.MatchesApplied(page.AppliedGroups) || page.Version != read.Version || page.HasMore != (offset == 0) ||
					!slices.Equal(page.Query.Columns, []string{"metric", "site"}) ||
					(want == nil && len(page.Query.Rows) != 0) || (want != nil && (len(page.Query.Rows) != 1 || !maps.Equal(page.Query.Rows[0], want))) {
					t.Fatalf("filter before paging %d: %v", offset, err)
				}
				for i, id := range tc.ids {
					if page.AppliedGroups[i].FieldID != id {
						t.Fatal("wrong applied group order")
					}
				}
			}
			filtered.Filter.Groups[len(tc.ids)-1].Field.FieldID = 5
			if page, err := ReadIcebergPage(ctx, &filtered, 0, 1, options); page != nil || !errors.Is(err, client.ErrIcebergReadChanged) {
				t.Fatal("changed filter identity accepted")
			}
		})
	}
	read.FieldSelection[0].FieldID = 3
	if page, err := ReadIcebergPage(ctx, &read, 0, 1, options); page != nil || !errors.Is(err, client.ErrIcebergReadChanged) {
		t.Fatalf("accepted unselected field ID under a selected name: %v", err)
	}
}
