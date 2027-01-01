package metaenrich

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/addp/common/contentio"
	"github.com/addp/common/dataitem"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	parquetformat "github.com/addp/common/format/plugins/parquet"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/meta/internal/metaitem"
	parquetgo "github.com/parquet-go/parquet-go"
)

func TestTableFileResolverDetectsPartitionedWholeScope(t *testing.T) {
	t.Parallel()

	d := &tableFileItemResolver{}
	files := []metaitem.StorageFileRef{
		{Name: "part-000.parquet", Path: "dataset/dt=2026-05-05/part-000.parquet", Size: 10},
		{Name: "part-001.parquet", Path: "dataset/dt=2026-05-06/part-001.parquet", Size: 20},
	}
	subdirs := []metaitem.StorageDirectoryRef{
		{Name: "dt=2026-05-05", Path: "dataset/dt=2026-05-05/"},
		{Name: "dt=2026-05-06", Path: "dataset/dt=2026-05-06/"},
	}

	if !d.Detect(context.Background(), files, subdirs) {
		t.Fatal("expected partitioned parquet directory to match")
	}
	info, err := extractTableFileWholeScopeInfo(context.Background(), nil, nil, 1, "dataset", files, subdirs)
	if err != nil {
		t.Fatalf("extractTableFileWholeScopeInfo() error = %v", err)
	}
	if info.Layout != format.LayoutWhole {
		t.Fatalf("Layout = %q, want %q", info.Layout, format.LayoutWhole)
	}
	if info.ScopePath != "dataset" {
		t.Fatalf("ScopePath = %q, want dataset", info.ScopePath)
	}
	if len(info.RefFiles) != 2 {
		t.Fatalf("RefFiles len = %d, want 2", len(info.RefFiles))
	}
	if mode := commonJSON.String(info.Attributes, "format_info.parquet", "mode"); mode != "whole" {
		t.Fatalf("mode = %v, want whole", mode)
	}
}

func TestTableFileResolverRejectsInvalidParquetPartInsteadOfUsingFirstFile(t *testing.T) {
	valid := buildMetaitemParquetRows(t, testMetaitemParquetRow{ID: 1, Name: "Alice"})
	var mismatch bytes.Buffer
	writer := parquetgo.NewGenericWriter[struct{ Different int64 }](&mismatch)
	if _, err := writer.Write([]struct{ Different int64 }{{Different: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	for name, invalid := range map[string][]byte{"corrupt": []byte("invalid parquet footer"), "schema": mismatch.Bytes()} {
		t.Run(name, func(t *testing.T) {
			reader := mapContentReader{content: map[string][]byte{"dataset/part-000.parquet": valid, "dataset/part-001.parquet": invalid}}
			files := []metaitem.StorageFileRef{
				{Name: "part-000.parquet", Path: "dataset/part-000.parquet", Size: int64(len(valid))},
				{Name: "part-001.parquet", Path: "dataset/part-001.parquet", Size: int64(len(invalid))},
			}
			info, err := extractTableFileWholeScopeInfo(context.Background(), reader, nil, 1, "dataset", files, nil)
			if err == nil || info != nil {
				t.Fatalf("invalid whole scope was published using a readable first part: info=%v err=%v", info, err)
			}
		})
	}
}

func TestTableFileResolverWritesParquetPartRowCounts(t *testing.T) {
	reader := mapContentReader{content: map[string][]byte{
		"dataset/dt=2026-05-05/part-000.parquet": buildMetaitemParquetRows(t, testMetaitemParquetRow{ID: 1, Name: "Alice"}),
		"dataset/dt=2026-05-06/part-001.parquet": buildMetaitemParquetRows(t, testMetaitemParquetRow{ID: 2, Name: "Bob"}, testMetaitemParquetRow{ID: 3, Name: "Carol"}),
	}}
	files := []metaitem.StorageFileRef{
		{Name: "part-000.parquet", Path: "dataset/dt=2026-05-05/part-000.parquet", Size: 10},
		{Name: "part-001.parquet", Path: "dataset/dt=2026-05-06/part-001.parquet", Size: 20},
	}
	subdirs := []metaitem.StorageDirectoryRef{
		{Name: "dt=2026-05-05", Path: "dataset/dt=2026-05-05/"},
		{Name: "dt=2026-05-06", Path: "dataset/dt=2026-05-06/"},
	}

	info, err := extractTableFileWholeScopeInfo(context.Background(), reader, nil, 1, "dataset", files, subdirs)
	if err != nil {
		t.Fatalf("extractTableFileWholeScopeInfo() error = %v", err)
	}
	if rowCount := commonJSON.Int64(info.Attributes, "type_info.table", "row_count"); rowCount != 3 {
		t.Fatalf("row_count = %d, want 3", rowCount)
	}
	counts := parquetformat.FileRowCountsFromAttributes(info.Attributes)
	if len(counts) != 2 {
		t.Fatalf("parquet file row counts = %#v, want two files", counts)
	}
	if counts["dataset/dt=2026-05-05/part-000.parquet"] != 1 || counts["dataset/dt=2026-05-06/part-001.parquet"] != 2 {
		t.Fatalf("parquet file row counts = %#v", counts)
	}
}

func TestTableFileResolverRulesDeclareSingleFileAndWholeScope(t *testing.T) {
	t.Parallel()

	d := &tableFileItemResolver{}
	rules := d.Rules()

	seen := map[string]bool{}
	for _, rule := range rules {
		if err := dataitem.ValidateFormatRule(rule); err != nil {
			t.Fatalf("ValidateFormatRule(%s/%s) error = %v", rule.Format, rule.Layout, err)
		}
		if rule.DataType != datatype.Table {
			t.Fatalf("rule = %#v, want table data type", rule)
		}
		seen[rule.Format+"/"+string(rule.Layout)] = true
		switch rule.Layout {
		case format.LayoutSingle:
			if !hasSingleTableProvider(rule.Format) {
				t.Fatalf("single rule = %#v, want single table provider", rule)
			}
		case format.LayoutWhole:
			if !hasScopeTableProvider(rule.Format) {
				t.Fatalf("whole scope rule = %#v, want scope table provider", rule)
			}
			if rule.WholeScope == nil || !rule.WholeScope.ExclusiveOnStrongHit {
				t.Fatalf("whole scope rule = %#v, want explicit exclusive rule", rule.WholeScope)
			}
		default:
			t.Fatalf("rule = %#v, want single or whole layout", rule)
		}
	}
	for _, key := range []string{"csv/single", "tsv/single", "parquet/single", "parquet/whole"} {
		if !seen[key] {
			t.Fatalf("rules = %#v, missing %s", rules, key)
		}
	}
}

func TestTableFileRuleCanReadUsesLayoutCapability(t *testing.T) {
	testFormat := format.FormatType("metaenrich_scope_only_test")
	if err := format.RegisterFormatPlugin(scopeOnlyTestFormatPlugin{formatType: testFormat}); err != nil {
		t.Fatalf("RegisterFormatPlugin() error = %v", err)
	}

	if hasSingleTableProvider(string(testFormat)) {
		t.Fatal("scope-only test format should not expose single table provider")
	}
	if !hasScopeTableProvider(string(testFormat)) {
		t.Fatal("scope-only test format should expose scope table provider")
	}
	if tableFileRuleCanRead(dataitem.FormatRule{
		Format:   string(testFormat),
		DataType: datatype.Table,
		Layout:   format.LayoutSingle,
	}) {
		t.Fatal("single rule should require single table provider")
	}
	if !tableFileRuleCanRead(dataitem.FormatRule{
		Format:   string(testFormat),
		DataType: datatype.Table,
		Layout:   format.LayoutWhole,
	}) {
		t.Fatal("whole scope rule should use scope table provider")
	}

	filtered := tableFiles([]metaitem.StorageFileRef{
		{Name: "dataset.scopeonlytable", Path: "dataset/dataset.scopeonlytable"},
	})
	if len(filtered) != 0 {
		t.Fatalf("tableFiles() = %#v, want scope-only format excluded from single-file candidates", filtered)
	}
}

func TestTableFilesUseProviderCapabilities(t *testing.T) {
	t.Parallel()

	files := []metaitem.StorageFileRef{
		{Name: "sales.csv", Path: "dataset/sales.csv"},
		{Name: "sales.tsv", Path: "dataset/sales.tsv"},
		{Name: "sales.json", Path: "dataset/sales.json"},
		{Name: "part-000.parquet", Path: "dataset/part-000.parquet"},
		{Name: "README.txt", Path: "dataset/README.txt"},
		{Name: "blob.unknown", Path: "dataset/blob.unknown"},
	}

	filtered := tableFiles(files)
	paths := map[string]bool{}
	for _, file := range filtered {
		paths[file.Path] = true
		if !hasSingleTableProvider(fileFormatName(file.Name)) {
			t.Fatalf("tableFiles included unreadable table file: %#v", file)
		}
	}

	for _, path := range []string{
		"dataset/sales.csv",
		"dataset/sales.tsv",
		"dataset/sales.json",
		"dataset/part-000.parquet",
	} {
		if !paths[path] {
			t.Fatalf("tableFiles = %#v, missing %s", filtered, path)
		}
	}
	for _, path := range []string{"dataset/README.txt", "dataset/blob.unknown"} {
		if paths[path] {
			t.Fatalf("tableFiles = %#v, should not include %s", filtered, path)
		}
	}
}

func TestDetectFormatOnlyCountsReadableTableFormats(t *testing.T) {
	t.Parallel()

	if got := detectFormat([]metaitem.StorageFileRef{
		{Name: "README.txt", Path: "dataset/README.txt"},
		{Name: "blob.unknown", Path: "dataset/blob.unknown"},
	}); got != string(format.FormatUnknown) {
		t.Fatalf("detectFormat() = %q, want unknown", got)
	}

	if got := detectFormat([]metaitem.StorageFileRef{
		{Name: "README.txt", Path: "dataset/README.txt"},
		{Name: "rows.json", Path: "dataset/rows.json"},
	}); got != string(format.FormatJSON) {
		t.Fatalf("detectFormat() = %q, want json", got)
	}
}

func TestTableFileResolverAllowsAuxiliaryFiles(t *testing.T) {
	t.Parallel()

	d := &tableFileItemResolver{}
	files := []metaitem.StorageFileRef{
		{Name: "part-000.parquet", Path: "dataset/part-000.parquet", Size: 10},
		{Name: "_SUCCESS", Path: "dataset/_SUCCESS", Size: 0},
		{Name: "._metadata.crc", Path: "dataset/._metadata.crc", Size: 4},
	}

	if !d.Detect(context.Background(), files, nil) {
		t.Fatal("expected parquet directory with auxiliary files to match")
	}
	info, err := extractTableFileWholeScopeInfo(context.Background(), nil, nil, 1, "dataset", files, nil)
	if err != nil {
		t.Fatalf("extractTableFileWholeScopeInfo() error = %v", err)
	}
	if len(info.RefFiles) != 1 || info.RefFiles[0] != "dataset/part-000.parquet" {
		t.Fatalf("RefFiles = %#v, want only parquet data file", info.RefFiles)
	}
	if info.SizeBytes == nil || *info.SizeBytes != 10 {
		t.Fatalf("SizeBytes = %v, want 10", info.SizeBytes)
	}
}

func TestTableFileResolverRejectsMixedWholeScope(t *testing.T) {
	t.Parallel()

	d := &tableFileItemResolver{}
	files := []metaitem.StorageFileRef{
		{Name: "part-000.parquet", Path: "dataset/dt=2026-05-05/part-000.parquet"},
		{Name: "README.txt", Path: "dataset/README.txt"},
	}
	subdirs := []metaitem.StorageDirectoryRef{{Name: "dt=2026-05-05", Path: "dataset/dt=2026-05-05/"}}

	if d.Detect(context.Background(), files, subdirs) {
		t.Fatal("expected mixed whole scope to be rejected")
	}
}

func TestTableFileResolverResolvesWholeScopeFromRecursiveScope(t *testing.T) {
	t.Parallel()

	d := &tableFileItemResolver{}
	result, err := d.ResolveItems(context.Background(), metaitem.DirectoryResolveInput{
		DirPath: "dataset",
		Subdirs: []metaitem.StorageDirectoryRef{
			{Name: "dt=2026-05-05", Path: "dataset/dt=2026-05-05/"},
		},
		RecursiveFiles: []metaitem.StorageFileRef{
			{Name: "part-000.parquet", Path: "dataset/dt=2026-05-05/part-000.parquet", Size: 10},
		},
		RecursiveSubdirs: []metaitem.StorageDirectoryRef{
			{Name: "dt=2026-05-05", Path: "dataset/dt=2026-05-05/"},
		},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if result == nil || len(result.Items) != 1 {
		t.Fatalf("ResolveItems() = %#v, want one item", result)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutWhole {
		t.Fatalf("Layout = %q, want whole", item.Layout)
	}
	if item.ScopePath != "dataset" || item.PhysicalPath != "dataset" {
		t.Fatalf("paths = scope %q physical %q, want dataset", item.ScopePath, item.PhysicalPath)
	}
	if !result.Exclusive {
		t.Fatal("expected directory tree result to be exclusive")
	}
	if !result.Claims["dataset/dt=2026-05-05/part-000.parquet"] {
		t.Fatalf("claims = %#v, want recursive parquet ref", result.Claims)
	}
}

func TestTableFileResolverRejectsSiblingIndependentParquetFiles(t *testing.T) {
	t.Parallel()

	d := &tableFileItemResolver{}
	files := []metaitem.StorageFileRef{
		{Name: "sales.parquet", Path: "dataset/sales.parquet"},
		{Name: "customers.parquet", Path: "dataset/customers.parquet"},
	}

	if d.Detect(context.Background(), files, nil) {
		t.Fatal("expected independent sibling parquet files to remain single-file items")
	}
}

func TestExtractJSONSingleTableFileItemStrictRequiresRecordCollection(t *testing.T) {
	reader := staticContentReader{content: `{"name":"plain"}`}

	for _, name := range []string{"plain.json", "plain.jsonl", "plain.ndjson"} {
		_, err := ExtractSingleTableFileItemStrict(context.Background(), reader, nil, 1, name, 10, false)
		if !format.IsProviderNotApplicableError(err) {
			t.Fatalf("%s error = %v, want ProviderNotApplicableError", name, err)
		}
	}
}

func TestEnrichSingleTableFileItemKeepsPlainJSONObjectAsDocument(t *testing.T) {
	content := `{"name":"plain"}`
	size := int64(len(content))
	item := &metaitem.DetectedItem{
		ResolvedItem: dataitem.ResolvedItem{
			Layout:             format.LayoutSingle,
			DataType:           datatype.Document,
			Format:             string(format.FormatJSON),
			PrimaryContentPath: "plain.json",
			SizeBytes:          &size,
		},
		PhysicalPath: "plain.json",
	}

	enriched, ok, err := EnrichSingleTableFileItem(
		context.Background(),
		staticContentReader{content: content},
		nil,
		1,
		item,
		"plain.json",
		size,
		false,
		"",
		nil,
		func(path string) plugin.EngineCatalogPath {
			return plugin.FileItemPath(1, path)
		},
	)
	if err != nil {
		t.Fatalf("EnrichSingleTableFileItem() error = %v, want plain JSON to remain a document", err)
	}
	if ok {
		t.Fatal("EnrichSingleTableFileItem() upgraded plain JSON to table")
	}
	if enriched != item || enriched.DataType != datatype.Document || enriched.Format != string(format.FormatJSON) {
		t.Fatalf("enriched = %#v, want original JSON document", enriched)
	}
}

func TestEnrichSingleTableFileItemRejectsMalformedJSONRecordCollection(t *testing.T) {
	content := `[{"id":1 invalid}]`
	size := int64(len(content))
	item := &metaitem.DetectedItem{
		ResolvedItem: dataitem.ResolvedItem{
			Layout:             format.LayoutSingle,
			DataType:           datatype.Document,
			Format:             string(format.FormatJSON),
			PrimaryContentPath: "broken.json",
			SizeBytes:          &size,
		},
		PhysicalPath: "broken.json",
	}

	_, _, err := EnrichSingleTableFileItem(
		context.Background(),
		staticContentReader{content: content},
		nil,
		1,
		item,
		"broken.json",
		size,
		false,
		"",
		nil,
		func(path string) plugin.EngineCatalogPath {
			return plugin.FileItemPath(1, path)
		},
	)
	if err == nil || format.IsProviderNotApplicableError(err) {
		t.Fatalf("error = %v, want malformed record collection parse error", err)
	}
}

func TestEnrichSingleTableFileItemKeepsJSONCConfigurationAsDocument(t *testing.T) {
	content := "{\n  // VS Code launch configuration\n  \"version\": \"0.2.0\",\n  \"configurations\": []\n}"
	size := int64(len(content))
	item := &metaitem.DetectedItem{ResolvedItem: dataitem.ResolvedItem{
		Layout: format.LayoutSingle, DataType: datatype.Document, Format: string(format.FormatJSON), PrimaryContentPath: ".vscode/launch.json", SizeBytes: &size,
	}}
	enriched, ok, err := EnrichSingleTableFileItem(context.Background(), staticContentReader{content: content}, nil, 1, item, ".vscode/launch.json", size, false, "", nil, func(path string) plugin.EngineCatalogPath {
		return plugin.FileItemPath(1, path)
	})
	if err != nil || ok || enriched != item {
		t.Fatalf("JSONC enrichment = item:%#v table:%v err:%v, want original document", enriched, ok, err)
	}
}

func TestHasJSONCCommentIgnoresURLInString(t *testing.T) {
	if hasJSONCComment([]byte(`{"url":"https://example.com/a"}`)) {
		t.Fatal("URL inside JSON string was treated as a comment")
	}
	if !hasJSONCComment([]byte(`{"url":"https://example.com/a" // comment\n}`)) {
		t.Fatal("JSONC comment was not detected")
	}
}

func TestEnrichResourceAttributesDetectsTableFormatFromContent(t *testing.T) {
	content := buildMetaitemParquetRows(t, testMetaitemParquetRow{ID: 1, Name: "Alice"})
	size := int64(len(content))
	item := &metaitem.DetectedItem{
		ResolvedItem: dataitem.ResolvedItem{
			Layout:             format.LayoutSingle,
			DataType:           datatype.Unknown,
			Format:             string(format.FormatUnknown),
			PrimaryContentPath: "lake3",
			SizeBytes:          &size,
		},
		PhysicalPath: "lake3",
		Attributes:   map[string]interface{}{},
	}

	enriched, _, err := EnrichResourceAttributes(context.Background(), map[string]interface{}{}, ResourceAttributesInput{
		ContentReader: staticContentReader{content: string(content)}, EngineID: 1,
		Item: item, PhysicalPath: "lake3", SizeBytes: size,
		EngineCatalogPathFor: func(path string) plugin.EngineCatalogPath {
			return plugin.FileItemPath(1, path)
		},
	})
	if err != nil {
		t.Fatalf("EnrichSingleTableFileItem() error = %v", err)
	}
	if enriched.Format != string(format.FormatParquet) {
		t.Fatalf("Format = %q, want parquet", enriched.Format)
	}
	if enriched.DataType != datatype.Table {
		t.Fatalf("DataType = %q, want table", enriched.DataType)
	}
	if len(enriched.Fields) == 0 {
		t.Fatal("expected parquet fields")
	}
}

func TestExtractSingleParquetFileWritesGeoParquetSpatialAttributes(t *testing.T) {
	content := buildMetaitemGeoParquetRows(t, testMetaitemGeoParquetRow{ID: 1, Shape: []byte{1, 1, 0, 0, 0}})
	info, err := ExtractSingleTableFileItem(context.Background(), staticContentReader{content: string(content)}, nil, 1, "roads.parquet", int64(len(content)), false)
	if err != nil {
		t.Fatalf("ExtractSingleTableFileItem() error = %v", err)
	}
	spatial := commonJSON.Section(info.Attributes, "capabilities.spatial")
	if spatial["primary_geometry_column"] != "shape" || spatial["crs_ref"] != "OGC:CRS84" {
		t.Fatalf("spatial = %#v, want shape and OGC:CRS84", spatial)
	}
	fields := commonJSON.InterfaceSlice(commonJSON.Section(info.Attributes, "type_info.table")["fields"])
	foundGeometry := false
	for _, raw := range fields {
		field := commonJSON.InterfaceMap(raw)
		if field["name"] == "shape" && field["type"] == "geometry" {
			foundGeometry = true
		}
	}
	if !foundGeometry {
		t.Fatalf("table fields = %#v, want shape geometry", fields)
	}
	geo := commonJSON.Section(info.Attributes, "format_info.parquet.geo")
	if geo["version"] != "1.1.0" || geo["primary_column"] != "shape" {
		t.Fatalf("format_info.parquet.geo = %#v", geo)
	}
}

func TestExtractSingleParquetFileDoesNotHideUnsupportedGeoParquet(t *testing.T) {
	metadata := map[string]interface{}{
		"version":        "2.0.0",
		"primary_column": "shape",
		"columns": map[string]interface{}{
			"shape": map[string]interface{}{"encoding": "WKB", "geometry_types": []string{"Point"}},
		},
	}
	content := buildMetaitemGeoParquetRowsWithMetadata(t, metadata, testMetaitemGeoParquetRow{ID: 1, Shape: []byte{1}})
	_, err := ExtractSingleTableFileItem(context.Background(), staticContentReader{content: string(content)}, nil, 1, "roads.parquet", int64(len(content)), false)
	if err == nil || !format.IsDefinitiveParseError(err) || !strings.Contains(err.Error(), "unsupported geoparquet version") {
		t.Fatalf("ExtractSingleTableFileItem() error = %v, want definitive unsupported GeoParquet error", err)
	}
}

func TestExtractJSONSingleTableFileItemStrictAcceptsObjectArray(t *testing.T) {
	reader := staticContentReader{content: `[
		{"id":"1","name":"A","area":"356.16704388138885"},
		{"id":"2","name":"B","area":"129.1114944814742"}
	]`}

	info, err := ExtractSingleTableFileItemStrict(context.Background(), reader, nil, 1, "converted-data.json", 10, false)
	if err != nil {
		t.Fatalf("ExtractSingleTableFileItemStrict() error = %v", err)
	}
	if info.DataType != datatype.Table || info.Format != string(format.FormatJSON) {
		t.Fatalf("info = %#v", info)
	}
	table := commonJSON.Section(info.Attributes, "type_info.table")
	if commonJSON.InterfaceInt64(table["row_count"]) != 2 {
		t.Fatalf("table attrs = %#v", table)
	}
	if spatial := commonJSON.Section(info.Attributes, "capabilities.spatial"); len(spatial) != 0 {
		t.Fatalf("spatial should be empty: %#v", spatial)
	}
}

func TestExtractJSONLinesSingleTableFileItem(t *testing.T) {
	content := "{\"order_id\":\"DEMO0001\",\"amount\":\"299.00\",\"paid\":true,\"note\":null}\n" +
		"{\"order_id\":\"DEMO0002\",\"amount\":\"1301.00\",\"paid\":false,\"note\":\"含中文备注\"}\n"
	for _, name := range []string{"订单.ndjson", "orders.jsonl"} {
		t.Run(name, func(t *testing.T) {
			info, err := ExtractSingleTableFileItemStrict(context.Background(), staticContentReader{content: content}, nil, 1, name, int64(len(content)), false)
			if err != nil {
				t.Fatal(err)
			}
			if info.DataType != datatype.Table || info.Format != string(format.FormatJSON) || info.Layout != format.LayoutSingle {
				t.Fatalf("JSON Lines identity = %#v", info)
			}
			table := commonJSON.Section(info.Attributes, "type_info.table")
			if commonJSON.InterfaceInt64(table["row_count"]) != 2 || len(commonJSON.InterfaceSlice(table["fields"])) != 4 {
				t.Fatalf("table = %#v, want 2 rows and 4 fields", table)
			}
			fields := commonJSON.InterfaceSlice(table["fields"])
			for _, raw := range fields {
				field := commonJSON.InterfaceMap(raw)
				wantType := "string"
				if field["name"] == "paid" {
					wantType = "bool"
				}
				if field["type"] != wantType || (field["name"] == "note" && field["nullable"] != true) {
					t.Fatalf("field lost its JSON Lines type or nullability: %#v", field)
				}
			}
		})
	}
}

func TestExtractJSONSingleTableFileItemStrictWritesSpatialOnlyWhenGeometryExists(t *testing.T) {
	reader := staticContentReader{content: `{
		"type": "FeatureCollection",
		"bbox": [1, 2, 3, 4],
		"features": [
			{"type":"Feature","geometry":{"type":"Point","coordinates":[1,2]},"properties":{"name":"A"}}
		]
	}`}

	info, err := ExtractSingleTableFileItemStrict(context.Background(), reader, nil, 1, "roads.geojson", 10, false)
	if err != nil {
		t.Fatalf("ExtractSingleTableFileItemStrict() error = %v", err)
	}
	if info.DataType != datatype.Table || info.Format != string(format.FormatGeoJSON) {
		t.Fatalf("info = %#v", info)
	}
	spatial := commonJSON.Section(info.Attributes, "capabilities.spatial")
	if spatial["primary_geometry_column"] != "geometry" {
		t.Fatalf("spatial = %#v", spatial)
	}
	if extent := commonJSON.InterfaceFloat64Slice(spatial["extent"]); len(extent) != 4 || extent[0] != 1 || extent[3] != 4 {
		t.Fatalf("extent = %#v", spatial["extent"])
	}
}

func TestExtractJSONSingleTableFileItemStrictPromotesJSONSuffixGeoJSONContent(t *testing.T) {
	reader := staticContentReader{content: `{
		"type": "FeatureCollection",
		"features": [
			{"type":"Feature","geometry":{"type":"Point","coordinates":[1,2]},"properties":{"name":"A"}}
		]
	}`}

	info, err := ExtractSingleTableFileItemStrict(context.Background(), reader, nil, 1, "roads.json", 10, false)
	if err != nil {
		t.Fatalf("ExtractSingleTableFileItemStrict() error = %v", err)
	}
	if info.DataType != datatype.Table || info.Format != string(format.FormatGeoJSON) {
		t.Fatalf("info = %#v", info)
	}
	if geojsonInfo := commonJSON.Section(info.Attributes, "format_info.geojson"); geojsonInfo["structure"] != "geojson_feature_collection" {
		t.Fatalf("format_info.geojson = %#v", geojsonInfo)
	}
	if jsonInfo := commonJSON.Section(info.Attributes, "format_info.json"); len(jsonInfo) != 0 {
		t.Fatalf("format_info.json should be empty for promoted GeoJSON: %#v", jsonInfo)
	}
}

func TestExtractJSONSingleTableFileItemStrictDoesNotWriteSpatialWithoutGeometry(t *testing.T) {
	reader := staticContentReader{content: `{
		"type": "FeatureCollection",
		"features": [
			{"type":"Feature","properties":{"name":"A"}}
		]
	}`}

	info, err := ExtractSingleTableFileItemStrict(context.Background(), reader, nil, 1, "rows.geojson", 10, false)
	if err != nil {
		t.Fatalf("ExtractSingleTableFileItemStrict() error = %v", err)
	}
	if info.DataType != datatype.Table || info.Format != string(format.FormatGeoJSON) {
		t.Fatalf("info = %#v", info)
	}
	if spatial := commonJSON.Section(info.Attributes, "capabilities.spatial"); len(spatial) != 0 {
		t.Fatalf("spatial should be empty: %#v", spatial)
	}
}

type staticContentReader struct {
	content string
}

func (r staticContentReader) Type() string         { return "static" }
func (r staticContentReader) DisplayName() string  { return "static" }
func (r staticContentReader) EngineOrigin() string { return "general" }
func (r staticContentReader) TestConnection(context.Context, plugin.ConnectionInfo) error {
	return nil
}
func (r staticContentReader) ValidateConnectionInfo(plugin.ConnectionInfo) error { return nil }
func (r staticContentReader) DefaultPort() int                                   { return 0 }
func (r staticContentReader) RequiredFields() []string                           { return nil }
func (r staticContentReader) SensitiveFields() []string                          { return nil }
func (r staticContentReader) Capabilities() plugin.EngineCapabilities {
	return plugin.EngineCapabilities{}
}
func (r staticContentReader) StoreSemantics() plugin.StoreSemantics { return plugin.StoreSemantics{} }
func (r staticContentReader) OpenContent(context.Context, plugin.ConnectionInfo, plugin.EngineCatalogPath, plugin.ReadOptions) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(r.content)), nil
}

type mapContentReader struct {
	content map[string][]byte
}

func (r mapContentReader) Type() string         { return "map" }
func (r mapContentReader) DisplayName() string  { return "map" }
func (r mapContentReader) EngineOrigin() string { return "general" }
func (r mapContentReader) TestConnection(context.Context, plugin.ConnectionInfo) error {
	return nil
}
func (r mapContentReader) ValidateConnectionInfo(plugin.ConnectionInfo) error { return nil }
func (r mapContentReader) DefaultPort() int                                   { return 0 }
func (r mapContentReader) RequiredFields() []string                           { return nil }
func (r mapContentReader) SensitiveFields() []string                          { return nil }
func (r mapContentReader) Capabilities() plugin.EngineCapabilities {
	return plugin.EngineCapabilities{}
}
func (r mapContentReader) StoreSemantics() plugin.StoreSemantics { return plugin.StoreSemantics{} }
func (r mapContentReader) OpenContent(_ context.Context, _ plugin.ConnectionInfo, path plugin.EngineCatalogPath, _ plugin.ReadOptions) (io.ReadCloser, error) {
	data, ok := r.content[path.StringPath()]
	if !ok {
		return nil, fmt.Errorf("content not found: %s", path.StringPath())
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

type scopeOnlyTestFormatPlugin struct {
	formatType format.FormatType
}

func (p scopeOnlyTestFormatPlugin) Format() format.FormatType {
	return p.formatType
}

func (p scopeOnlyTestFormatPlugin) Descriptor() format.FormatDescriptor {
	return format.FormatDescriptor{
		ID:       string(p.formatType),
		Format:   p.formatType,
		DataType: datatype.Table,
		Layouts:  []string{format.LayoutWhole},
		Identification: format.FormatIdentification{
			Extensions: []string{".scopeonlytable"},
		},
	}
}

func (p scopeOnlyTestFormatPlugin) DescribeTableScope(context.Context, contentio.Reader, contentio.Ref, *format.ParseOptions) (*format.TableDescribeResult, error) {
	return &format.TableDescribeResult{
		Table: &datatype.TableInfo{
			Fields: []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeString}},
		},
	}, nil
}

type testMetaitemParquetRow struct {
	ID   int64  `parquet:"id"`
	Name string `parquet:"name"`
}

type testMetaitemGeoParquetRow struct {
	ID    int64  `parquet:"id"`
	Shape []byte `parquet:"shape"`
}

func buildMetaitemParquetRows(t *testing.T, rows ...testMetaitemParquetRow) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := parquetgo.NewGenericWriter[testMetaitemParquetRow](&buf)
	if _, err := writer.Write(rows); err != nil {
		t.Fatalf("write parquet rows: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close parquet writer: %v", err)
	}
	return buf.Bytes()
}

func buildMetaitemGeoParquetRows(t *testing.T, rows ...testMetaitemGeoParquetRow) []byte {
	t.Helper()
	metadata := map[string]interface{}{
		"version":        "1.1.0",
		"primary_column": "shape",
		"columns": map[string]interface{}{
			"shape": map[string]interface{}{
				"encoding":       "WKB",
				"geometry_types": []string{"Point"},
				"bbox":           []float64{100, 20, 110, 30},
			},
		},
	}
	return buildMetaitemGeoParquetRowsWithMetadata(t, metadata, rows...)
}

func buildMetaitemGeoParquetRowsWithMetadata(t *testing.T, metadata map[string]interface{}, rows ...testMetaitemGeoParquetRow) []byte {
	t.Helper()
	encoded, err := json.Marshal(metadata)
	if err != nil {
		t.Fatalf("marshal geoparquet metadata: %v", err)
	}
	var buf bytes.Buffer
	writer := parquetgo.NewGenericWriter[testMetaitemGeoParquetRow](&buf)
	writer.SetKeyValueMetadata("geo", string(encoded))
	if _, err := writer.Write(rows); err != nil {
		t.Fatalf("write geoparquet rows: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close geoparquet writer: %v", err)
	}
	return buf.Bytes()
}

func TestExtractUTF16DelimitedTableEncodingWithoutByteIndex(t *testing.T) {
	for _, ext := range []string{"csv", "tsv"} {
		delim := ","
		if ext == "tsv" {
			delim = "\t"
		}
		for _, littleEndian := range []bool{true, false} {
			var order binary.ByteOrder = binary.BigEndian
			encoding := "utf-16be"
			if littleEndian {
				order, encoding = binary.LittleEndian, "utf-16le"
			}
			source := "\"id\"" + delim + "名称\r\n1" + delim + "城市😀\r\n"
			var data bytes.Buffer
			_ = binary.Write(&data, order, uint16(0xfeff))
			for _, unit := range utf16.Encode([]rune(source)) {
				_ = binary.Write(&data, order, unit)
			}
			info, err := ExtractSingleTableFileItem(context.Background(), staticContentReader{content: data.String()}, nil, 1, "sample."+ext, int64(data.Len()), true)
			if err != nil {
				t.Fatal(err)
			}
			if got := commonJSON.String(info.Attributes, "format_info."+ext, "encoding"); got != encoding {
				t.Fatalf("encoding = %s, want %s", got, encoding)
			}
			if got := commonJSON.Int64(info.Attributes, "type_info.table", "row_count"); got != 1 {
				t.Fatalf("row count = %d", got)
			}
			if _, ok := info.Attributes["access_index"]; ok {
				t.Fatalf("UTF-16 cannot publish a byte index: %#v", info.Attributes)
			}
			if len(info.Fields) != 2 || info.Fields[1].Name != "名称" {
				t.Fatalf("fields = %#v", info.Fields)
			}
		}
	}
}

func TestGeoJSONCRS84ReachesStandardSpatialFactsWithoutInferredSRID(t *testing.T) {
	content := `{"type":"FeatureCollection","crs":{"type":"name","properties":{"name":"urn:ogc:def:crs:OGC:1.3:CRS84"}},"features":[{"type":"Feature","geometry":{"type":"Polygon","coordinates":[[[120,30],[122,30],[122,32],[120,32],[120,30]]]},"properties":{}}]}`
	info, err := ExtractSingleTableFileItemStrict(context.Background(), staticContentReader{content: content}, nil, 1, "faces.geojson", int64(len(content)), false)
	if err != nil {
		t.Fatal(err)
	}
	spatial := datatype.SpatialInfoFromPayload(commonJSON.Section(info.Attributes, "capabilities.spatial"))
	if spatial == nil || spatial.PrimaryCRSRef() != "OGC:CRS84" || spatial.PrimaryGeometry().SRID != nil {
		t.Fatalf("standard spatial facts lost CRS84: %#v", info.Attributes)
	}
	if commonJSON.String(info.Attributes, "format_info.geojson", "crs") != "urn:ogc:def:crs:OGC:1.3:CRS84" {
		t.Fatalf("source declaration lost: %#v", info.Attributes)
	}
}

func TestDecimalIntegerFileMetadata(t *testing.T) {
	for _, tc := range []struct{ name, data string }{
		{"large.csv", "v\n1\n9223372036854775808\n-12345678901234567890123456789012345678\n"},
		{"large.json", `[{"v":1},{"v":9223372036854775808},{"v":-12345678901234567890123456789012345678}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, err := ExtractSingleTableFileItem(t.Context(), staticContentReader{content: tc.data}, nil, 1, tc.name, int64(len(tc.data)), false)
			if err != nil {
				t.Fatal(err)
			}
			table := commonJSON.Section(info.Attributes, "type_info.table")
			fields := commonJSON.InterfaceSlice(table["fields"])
			if len(fields) != 1 {
				t.Fatalf("fields=%v", fields)
			}
			f := commonJSON.InterfaceMap(fields[0])
			if f["type"] != "decimal" || commonJSON.InterfaceInt64(f["precision"]) != 38 || commonJSON.InterfaceInt64(f["scale"]) != 0 {
				t.Fatal(f)
			}
		})
	}
}
