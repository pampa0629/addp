package duckdb

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/query/plan"
	"github.com/google/uuid"
)

func TestIcebergProjectionIdentifiers(t *testing.T) {
	id := uuid.NewString()
	pinned := []datatype.FieldInfo{
		{Name: "old.name", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 12}},
		{Name: "select\"part", Type: datatype.FieldTypeInt, Nullable: true, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 7}},
		{Name: "private", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 2}},
	}
	selection, ok := datatype.FreezeIcebergFields(id, pinned[:2])
	if !ok {
		t.Fatal("invalid test schema")
	}
	slices.Reverse(selection)
	const alias = `metric", src.private AS "leak`
	selection[0].Alias = alias
	selection[1].Name = "new.name"
	lease := &client.IcebergRuntimeRead{TableUUID: id, FieldSelection: selection, ExplicitProjection: true}
	projection, expected, err := icebergProjection(lease, pinned)
	if err != nil {
		t.Fatal(err)
	}
	db, err := OpenDB()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, offset := range []int{0, 1} {
		result, err := ExecuteQuery(t.Context(), conn, "SELECT "+projection+` FROM
			 (VALUES ('A', 42, 'hidden')) AS src("old.name", "select""part", "private")
			 ORDER BY ALL LIMIT ? OFFSET ?`, 1, offset)
		if err != nil {
			t.Fatal(err)
		}
		if err := bindIcebergFields(result, expected); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(result.Columns, []string{alias, "new.name"}) || len(result.Rows) != 1-offset ||
			result.Fields[0].Iceberg.FieldID != 7 || !result.Fields[0].Nullable || result.Fields[1].Iceberg.FieldID != 12 || result.Fields[1].Nullable {
			t.Fatalf("wrong projected shape: %+v", result)
		}
		if offset == 0 && !maps.Equal(result.Rows[0], map[string]any{alias: int32(42), "new.name": "A"}) {
			t.Fatalf("unexpected projection: %+v", result.Rows)
		}
	}
}

func TestIcebergProjectionAliasMatchesHistoricalName(t *testing.T) {
	id := uuid.NewString()
	pinned := []datatype.FieldInfo{{
		Name: "station", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 1},
	}}
	lease := &client.IcebergRuntimeRead{TableUUID: id, ExplicitProjection: true,
		FieldSelection: []datatype.IcebergReadField{{TableUUID: id, FieldID: 1, Name: "name", Alias: "station", Type: datatype.FieldTypeString}}}
	_, fields, err := icebergProjection(lease, pinned)
	if err != nil || len(fields) != 1 || fields[0].Name != "station" || fields[0].Iceberg.FieldID != 1 {
		t.Fatalf("same field with historical alias: %+v, %v", fields, err)
	}
}

func TestIcebergReadRequiresSelectionBeforeStorage(t *testing.T) {
	read := &client.IcebergRuntimeRead{TableUUID: uuid.NewString()}
	page, err := ReadIcebergPage(t.Context(), read, 0, 1, FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2})
	if page != nil || !errors.Is(err, client.ErrIcebergReadChanged) {
		t.Fatalf("missing fields reached storage: %v", err)
	}
	read.Aggregate = &client.IcebergAggregate{Keys: client.IcebergGroupKeys{{TableUUID: read.TableUUID, FieldID: 1, Name: "station", Type: datatype.FieldTypeString}}, Measures: []client.IcebergMeasure{{Op: "count_rows", Alias: "n"}}}
	read.GroupLimit = 10
	if page, err := ReadIcebergPage(t.Context(), read, 0, 1, FederatedSessionOptions{}); page != nil || !errors.Is(err, client.ErrIcebergReadChanged) {
		t.Fatalf("grouped lease treated as global aggregation: %v", err)
	}
}

func TestIcebergProjectionRejectsDrift(t *testing.T) {
	id := uuid.NewString()
	pinned := []datatype.FieldInfo{
		{Name: "a", Type: datatype.FieldTypeInt, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 12}},
		{Name: "b", Type: datatype.FieldTypeInt, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 7}},
	}
	selection, ok := datatype.FreezeIcebergFields(id, pinned)
	if !ok {
		t.Fatal("invalid test schema")
	}
	for name, mutate := range map[string]func(*client.IcebergRuntimeRead){
		"no selection":     func(l *client.IcebergRuntimeRead) { l.FieldSelection = nil },
		"wrong table":      func(l *client.IcebergRuntimeRead) { l.TableUUID = uuid.NewString() },
		"recreated":        func(l *client.IcebergRuntimeRead) { l.FieldSelection[0].FieldID++ },
		"wrong type":       func(l *client.IcebergRuntimeRead) { l.FieldSelection[0].Type = datatype.FieldTypeString },
		"nullable":         func(l *client.IcebergRuntimeRead) { l.FieldSelection[0].Nullable = true },
		"duplicate":        func(l *client.IcebergRuntimeRead) { l.FieldSelection[0] = l.FieldSelection[1] },
		"ambiguous output": func(l *client.IcebergRuntimeRead) { l.FieldSelection[0].Alias = "B" },
		"swapped names":    func(l *client.IcebergRuntimeRead) { l.FieldSelection[0].Name, l.FieldSelection[1].Name = "b", "a" },
		"partial wildcard": func(l *client.IcebergRuntimeRead) {
			l.ExplicitProjection = false
			l.FieldSelection = l.FieldSelection[:1]
		},
		"reordered wildcard": func(l *client.IcebergRuntimeRead) { l.ExplicitProjection = false; slices.Reverse(l.FieldSelection) },
	} {
		lease := &client.IcebergRuntimeRead{TableUUID: id, FieldSelection: slices.Clone(selection), ExplicitProjection: true}
		mutate(lease)
		if projection, fields, err := icebergProjection(lease, pinned); !errors.Is(err, client.ErrIcebergReadChanged) || fields != nil || projection != "" {
			t.Errorf("%s reached SQL compilation: %v", name, err)
		}
	}
	lease := &client.IcebergRuntimeRead{TableUUID: id, FieldSelection: selection[:1], ExplicitProjection: true}
	pinned[1].Name = "A"
	if _, _, err := icebergProjection(lease, pinned); !errors.Is(err, client.ErrIcebergReadChanged) {
		t.Error("case-ambiguous source in DuckDB")
	}
}

func TestIcebergFilterUsesPinnedIDAndParameters(t *testing.T) {
	id := uuid.NewString()
	pinned := []datatype.FieldInfo{{Name: `a."b`, Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 5}}}
	const text = "x' OR TRUE --"
	lease := &client.IcebergRuntimeRead{TableUUID: id, Filter: &client.IcebergFilter{Groups: []client.IcebergFilterGroup{{Field: datatype.IcebergReadField{TableUUID: id, FieldID: 5, Name: "renamed", Type: datatype.FieldTypeString}, Terms: []client.IcebergTerm{{Op: "eq", Value: &plan.Literal{Type: datatype.FieldTypeString, Text: text}}}}}}}
	where, params, applied, err := icebergWhere(lease, pinned)
	if err != nil || !lease.Filter.MatchesApplied(applied) || where != ` WHERE src."a.""b" = ?` || len(params) != 1 || params[0] != text {
		t.Fatal("literal escaped its parameter or wrong pinned column", err)
	}
	pinned = append(pinned, datatype.FieldInfo{Name: "other", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 9}})
	lease.Filter.Groups = append(lease.Filter.Groups, client.IcebergFilterGroup{
		Field: datatype.IcebergReadField{TableUUID: id, FieldID: 9, Name: "other", Type: datatype.FieldTypeString},
		Terms: []client.IcebergTerm{{Op: "not_null"}},
	})
	where, params, applied, err = icebergWhere(lease, pinned)
	if err != nil || !lease.Filter.MatchesApplied(applied) || where != ` WHERE src."a.""b" = ? AND src."other" IS NOT NULL` || len(params) != 1 || params[0] != text {
		t.Fatal("wrong conjunction", err)
	}
	slices.Reverse(lease.Filter.Groups)
	where, params, applied, err = icebergWhere(lease, pinned)
	if err != nil || !lease.Filter.MatchesApplied(applied) || where != ` WHERE src."other" IS NOT NULL AND src."a.""b" = ?` || len(params) != 1 || params[0] != text {
		t.Fatal("null predicate lost a later comparison")
	}
	slices.Reverse(lease.Filter.Groups)
	lease.Filter.Groups = lease.Filter.Groups[:1]
	lease.Filter.Groups[0].Terms = []client.IcebergTerm{{Op: "is_null"}}
	if where, params, _, err = icebergWhere(lease, pinned); err != nil || len(params) != 0 || where != ` WHERE src."a.""b" IS NULL` {
		t.Fatal("invalid null comparison")
	}
	lease.Filter.Groups[0].Field.FieldID++
	if _, _, _, err = icebergWhere(lease, pinned); !errors.Is(err, client.ErrIcebergReadChanged) {
		t.Fatal("unverified field")
	}
	dateLease := &client.IcebergRuntimeRead{TableUUID: id, Filter: &client.IcebergFilter{Groups: []client.IcebergFilterGroup{{Field: datatype.IcebergReadField{TableUUID: id, FieldID: 15, Name: "day", Type: datatype.FieldTypeDate}, Terms: []client.IcebergTerm{{Op: "is_null"}}}}}}
	pinned = append(pinned, datatype.FieldInfo{Name: "day", Type: datatype.FieldTypeDate, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 15}})
	if where, params, _, err := icebergWhere(dateLease, pinned); err != nil || len(params) != 0 || where != ` WHERE src."day" IS NULL` {
		t.Fatalf("date NULL predicate was not preserved: where=%q params=%v err=%v", where, params, err)
	}
}
