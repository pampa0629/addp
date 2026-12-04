package jsonformat

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
	"github.com/addp/common/resume"
)

func TestJSONPluginImplementsTargetInterfaces(t *testing.T) {
	plugin := NewPlugin(nil)
	var _ format.FormatPlugin = plugin
	var _ format.FormatInfoProvider = plugin
	var _ format.DocumentInfoProvider = plugin
	var _ format.DocumentTextReader = plugin
	var _ format.TableInfoProvider = plugin
	var _ format.TableSampleReader = plugin
	var _ format.TableReaderProvider = plugin
	var _ format.TableWriterProvider = plugin
}

func TestJSONPluginReadDocumentText(t *testing.T) {
	plugin := NewPlugin(nil)

	got, truncated, err := plugin.ReadDocumentText(context.Background(), strings.NewReader("\ufeff{\"name\":\"测试\",\"enabled\":true}"), 1024, nil)
	if err != nil {
		t.Fatalf("ReadDocumentText failed: %v", err)
	}
	if truncated {
		t.Fatal("ReadDocumentText truncated = true, want false")
	}
	if got != `{"name":"测试","enabled":true}` {
		t.Fatalf("ReadDocumentText = %q", got)
	}
}

func TestJSONPluginReadDocumentTextTruncates(t *testing.T) {
	plugin := NewPlugin(nil)

	got, truncated, err := plugin.ReadDocumentText(context.Background(), strings.NewReader(`{"name":"abcdef"}`), 8, nil)
	if err != nil {
		t.Fatalf("ReadDocumentText failed: %v", err)
	}
	if !truncated {
		t.Fatal("ReadDocumentText truncated = false, want true")
	}
	if got != `{"name":` {
		t.Fatalf("ReadDocumentText = %q", got)
	}
}

func TestJSONPluginDescribeFormatKeepsGeoJSONOutOfJSONInfo(t *testing.T) {
	plugin := NewPlugin(nil)

	docInfo, err := plugin.DescribeFormat(context.Background(), strings.NewReader(`{"name":"A"}`), nil)
	if err != nil {
		t.Fatalf("DescribeFormat(document) failed: %v", err)
	}
	if docInfo["structure"] != StructureDocument {
		t.Fatalf("document structure = %#v", docInfo)
	}

	fcInfo, err := plugin.DescribeFormat(context.Background(), strings.NewReader(`{"type":"FeatureCollection","features":[{"type":"Feature","geometry":{"type":"Point","coordinates":[1,2]},"properties":{}}]}`), nil)
	if err != nil {
		t.Fatalf("DescribeFormat(feature collection) failed: %v", err)
	}
	if fcInfo["structure"] != StructureDocument {
		t.Fatalf("feature collection info = %#v", fcInfo)
	}
}

func TestJSONPluginDescribeTableReportsPlainObjectAsNotApplicable(t *testing.T) {
	_, err := NewPlugin(nil).DescribeTable(context.Background(), strings.NewReader(`{"name":"plain"}`), nil)
	if !format.IsProviderNotApplicableError(err) {
		t.Fatalf("DescribeTable() error = %v, want ProviderNotApplicableError", err)
	}
}

func TestJSONPluginDescribeAndSampleObjectArray(t *testing.T) {
	data := `[
		{"id":"1","name":"A","area":"356.16704388138885"},
		{"id":"2","name":"B","area":"129.1114944814742"}
	]`
	plugin := NewPlugin(nil)

	info, err := plugin.DescribeTable(context.Background(), strings.NewReader(data), nil)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	if info.Table.RowCount == nil || *info.Table.RowCount != 2 {
		t.Fatalf("row count = %v, want 2", info.Table.RowCount)
	}
	if info.Spatial != nil {
		t.Fatalf("spatial extension should be absent: %#v", info.Spatial)
	}
	for _, name := range []string{"id", "name", "area"} {
		if field := info.Table.GetField(name); field == nil {
			t.Fatalf("field %q missing: %#v", name, info.Table.Fields)
		}
	}

	rows, err := plugin.SampleTable(context.Background(), strings.NewReader(data), 1, 1, nil)
	if err != nil {
		t.Fatalf("SampleTable failed: %v", err)
	}
	if len(rows) != 1 || rows[0]["name"] != "B" {
		t.Fatalf("rows = %#v, want second object", rows)
	}
}

func TestJSONLinesPreservesStructuredNumbersAcrossPagesAndBatches(t *testing.T) {
	ctx := context.Background()
	payloads := []string{
		`{"counter":12345678901234567890123456789012345601,"optional":null,"samples":[{"seq":9007199254740993},null]}`,
		`{"counter":12345678901234567890123456789012345602,"samples":[{"seq":9007199254740994},["状态",1]]}`,
		`{"counter":12345678901234567890123456789012345603,"late":{"value":0.123456789012345678901},"samples":[]}`,
	}
	var source strings.Builder
	for _, payload := range payloads {
		source.WriteString(`{"payload":` + payload + "}\n")
	}
	plugin := NewPlugin(nil)
	reader, err := plugin.OpenTableReader(ctx, strings.NewReader(source.String()), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reader.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	for i, want := range payloads {
		streamed, err := reader.ReadRows(ctx, 1)
		if err != nil || len(streamed) != 1 {
			t.Fatalf("batch %d: rows=%d err=%v", i, len(streamed), err)
		}
		paged, err := plugin.SampleTable(ctx, strings.NewReader(source.String()), int64(i), 1, nil)
		if err != nil || len(paged) != 1 {
			t.Fatalf("page %d: rows=%d err=%v", i, len(paged), err)
		}
		for _, row := range []map[string]interface{}{streamed[0], paged[0]} {
			got, err := json.Marshal(row["payload"])
			if err != nil || string(got) != want {
				t.Fatalf("row %d payload=%s err=%v, want %s", i, got, err, want)
			}
		}
	}
}

func TestJSONPluginFieldSelection(t *testing.T) {
	data := `[
		{"id":1,"name":"A","area":10},
		{"id":2,"name":"B","area":20}
	]`
	opts := format.DefaultParseOptions()
	opts.FieldSelection = &format.FieldSelectionOptions{Include: []string{"name", "id"}}
	plugin := NewPlugin(nil)

	info, err := plugin.DescribeTable(context.Background(), strings.NewReader(data), opts)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	if len(info.Table.Fields) != 2 || info.Table.Fields[0].Name != "name" || info.Table.Fields[1].Name != "id" {
		t.Fatalf("fields = %#v, want name,id", info.Table.Fields)
	}

	rows, err := plugin.SampleTable(context.Background(), strings.NewReader(data), 0, 1, opts)
	if err != nil {
		t.Fatalf("SampleTable failed: %v", err)
	}
	if len(rows) != 1 || len(rows[0]) != 2 || rows[0]["name"] != "A" {
		t.Fatalf("rows = %#v, want selected name/id", rows)
	}
	if _, ok := rows[0]["area"]; ok {
		t.Fatalf("rows = %#v, area should be pruned", rows)
	}

	reader, err := plugin.OpenTableReader(context.Background(), strings.NewReader(data), opts)
	if err != nil {
		t.Fatalf("OpenTableReader failed: %v", err)
	}
	defer reader.Close(context.Background())
	readRows, err := reader.ReadRows(context.Background(), 2)
	if err != nil {
		t.Fatalf("ReadRows failed: %v", err)
	}
	if len(readRows) != 2 || len(readRows[0]) != 2 || readRows[0]["name"] != "A" {
		t.Fatalf("read rows = %#v, want selected rows", readRows)
	}
	if fields := reader.Fields(); len(fields) != 2 || fields[0].Name != "name" {
		t.Fatalf("fields = %#v, want selected fields", fields)
	}
}

func TestJSONPluginFieldSelectionMissingFieldErrors(t *testing.T) {
	opts := format.DefaultParseOptions()
	opts.FieldSelection = &format.FieldSelectionOptions{Include: []string{"missing"}}
	_, err := NewPlugin(nil).DescribeTable(context.Background(), strings.NewReader(`[{"id":1}]`), opts)
	if err == nil {
		t.Fatal("DescribeTable succeeded, want missing field error")
	}
}

func TestJSONPluginOpenTableReaderObjectArray(t *testing.T) {
	data := `[{"id":1,"name":"A"},{"id":2,"name":"B"}]`
	plugin := NewPlugin(nil)

	reader, err := plugin.OpenTableReader(context.Background(), strings.NewReader(data), nil)
	if err != nil {
		t.Fatalf("OpenTableReader failed: %v", err)
	}
	defer reader.Close(context.Background())

	rows, err := reader.ReadRows(context.Background(), 1)
	if err != nil {
		t.Fatalf("ReadRows first batch failed: %v", err)
	}
	if len(rows) != 1 || rows[0]["name"] != "A" {
		t.Fatalf("first rows = %#v, want A", rows)
	}
	rows, err = reader.ReadRows(context.Background(), 10)
	if err != nil {
		t.Fatalf("ReadRows second batch failed: %v", err)
	}
	if len(rows) != 1 || rows[0]["name"] != "B" {
		t.Fatalf("second rows = %#v, want B", rows)
	}
	rows, err = reader.ReadRows(context.Background(), 10)
	if err != nil {
		t.Fatalf("ReadRows EOF batch failed: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("EOF rows = %#v, want empty", rows)
	}
}

func TestJSONPluginOpenTableReaderLines(t *testing.T) {
	data := "{\"id\":1,\"name\":\"A\"}\n{\"id\":2,\"name\":\"B\"}\n"
	plugin := NewPlugin(nil)

	reader, err := plugin.OpenTableReader(context.Background(), strings.NewReader(data), nil)
	if err != nil {
		t.Fatalf("OpenTableReader failed: %v", err)
	}
	defer reader.Close(context.Background())

	rows, err := reader.ReadRows(context.Background(), 10)
	if err != nil {
		t.Fatalf("ReadRows failed: %v", err)
	}
	if len(rows) != 2 || rows[0]["name"] != "A" || rows[1]["name"] != "B" {
		t.Fatalf("rows = %#v, want A/B", rows)
	}
}

func TestJSONPluginRejectsResumeMarker(t *testing.T) {
	plugin := NewPlugin(nil)
	parseOpts := format.DefaultParseOptions()
	parseOpts.ResumeMarker = &resume.Marker{Version: resume.MarkerVersionV1}
	if _, err := plugin.OpenTableReader(context.Background(), strings.NewReader(`[{"id":1}]`), parseOpts); err == nil {
		t.Fatal("OpenTableReader succeeded with resume marker, want explicit unsupported error")
	}

	writeOpts := format.DefaultWriteOptions()
	writeOpts.ResumeMarker = &resume.Marker{Version: resume.MarkerVersionV1}
	if _, err := plugin.OpenTableWriter(context.Background(), &bytes.Buffer{}, &datatype.TableInfo{
		Fields: []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeInt}},
	}, writeOpts); err == nil {
		t.Fatal("OpenTableWriter succeeded with resume marker, want explicit unsupported error")
	}
}

func TestJSONPluginOpenTableWriterArray(t *testing.T) {
	plugin := NewPlugin(nil)
	tableInfo := &datatype.TableInfo{
		Fields: []datatype.FieldInfo{
			{Name: "id", Type: datatype.FieldTypeInt},
			{Name: "name", Type: datatype.FieldTypeString},
		},
	}
	var buf bytes.Buffer

	writer, err := plugin.OpenTableWriter(context.Background(), &buf, tableInfo, nil)
	if err != nil {
		t.Fatalf("OpenTableWriter failed: %v", err)
	}
	if err := writer.WriteRows(context.Background(), []map[string]interface{}{
		{"id": 1, "name": "A", "extra": "ignored"},
		{"id": 2, "name": "B"},
	}); err != nil {
		t.Fatalf("WriteRows failed: %v", err)
	}
	if err := writer.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	var rows []map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &rows); err != nil {
		t.Fatalf("unmarshal output failed: %v; output=%s", err, buf.String())
	}
	if len(rows) != 2 || rows[0]["name"] != "A" || rows[1]["name"] != "B" {
		t.Fatalf("rows = %#v, want A/B", rows)
	}
	if _, ok := rows[0]["extra"]; ok {
		t.Fatalf("tableInfo field filtering failed: %#v", rows[0])
	}
}

func TestJSONPluginOpenTableWriterLines(t *testing.T) {
	plugin := NewPlugin(nil)
	opts := format.DefaultWriteOptions()
	opts.ExtraParams = map[string]interface{}{"json_mode": "jsonl"}
	var buf bytes.Buffer

	writer, err := plugin.OpenTableWriter(context.Background(), &buf, nil, opts)
	if err != nil {
		t.Fatalf("OpenTableWriter failed: %v", err)
	}
	if err := writer.WriteRows(context.Background(), []map[string]interface{}{
		{"id": 1, "name": "A"},
		{"id": 2, "name": "B"},
	}); err != nil {
		t.Fatalf("WriteRows failed: %v", err)
	}
	if err := writer.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	decoder := json.NewDecoder(strings.NewReader(buf.String()))
	names := []string{}
	for decoder.More() {
		var row map[string]interface{}
		if err := decoder.Decode(&row); err != nil {
			t.Fatalf("decode JSON line failed: %v; output=%s", err, buf.String())
		}
		names = append(names, row["name"].(string))
	}
	if strings.Join(names, ",") != "A,B" {
		t.Fatalf("names = %#v, want A/B", names)
	}
}

func TestJSONPluginObjectArrayDetectsVerifiedWKBGeometry(t *testing.T) {
	data := `[
		{
			"id":"1",
			"SmGeometry":"0101000000000000000000F03F0000000000000040",
			"name":"A"
		}
	]`
	plugin := NewPlugin(nil)

	info, err := plugin.DescribeTable(context.Background(), strings.NewReader(data), nil)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	spatial := info.Spatial
	if spatial == nil {
		t.Fatalf("spatial extension missing")
	}
	if spatial.PrimaryGeometryName() != "SmGeometry" || spatial.PrimaryGeometryType() != "Point" {
		t.Fatalf("spatial = %#v", spatial)
	}
	if srid := spatial.PrimarySRIDValue(); srid != 0 {
		t.Fatalf("plain WKB should not imply SRID, got %d", srid)
	}
	if field := info.Table.GetField("SmGeometry"); field == nil || field.Type != datatype.FieldTypeGeometry {
		t.Fatalf("geometry field = %#v", field)
	}

	rows, err := plugin.SampleTable(context.Background(), strings.NewReader(data), 0, 1, nil)
	if err != nil {
		t.Fatalf("SampleTable failed: %v", err)
	}
	geom, ok := rows[0]["SmGeometry"].(map[string]interface{})
	coords, _ := geom["coordinates"].([]interface{})
	if !ok || geom["type"] != "Point" || geom["wkb"] == "" || len(coords) != 2 {
		t.Fatalf("geometry row value = %#v", rows[0]["SmGeometry"])
	}
}

func TestJSONPluginObjectArrayDetectsEWKBSRID(t *testing.T) {
	data := `[{"id":1,"geom":"` + ewkbPointHex(4326, 1, 2) + `"}]`
	plugin := NewPlugin(nil)

	info, err := plugin.DescribeTable(context.Background(), strings.NewReader(data), nil)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	spatial := info.Spatial
	if spatial == nil {
		t.Fatalf("spatial extension missing")
	}
	if spatial.PrimaryGeometryName() != "geom" || spatial.PrimaryGeometryType() != "Point" || spatial.PrimarySRIDValue() != 4326 {
		t.Fatalf("spatial = %#v", spatial)
	}

	rows, err := plugin.SampleTable(context.Background(), strings.NewReader(data), 0, 1, nil)
	if err != nil {
		t.Fatalf("SampleTable failed: %v", err)
	}
	geom, ok := rows[0]["geom"].(map[string]interface{})
	if !ok || geom["srid"] != int64(4326) {
		t.Fatalf("geometry row value = %#v", rows[0]["geom"])
	}
}

func TestJSONPluginObjectArrayDetectsMultiPolygonWKB(t *testing.T) {
	data := `[{"id":1,"geom":"` + wkbMultiPolygonHex() + `"}]`
	plugin := NewPlugin(nil)

	info, err := plugin.DescribeTable(context.Background(), strings.NewReader(data), nil)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	spatial := info.Spatial
	if spatial == nil || spatial.PrimaryGeometryType() != "MultiPolygon" {
		t.Fatalf("spatial = %#v", spatial)
	}

	rows, err := plugin.SampleTable(context.Background(), strings.NewReader(data), 0, 1, nil)
	if err != nil {
		t.Fatalf("SampleTable failed: %v", err)
	}
	geom, ok := rows[0]["geom"].(map[string]interface{})
	if !ok || geom["type"] != "MultiPolygon" {
		t.Fatalf("geometry row value = %#v", rows[0]["geom"])
	}
	coords, ok := geom["coordinates"].([]interface{})
	if !ok || len(coords) != 1 {
		t.Fatalf("multipolygon coordinates = %#v", geom["coordinates"])
	}
}

func TestJSONPluginDoesNotTreatArbitraryHexAsGeometry(t *testing.T) {
	data := `[{"id":1,"payload":"0102030405060708090A"}]`
	plugin := NewPlugin(nil)

	info, err := plugin.DescribeTable(context.Background(), strings.NewReader(data), nil)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	if spatial := info.Spatial; spatial != nil {
		t.Fatalf("spatial extension should be absent: %#v", spatial)
	}
	if field := info.Table.GetField("payload"); field == nil || field.Type != datatype.FieldTypeString {
		t.Fatalf("payload field = %#v", field)
	}
}

func TestJSONPluginDescribeTableBuildsSparseRowIndex(t *testing.T) {
	data := `[
		{"id":1,"name":"A"},
		{"id":2,"name":"B"},
		{"id":3,"name":"C"},
		{"id":4,"name":"D"}
	]`
	plugin := NewPlugin(nil)
	opts := format.DefaultParseOptions()
	opts.AccessIndexStep = 2

	info, err := plugin.DescribeTable(context.Background(), strings.NewReader(data), opts)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	indexInfo := info.AccessIndex
	if indexInfo == nil {
		t.Fatalf("access index missing")
	}
	index := indexInfo
	if index.Kind != datatype.AccessIndexKindSparseRow || index.RowCount != 4 || len(index.Anchors) != 3 {
		t.Fatalf("index = %#v", index)
	}
	if index.Anchors[1].Row != 2 || index.Anchors[1].ByteOffset <= index.Anchors[0].ByteOffset {
		t.Fatalf("anchors = %#v", index.Anchors)
	}
}

func ewkbPointHex(srid uint32, x, y float64) string {
	var buf bytes.Buffer
	buf.WriteByte(1)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0x20000001))
	_ = binary.Write(&buf, binary.LittleEndian, srid)
	_ = binary.Write(&buf, binary.LittleEndian, x)
	_ = binary.Write(&buf, binary.LittleEndian, y)
	return strings.ToUpper(hex.EncodeToString(buf.Bytes()))
}

func wkbMultiPolygonHex() string {
	var buf bytes.Buffer
	buf.WriteByte(1)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(6))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))
	buf.WriteByte(1)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(3))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(5))
	for _, point := range [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}, {0, 0}} {
		_ = binary.Write(&buf, binary.LittleEndian, point[0])
		_ = binary.Write(&buf, binary.LittleEndian, point[1])
	}
	return strings.ToUpper(hex.EncodeToString(buf.Bytes()))
}
func TestJSONPluginSampleTableFromPositionedReader(t *testing.T) {
	data := `[
		{"id":1,"name":"A"},
		{"id":2,"name":"B"},
		{"id":3,"name":"C"},
		{"id":4,"name":"D"}
	]`
	plugin := NewPlugin(nil)
	opts := format.DefaultParseOptions()
	opts.AccessIndexStep = 2

	info, err := plugin.DescribeTable(context.Background(), strings.NewReader(data), opts)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	index := info.AccessIndex
	start := index.Anchors[1].ByteOffset
	fragment := data[start:]
	tableInfo := format.TableInfoFromDescribeResult(info)
	positioned := format.DefaultParseOptions()
	positioned.TableSample = &format.TableSampleOptions{
		Fields:            tableInfo.Fields,
		InputStartsAtRow:  index.Anchors[1].Row,
		InputIsPositioned: true,
	}

	rows, err := plugin.SampleTable(context.Background(), strings.NewReader(fragment), 3, 1, positioned)
	if err != nil {
		t.Fatalf("SampleTable failed: %v", err)
	}
	if len(rows) != 1 || rows[0]["name"] != "D" {
		t.Fatalf("rows = %#v, want D", rows)
	}
}
