package csv

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/addp/common/datatype"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf16"

	"github.com/addp/common/format"
	"github.com/addp/common/resume"
)

func TestDelimitedWithoutHeaderPreservesFirstRecordAndSourceOffsets(t *testing.T) {
	for _, formatType := range []format.FormatType{format.FormatCSV, format.FormatTSV} {
		t.Run(string(formatType), func(t *testing.T) {
			delimiter := ","
			plugin := NewPlugin(nil)
			if formatType == format.FormatTSV {
				delimiter, plugin = "\t", NewTSVPlugin(nil)
			}
			skip := "ignored record\n"
			first := "1" + delimiter + "\"Alice,\nA\"" + delimiter + "true\n"
			second := "2" + delimiter + "Bobby" + delimiter + "false\n"
			raw := "\xef\xbb\xbf" + skip + first + second
			opts := format.DefaultParseOptions()
			opts.Delimiter = []rune(delimiter)[0]
			opts.HasHeader, opts.SkipRows, opts.AccessIndexStep = false, 1, 1
			info, err := plugin.DescribeTable(t.Context(), strings.NewReader(raw), opts)
			if err != nil {
				t.Fatal(err)
			}
			if info.Table.RowCount == nil || *info.Table.RowCount != 2 || info.Table.Native["has_header"] != false {
				t.Fatalf("headerless table facts lost a record: %#v", info.Table)
			}
			for i, expected := range []datatype.FieldType{datatype.FieldTypeInt, datatype.FieldTypeString, datatype.FieldTypeBool} {
				if len(info.Table.Fields) != 3 || info.Table.Fields[i].Name != fmt.Sprintf("Column%d", i+1) || info.Table.Fields[i].Type != expected {
					t.Fatalf("headerless fields = %#v", info.Table.Fields)
				}
			}
			start := int64(3 + len(skip))
			index := info.AccessIndex
			if index == nil || index.RowCount != 2 || index.HeaderBytes != start || !reflect.DeepEqual(index.Anchors, []datatype.AccessIndexAnchor{
				{Row: 0, ByteOffset: start}, {Row: 1, ByteOffset: start + int64(len(first))}, {Row: 2, ByteOffset: int64(len(raw))},
			}) {
				t.Fatalf("headerless source byte index = %#v", index)
			}
			want := []map[string]interface{}{{"Column1": int64(1), "Column2": "Alice,\nA", "Column3": true},
				{"Column1": int64(2), "Column2": "Bobby", "Column3": false}}
			for offset := int64(0); offset <= 2; offset++ {
				rows, err := plugin.SampleTable(t.Context(), strings.NewReader(raw), offset, 1, opts)
				end := min(offset+1, 2)
				if err != nil || !reflect.DeepEqual(rows, want[offset:end]) {
					t.Fatalf("sample offset %d: %#v, %v", offset, rows, err)
				}
			}
			reader, err := plugin.OpenTableReader(t.Context(), strings.NewReader(raw), opts)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close(t.Context())
			for i := range want {
				rows, err := reader.ReadRows(t.Context(), 1)
				if err != nil || !reflect.DeepEqual(rows, want[i:i+1]) {
					t.Fatalf("reader batch %d: %#v, %v", i, rows, err)
				}
			}
			positioned := *opts
			positioned.SkipRows = 0
			positioned.TableSample = &format.TableSampleOptions{Fields: info.Table.Fields, InputStartsAtRow: 0, InputIsPositioned: true}
			rows, err := plugin.SampleTable(t.Context(), strings.NewReader(raw[start:]), 0, 1, &positioned)
			if err != nil || !reflect.DeepEqual(rows, want[:1]) {
				t.Fatalf("positioned first record = %#v, %v", rows, err)
			}
		})
	}
}

func TestCSVWithoutHeaderDecodedSourcePreservesFirstRecord(t *testing.T) {
	raw := utf16Fixture("1,张三\n2,李四\n", true, true)
	opts := format.DefaultParseOptions()
	opts.HasHeader = false
	plugin := NewPlugin(nil)
	info, err := plugin.DescribeTable(t.Context(), bytes.NewReader(raw), opts)
	if err != nil {
		t.Fatal(err)
	}
	if info.AccessIndex != nil || info.Table.RowCount == nil || *info.Table.RowCount != 2 || info.FormatInfo["encoding"] != "utf-16le" {
		t.Fatalf("decoded headerless facts = %#v", info)
	}
	rows, err := plugin.SampleTable(t.Context(), bytes.NewReader(raw), 0, 1, opts)
	want := []map[string]interface{}{{"Column1": int64(1), "Column2": "张三"}}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("decoded headerless first row = %#v, %v", rows, err)
	}
}

func TestCSVPlugin_DescribeTable(t *testing.T) {
	csvData := `name,age,score,active
Alice,25,95.5,true
Bob,30,87.3,false
Charlie,28,92.1,true`

	reader := strings.NewReader(csvData)
	plugin := NewPlugin(nil)

	tableInfo, err := plugin.DescribeTable(context.Background(), reader, nil)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}

	if len(tableInfo.Table.Fields) != 4 {
		t.Errorf("Expected 4 fields, got %d", len(tableInfo.Table.Fields))
	}

	// 检查字段类型推断
	expectedTypes := map[string]datatype.FieldType{
		"name":   datatype.FieldTypeString,
		"age":    datatype.FieldTypeInt,
		"score":  datatype.FieldTypeDouble, // CSV 浮点数默认为双精度
		"active": datatype.FieldTypeBool,
	}

	for _, field := range tableInfo.Table.Fields {
		if expectedType, ok := expectedTypes[field.Name]; ok {
			if field.Type != expectedType {
				t.Errorf("Field %s: expected type %s, got %s", field.Name, expectedType, field.Type)
			}
		}
	}
}

func TestCSVPlugin_SampleTable(t *testing.T) {
	csvData := `id,name,value
1,Test,100
2,Sample,200`

	reader := strings.NewReader(csvData)
	plugin := NewPlugin(nil)

	records, err := plugin.SampleTable(context.Background(), reader, 0, -1, nil)
	if err != nil {
		t.Fatalf("SampleTable failed: %v", err)
	}

	if len(records) != 2 {
		t.Errorf("Expected 2 records, got %d", len(records))
	}

	// 验证第一条记录
	if records[0]["name"] != "Test" {
		t.Errorf("Expected name='Test', got %v", records[0]["name"])
	}

	// 验证类型转换
	if v, ok := records[0]["id"].(int64); !ok || v != 1 {
		t.Errorf("Expected id=1 (int64), got %v (%T)", records[0]["id"], records[0]["id"])
	}
}

func TestCSVPlugin_FieldSelection(t *testing.T) {
	csvData := `id,name,value
1,Test,100
2,Sample,200`
	opts := format.DefaultParseOptions()
	opts.FieldSelection = &format.FieldSelectionOptions{Include: []string{"name", "id"}}
	plugin := NewPlugin(nil)

	info, err := plugin.DescribeTable(context.Background(), strings.NewReader(csvData), opts)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	if len(info.Table.Fields) != 2 || info.Table.Fields[0].Name != "name" || info.Table.Fields[1].Name != "id" {
		t.Fatalf("fields = %#v, want name,id", info.Table.Fields)
	}

	rows, err := plugin.SampleTable(context.Background(), strings.NewReader(csvData), 0, 1, opts)
	if err != nil {
		t.Fatalf("SampleTable failed: %v", err)
	}
	if len(rows) != 1 || len(rows[0]) != 2 || rows[0]["name"] != "Test" {
		t.Fatalf("rows = %#v, want selected name/id", rows)
	}
	if _, ok := rows[0]["value"]; ok {
		t.Fatalf("rows = %#v, value should be pruned", rows)
	}

	reader, err := plugin.OpenTableReader(context.Background(), strings.NewReader(csvData), opts)
	if err != nil {
		t.Fatalf("OpenTableReader failed: %v", err)
	}
	defer reader.Close(context.Background())
	if fields := reader.Fields(); len(fields) != 2 || fields[0].Name != "name" {
		t.Fatalf("fields = %#v, want selected fields", fields)
	}
	readRows, err := reader.ReadRows(context.Background(), 2)
	if err != nil {
		t.Fatalf("ReadRows failed: %v", err)
	}
	if len(readRows) != 2 || len(readRows[0]) != 2 || readRows[0]["name"] != "Test" {
		t.Fatalf("read rows = %#v, want selected rows", readRows)
	}
}

func TestCSVPlugin_FieldSelectionMissingFieldErrors(t *testing.T) {
	opts := format.DefaultParseOptions()
	opts.FieldSelection = &format.FieldSelectionOptions{Include: []string{"missing"}}
	_, err := NewPlugin(nil).DescribeTable(context.Background(), strings.NewReader("id,name\n1,A\n"), opts)
	if err == nil {
		t.Fatal("DescribeTable succeeded, want missing field error")
	}
}

func TestCSVPlugin_DescribeFormat(t *testing.T) {
	plugin := NewPlugin(nil)
	reader := strings.NewReader("id,name\n1,Alice\n")

	info, err := plugin.DescribeFormat(context.Background(), reader, nil)
	if err != nil {
		t.Fatalf("DescribeFormat failed: %v", err)
	}
	if info["delimiter"] != nil || info["has_header"] != nil {
		t.Fatalf("table native facts should not be in format info: %#v", info)
	}
	if info["column_count"] != 2 {
		t.Fatalf("column_count = %#v, want 2", info["column_count"])
	}
}

func TestCSVPlugin_DescribeTableWritesTableNative(t *testing.T) {
	plugin := NewPlugin(nil)

	info, err := plugin.DescribeTable(context.Background(), strings.NewReader("id,name\n1,Alice\n"), nil)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	if info == nil || info.Table == nil {
		t.Fatalf("DescribeTable() = %#v", info)
	}
	if info.Table.Native["delimiter"] != "," || info.Table.Native["has_header"] != true {
		t.Fatalf("table native = %#v, want delimiter and has_header", info.Table.Native)
	}
	if info.FormatInfo["delimiter"] != nil || info.FormatInfo["has_header"] != nil {
		t.Fatalf("format info should not contain table native facts: %#v", info.FormatInfo)
	}
}

func TestCSVPlugin_ImplementsTargetInterfaces(t *testing.T) {
	plugin := NewPlugin(nil)
	var _ format.FormatPlugin = plugin
	var _ format.FormatInfoProvider = plugin
	var _ format.TableInfoProvider = plugin
	var _ format.TableSampleReader = plugin
	var _ format.TableReaderProvider = plugin
	var _ format.TableWriterProvider = plugin
	if !format.SupportsAccessIndex(plugin.Format(), nil) {
		t.Fatalf("SupportsAccessIndex(%q) = false, want true", plugin.Format())
	}
}

func TestCSVPlugin_OpenTableReader(t *testing.T) {
	plugin := NewPlugin(nil)
	reader, err := plugin.OpenTableReader(context.Background(), strings.NewReader("id,name,active\n1,Alice,true\n2,Bob,false\n"), nil)
	if err != nil {
		t.Fatalf("OpenTableReader failed: %v", err)
	}
	fields := reader.Fields()
	if len(fields) != 3 || fields[1].Name != "name" {
		t.Fatalf("fields = %#v", fields)
	}

	rows, err := reader.ReadRows(context.Background(), 1)
	if err != nil {
		t.Fatalf("ReadRows first batch failed: %v", err)
	}
	if len(rows) != 1 || rows[0]["name"] != "Alice" {
		t.Fatalf("first rows = %#v", rows)
	}

	rows, err = reader.ReadRows(context.Background(), 10)
	if err != nil {
		t.Fatalf("ReadRows second batch failed: %v", err)
	}
	if len(rows) != 1 || rows[0]["active"] != false {
		t.Fatalf("second rows = %#v", rows)
	}

	rows, err = reader.ReadRows(context.Background(), 10)
	if err != nil {
		t.Fatalf("ReadRows EOF batch failed: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("EOF rows = %#v, want empty", rows)
	}
	if err := reader.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func TestCSVPluginRejectsResumeMarker(t *testing.T) {
	plugin := NewPlugin(nil)
	parseOpts := format.DefaultParseOptions()
	parseOpts.ResumeMarker = &resume.Marker{Version: resume.MarkerVersionV1}
	if _, err := plugin.OpenTableReader(context.Background(), strings.NewReader("id\n1\n"), parseOpts); err == nil {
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

func TestCSVPlugin_OpenTableWriter(t *testing.T) {
	plugin := NewPlugin(nil)
	tableInfo := &datatype.TableInfo{
		Fields: []datatype.FieldInfo{
			{Name: "id", Type: datatype.FieldTypeInt},
			{Name: "name", Type: datatype.FieldTypeString},
			{Name: "note", Type: datatype.FieldTypeString},
		},
	}
	var buf bytes.Buffer
	writer, err := plugin.OpenTableWriter(context.Background(), &buf, tableInfo, nil)
	if err != nil {
		t.Fatalf("OpenTableWriter failed: %v", err)
	}
	err = writer.WriteRows(context.Background(), []map[string]interface{}{
		{"id": int64(1), "name": "Alice", "note": "hello, csv"},
		{"id": int64(2), "name": "Bob", "note": nil},
		{"id": int64(-3), "note": true},
	})
	if err != nil {
		t.Fatalf("WriteRows failed: %v", err)
	}
	if err := writer.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	want := "id,name,note\n1,Alice,\"hello, csv\"\n2,Bob,\n-3,,true\n"
	if buf.String() != want {
		t.Fatalf("csv output = %q, want %q", buf.String(), want)
	}
}

func TestCSVPlugin_OpenTableWriterWithoutHeader(t *testing.T) {
	plugin := NewPlugin(nil)
	tableInfo := &datatype.TableInfo{
		Fields: []datatype.FieldInfo{{Name: "id"}, {Name: "name"}},
	}
	opts := format.DefaultWriteOptions()
	opts.OmitHeader = true
	var buf bytes.Buffer
	writer, err := plugin.OpenTableWriter(context.Background(), &buf, tableInfo, opts)
	if err != nil {
		t.Fatalf("OpenTableWriter failed: %v", err)
	}
	if err := writer.WriteRows(context.Background(), []map[string]interface{}{{"id": 1, "name": "Alice"}}); err != nil {
		t.Fatalf("WriteRows failed: %v", err)
	}
	if err := writer.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if got, want := buf.String(), "1,Alice\n"; got != want {
		t.Fatalf("csv output = %q, want %q", got, want)
	}
}

func TestTSVPlugin_DescribeAndSampleTable(t *testing.T) {
	tsvData := "name\tage\nAlice\t25\nBob\t30\n"
	plugin := NewTSVPlugin(nil)

	tableInfo, err := plugin.DescribeTable(context.Background(), strings.NewReader(tsvData), nil)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}
	if plugin.Format() != format.FormatTSV {
		t.Fatalf("Format = %q, want tsv", plugin.Format())
	}
	if len(tableInfo.Table.Fields) != 2 || tableInfo.Table.Fields[0].Name != "name" || tableInfo.Table.Fields[1].Name != "age" {
		t.Fatalf("fields = %#v", tableInfo.Table.Fields)
	}

	records, err := plugin.SampleTable(context.Background(), strings.NewReader(tsvData), 1, 1, nil)
	if err != nil {
		t.Fatalf("SampleTable failed: %v", err)
	}
	if len(records) != 1 || records[0]["name"] != "Bob" {
		t.Fatalf("records = %#v, want Bob", records)
	}
}

func TestTSVPluginRegisteredAsTableInfoAndSampleProviders(t *testing.T) {
	infoProvider, err := format.GetTableInfoProvider(format.FormatTSV)
	if err != nil {
		t.Fatalf("GetTableInfoProvider(tsv) failed: %v", err)
	}
	if infoProvider.Format() != format.FormatTSV {
		t.Fatalf("info provider format = %q, want tsv", infoProvider.Format())
	}
	sampleReader, err := format.GetTableSampleReader(format.FormatTSV)
	if err != nil {
		t.Fatalf("GetTableSampleReader(tsv) failed: %v", err)
	}
	if sampleReader.Format() != format.FormatTSV {
		t.Fatalf("sample reader format = %q, want tsv", sampleReader.Format())
	}
	writerProvider, err := format.GetTableWriterProvider(format.FormatTSV)
	if err != nil {
		t.Fatalf("GetTableWriterProvider(tsv) failed: %v", err)
	}
	if writerProvider.Format() != format.FormatTSV {
		t.Fatalf("writer provider format = %q, want tsv", writerProvider.Format())
	}
}

func TestTSVPlugin_OpenTableWriter(t *testing.T) {
	plugin := NewTSVPlugin(nil)
	tableInfo := &datatype.TableInfo{
		Fields: []datatype.FieldInfo{{Name: "id"}, {Name: "name"}},
	}
	var buf bytes.Buffer
	writer, err := plugin.OpenTableWriter(context.Background(), &buf, tableInfo, nil)
	if err != nil {
		t.Fatalf("OpenTableWriter failed: %v", err)
	}
	if err := writer.WriteRows(context.Background(), []map[string]interface{}{{"id": 1, "name": "Alice"}}); err != nil {
		t.Fatalf("WriteRows failed: %v", err)
	}
	if err := writer.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if got, want := buf.String(), "id\tname\n1\tAlice\n"; got != want {
		t.Fatalf("tsv output = %q, want %q", got, want)
	}
}

func TestCSVPlugin_DescribeTableCountsRecords(t *testing.T) {
	csvData := `id,name
1,Test
2,Sample
3,Demo`

	reader := strings.NewReader(csvData)
	plugin := NewPlugin(nil)

	tableInfo, err := plugin.DescribeTable(context.Background(), reader, nil)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}

	if tableInfo.Table.RowCount == nil || *tableInfo.Table.RowCount != 3 {
		t.Errorf("Expected 3 records, got %v", tableInfo.Table.RowCount)
	}
}

func TestCSVPlugin_DescribeTableBuildsSparseRowIndex(t *testing.T) {
	csvData := `id,name
1,A
2,B
3,C
4,D`

	reader := strings.NewReader(csvData)
	plugin := NewPlugin(nil)
	opts := format.DefaultParseOptions()
	opts.AccessIndexStep = 2

	tableInfo, err := plugin.DescribeTable(context.Background(), reader, opts)
	if err != nil {
		t.Fatalf("DescribeTable failed: %v", err)
	}

	indexInfo := tableInfo.AccessIndex
	if indexInfo == nil {
		t.Fatalf("access index extension missing")
	}
	index := indexInfo
	if index.Kind != datatype.AccessIndexKindSparseRow {
		t.Fatalf("index kind = %q, want sparse row", index.Kind)
	}
	if index.RowCount != 4 {
		t.Fatalf("row count = %d, want 4", index.RowCount)
	}
	if len(index.Anchors) != 3 {
		t.Fatalf("anchors = %#v, want row 0/2/4 anchors", index.Anchors)
	}
	if index.Anchors[0].Row != 0 || index.Anchors[1].Row != 2 || index.Anchors[2].Row != 4 {
		t.Fatalf("anchor rows = %#v", index.Anchors)
	}
}

func TestCSVPlugin_SampleTableFromPositionedReader(t *testing.T) {
	csvData := "id,name\n1,A\n2,B\n3,C\n4,D\n"
	anchor := int64(strings.Index(csvData, "3,C"))
	if anchor <= 0 {
		t.Fatalf("test fixture anchor not found")
	}

	reader := strings.NewReader(csvData)
	if _, err := reader.Seek(anchor, io.SeekStart); err != nil {
		t.Fatalf("seek failed: %v", err)
	}

	plugin := NewPlugin(nil)
	opts := format.DefaultParseOptions()
	opts.TableSample = &format.TableSampleOptions{
		Fields: []datatype.FieldInfo{
			{Name: "id", Type: datatype.FieldTypeInt},
			{Name: "name", Type: datatype.FieldTypeString},
		},
		InputStartsAtRow:  2,
		InputIsPositioned: true,
	}

	records, err := plugin.SampleTable(context.Background(), reader, 3, 1, opts)
	if err != nil {
		t.Fatalf("SampleTable failed: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("records = %#v, want 1 row", records)
	}
	if records[0]["name"] != "D" {
		t.Fatalf("name = %#v, want D", records[0]["name"])
	}
}

func TestDelimitedUTF8BOMHeaders(t *testing.T) {
	for _, delimiter := range []rune{',', '\t'} {
		t.Run(fmt.Sprintf("delimiter-%d", delimiter), func(t *testing.T) {
			plugin := NewPlugin(nil)
			if delimiter == '\t' {
				plugin = NewTSVPlugin(nil)
			}
			data := fmt.Sprintf("\xef\xbb\xbf\"编号\"%c名称\r\n1%c北京\r\n", delimiter, delimiter)
			info, err := plugin.DescribeTable(context.Background(), strings.NewReader(data), nil)
			if err != nil {
				t.Fatal(err)
			}
			if info.Table.Fields[0].Name != "编号" || info.Table.Fields[1].Name != "名称" {
				t.Fatalf("BOM/quoted headers = %#v", info.Table.Fields)
			}
			if info.AccessIndex.HeaderBytes != int64(strings.Index(data, "1")) {
				t.Fatalf("header offset = %d, want source byte offset %d", info.AccessIndex.HeaderBytes, strings.Index(data, "1"))
			}
			rows, err := plugin.SampleTable(context.Background(), strings.NewReader(data), 0, 1, nil)
			if err != nil || len(rows) != 1 || rows[0]["名称"] != "北京" || rows[0]["编号"] != int64(1) {
				t.Fatalf("sample = %#v, %v", rows, err)
			}
			reader, err := plugin.OpenTableReader(context.Background(), strings.NewReader(data), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close(context.Background())
			rows, err = reader.ReadRows(context.Background(), 1)
			if err != nil || len(rows) != 1 || rows[0]["编号"] != int64(1) || rows[0]["名称"] != "北京" {
				t.Fatalf("streamed row = %#v, %v", rows, err)
			}
		})
	}
}

func TestCSVLargeUTF8BOMIndexedPages(t *testing.T) {
	var data strings.Builder
	data.WriteString("\xef\xbb\xbf\"id\",名称,备注\r\n")
	for i := 0; i < 100003; i++ {
		fmt.Fprintf(&data, "%d,城市%d,\"第一行\r\n第二行,含逗号\"\r\n", i, i)
	}
	source := data.String()
	plugin := NewPlugin(nil)
	info, err := plugin.DescribeTable(context.Background(), strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	if *info.Table.RowCount != 100003 || len(info.AccessIndex.Anchors) != 21 {
		t.Fatalf("count/index = %#v", info.AccessIndex)
	}
	for _, offset := range []int64{4999, 5000, 5001, 99999, 100000, 100003} {
		anchor := info.AccessIndex.Anchors[0]
		for _, candidate := range info.AccessIndex.Anchors {
			if candidate.Row <= offset {
				anchor = candidate
			}
		}
		opts := format.DefaultParseOptions()
		opts.TableSample = &format.TableSampleOptions{Fields: info.Table.Fields, InputStartsAtRow: anchor.Row, InputIsPositioned: true}
		rows, err := plugin.SampleTable(context.Background(), strings.NewReader(source[anchor.ByteOffset:]), offset, 20, opts)
		if err != nil {
			t.Fatalf("offset %d: %v", offset, err)
		}
		wantCount := min(int64(20), 100003-offset)
		if int64(len(rows)) != wantCount {
			t.Fatalf("offset %d returned %d rows, want %d", offset, len(rows), wantCount)
		}
		for i, row := range rows {
			id := offset + int64(i)
			if row["id"] != id || row["名称"] != fmt.Sprintf("城市%d", id) || row["备注"] != "第一行\n第二行,含逗号" {
				t.Fatalf("offset %d row %d = %#v", offset, i, row)
			}
		}
	}
}

func TestCSVPositionedInputPreservesBOMInData(t *testing.T) {
	opts := format.DefaultParseOptions()
	opts.TableSample = &format.TableSampleOptions{
		Fields:           []datatype.FieldInfo{{Name: "value", Type: datatype.FieldTypeString}},
		InputStartsAtRow: 5000, InputIsPositioned: true,
	}
	rows, err := NewPlugin(nil).SampleTable(context.Background(), strings.NewReader("\xef\xbb\xbf内容\n"), 5000, 1, opts)
	if err != nil || len(rows) != 1 || rows[0]["value"] != "\ufeff内容" {
		t.Fatalf("positioned BOM data = %#v, %v", rows, err)
	}
}

// Fixture encoding is independent of the production decoder.
func utf16Fixture(text string, littleEndian, bom bool) []byte {
	var order binary.ByteOrder = binary.BigEndian
	if littleEndian {
		order = binary.LittleEndian
	}
	var output bytes.Buffer
	if bom {
		_ = binary.Write(&output, order, uint16(0xfeff))
	}
	for _, unit := range utf16.Encode([]rune(text)) {
		_ = binary.Write(&output, order, unit)
	}
	return output.Bytes()
}

func TestDelimitedUTF16ReadPaths(t *testing.T) {
	for _, delim := range []string{",", "\t"} {
		for _, littleEndian := range []bool{false, true} {
			encoding := "utf-16be"
			if littleEndian {
				encoding = "utf-16le"
			}
			for _, bom := range []bool{true, false} {
				t.Run(fmt.Sprintf("%q/%s/bom=%t", delim, encoding, bom), func(t *testing.T) {
					plugin := NewPlugin(nil)
					if delim == "\t" {
						plugin = NewTSVPlugin(nil)
					}
					source := "\"id\"" + delim + "名称" + delim + "备注\r\n"
					for i := 0; i < 25; i++ {
						source += fmt.Sprintf("%d%s城市😀%d%s\"第一行\r\n第二行,含逗号\"\r\n", i, delim, i, delim)
					}
					data := utf16Fixture(source, littleEndian, bom)
					opts := format.DefaultParseOptions()
					opts.Delimiter = 0 // The format plugin owns its default delimiter.
					if !bom {
						opts.Encoding = encoding
					}
					originalEncoding := opts.Encoding
					description, err := plugin.DescribeTable(context.Background(), bytes.NewReader(data), opts)
					if err != nil {
						t.Fatal(err)
					}
					if *description.Table.RowCount != 25 || description.Table.Fields[0].Name != "id" || description.Table.Fields[1].Name != "名称" {
						t.Fatalf("wrong description: %+v", description.Table)
					}
					if description.FormatInfo["encoding"] != encoding || description.AccessIndex != nil {
						t.Fatalf("encoding/index = %v/%+v", description.FormatInfo, description.AccessIndex)
					}
					attrs, err := plugin.DescribeFormat(context.Background(), bytes.NewReader(data), opts)
					if err != nil || attrs["encoding"] != encoding {
						t.Fatalf("format = %v, %v", attrs, err)
					}
					for _, offset := range []int64{0, 19, 20, 24, 25} {
						rows, err := plugin.SampleTable(context.Background(), bytes.NewReader(data), offset, 20, opts)
						if err != nil {
							t.Fatal(err)
						}
						want := int64(25) - offset
						if want > 20 {
							want = 20
						}
						if int64(len(rows)) != want {
							t.Fatalf("offset %d: rows=%d, want %d", offset, len(rows), want)
						}
						for i, row := range rows {
							id := offset + int64(i)
							if row["id"] != id || row["名称"] != fmt.Sprintf("城市😀%d", id) || row["备注"] != "第一行\n第二行,含逗号" {
								t.Fatalf("row = %v", row)
							}
						}
					}
					stream, err := plugin.OpenTableReader(context.Background(), bytes.NewReader(data), opts)
					if err != nil {
						t.Fatal(err)
					}
					defer stream.Close(context.Background())
					count := 0
					for {
						rows, err := stream.ReadRows(context.Background(), 7)
						if err != nil {
							t.Fatal(err)
						}
						if len(rows) == 0 {
							break
						}
						for _, row := range rows {
							if row["id"] != int64(count) || row["名称"] != fmt.Sprintf("城市😀%d", count) {
								t.Fatalf("stream row = %v", row)
							}
							count++
						}
					}
					if count != 25 || opts.Encoding != originalEncoding {
						t.Fatalf("count/options = %d/%s", count, opts.Encoding)
					}
				})
			}
		}
	}
}

// Chinese encoding fixtures use fixed bytes independent of the production decoder.
func TestDelimitedChineseReadPaths(t *testing.T) {
	for _, delim := range []string{",", "\t"} {
		for _, encoding := range []string{"gbk", " GBK ", "gb18030", " GB18030 "} {
			t.Run(fmt.Sprintf("%q/%q", delim, encoding), func(t *testing.T) {
				plugin := NewPlugin(nil)
				if delim == "\t" {
					plugin = NewTSVPlugin(nil)
				}
				source := "\"id\"" + delim + "\xc3\xfb\xb3\xc6" + delim + "\xb1\xb8\xd7\xa2\r\n"
				for i := 0; i < 25; i++ {
					source += fmt.Sprintf("%d%s\xb3\xc7\xca\xd0%d%s\"\xb5\xda\xd2\xbb\xd0\xd0\r\n\xb5\xda\xb6\xfe\xd0\xd0,\xba\xac\xb6\xba\xba\xc5\"\r\n", i, delim, i, delim)
				}
				suffix, rawSuffix := "", ""
				codec := strings.ToLower(strings.TrimSpace(encoding))
				if codec == "gb18030" {
					suffix, rawSuffix = "𠀀😀", "\x95\x32\x82\x36\x94\x39\xfc\x36"
					source = strings.ReplaceAll(source, "\xc3\xfb\xb3\xc6", "\xc3\xfb\xb3\xc6"+rawSuffix)
					source = strings.ReplaceAll(source, "\xb3\xc7\xca\xd0", "\xb3\xc7\xca\xd0"+rawSuffix)
				}
				opts := format.DefaultParseOptions()
				opts.Delimiter = 0
				opts.Encoding = encoding
				if plugin.SupportsAccessIndex(opts) {
					t.Fatal("GBK cannot use decoded byte offsets as a source index")
				}
				description, err := plugin.DescribeTable(context.Background(), strings.NewReader(source), opts)
				if err != nil {
					t.Fatal(err)
				}
				if *description.Table.RowCount != 25 || len(description.Table.Fields) != 3 || description.Table.Fields[1].Name != "名称"+suffix || description.Table.Fields[2].Name != "备注" {
					t.Fatalf("description = %+v", description.Table)
				}
				if description.FormatInfo["encoding"] != codec || description.AccessIndex != nil {
					t.Fatalf("encoding/index = %v/%+v", description.FormatInfo, description.AccessIndex)
				}
				attrs, err := plugin.DescribeFormat(context.Background(), strings.NewReader(source), opts)
				if err != nil || attrs["encoding"] != codec {
					t.Fatalf("format = %v, %v", attrs, err)
				}
				checkRow := func(row map[string]interface{}, id int64) {
					t.Helper()
					if row["id"] != id || row["名称"+suffix] != fmt.Sprintf("城市%s%d", suffix, id) || row["备注"] != "第一行\n第二行,含逗号" {
						t.Fatalf("row %d = %v", id, row)
					}
				}
				for _, offset := range []int64{0, 19, 20, 24, 25} {
					rows, err := plugin.SampleTable(context.Background(), strings.NewReader(source), offset, 20, opts)
					if err != nil {
						t.Fatal(err)
					}
					want := min(int64(20), 25-offset)
					if int64(len(rows)) != want {
						t.Fatalf("offset %d: rows=%d, want %d", offset, len(rows), want)
					}
					for i, row := range rows {
						checkRow(row, offset+int64(i))
					}
				}
				stream, err := plugin.OpenTableReader(context.Background(), iotest.OneByteReader(strings.NewReader(source)), opts)
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close(context.Background())
				count := 0
				for {
					rows, err := stream.ReadRows(context.Background(), 7)
					if err != nil {
						t.Fatal(err)
					}
					if len(rows) == 0 {
						break
					}
					for _, row := range rows {
						checkRow(row, int64(count))
						count++
					}
				}
				if count != 25 || opts.Encoding != encoding {
					t.Fatalf("count/options = %d/%q", count, opts.Encoding)
				}
			})
		}
	}
}

func TestCSVChineseEncodingOptionHonorsUnicodeBOM(t *testing.T) {
	for _, choice := range []string{"gbk", "gb18030"} {
		for _, encoding := range []string{"utf-8", "utf-16le", "utf-16be"} {
			t.Run(choice+"/"+encoding, func(t *testing.T) {
				text := "id,名称\n1,城市\n"
				data := append([]byte{0xef, 0xbb, 0xbf}, []byte(text)...)
				if encoding != "utf-8" {
					data = utf16Fixture(text, encoding == "utf-16le", true)
				}
				plugin := NewPlugin(nil)
				opts := format.DefaultParseOptions()
				opts.Encoding = choice
				description, err := plugin.DescribeTable(context.Background(), bytes.NewReader(data), opts)
				if err != nil || description.FormatInfo["encoding"] != encoding {
					t.Fatalf("description = %+v, %v", description, err)
				}
				rows, err := plugin.SampleTable(context.Background(), bytes.NewReader(data), 0, 20, opts)
				if err != nil || len(rows) != 1 || rows[0]["名称"] != "城市" {
					t.Fatalf("rows = %v, %v", rows, err)
				}
			})
		}
	}
}

func TestCSVUnsupportedEncodingReadPaths(t *testing.T) {
	for _, tc := range []struct {
		name     string
		data     []byte
		encoding string
	}{
		{"utf32le", []byte{0xff, 0xfe, 0, 0, 0x69, 0, 0, 0}, ""},
		{"utf32be", []byte{0, 0, 0xfe, 0xff, 0, 0, 0, 0x69}, ""},
		{"unsupported", []byte("id,name\n1,city\n"), "unsupported-encoding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plugin := NewPlugin(nil)
			opts := format.DefaultParseOptions()
			opts.Encoding = tc.encoding
			if _, err := plugin.DescribeFormat(context.Background(), bytes.NewReader(tc.data), opts); err == nil {
				t.Fatal("DescribeFormat accepted unsupported encoding")
			}
			if _, err := plugin.DescribeTable(context.Background(), bytes.NewReader(tc.data), opts); err == nil {
				t.Fatal("DescribeTable accepted unsupported encoding")
			}
			if _, err := plugin.SampleTable(context.Background(), bytes.NewReader(tc.data), 0, 20, opts); err == nil {
				t.Fatal("SampleTable accepted unsupported encoding")
			}
			if _, err := plugin.OpenTableReader(context.Background(), bytes.NewReader(tc.data), opts); err == nil {
				t.Fatal("OpenTableReader accepted unsupported encoding")
			}
		})
	}
}

type csvSourceErrorReader struct{}

func (csvSourceErrorReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestCSVReadPathsReturnSourceError(t *testing.T) {
	plugin := NewPlugin(nil)
	for _, encoding := range []string{"utf-8", "utf-16le", "gbk"} {
		source := []byte("id,name\n1,city\n")
		if encoding == "utf-16le" {
			source = utf16Fixture(string(source), true, true)
		}
		opts := format.DefaultParseOptions()
		opts.Encoding = encoding
		input := func() io.Reader { return io.MultiReader(bytes.NewReader(source), csvSourceErrorReader{}) }
		if _, err := plugin.DescribeTable(context.Background(), input(), opts); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("DescribeTable error = %v", err)
		}
		if _, err := plugin.SampleTable(context.Background(), input(), 0, 20, opts); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("SampleTable error = %v", err)
		}
		stream, err := plugin.OpenTableReader(context.Background(), input(), opts)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close(context.Background())
		if _, err := stream.ReadRows(context.Background(), 20); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("ReadRows error = %v", err)
		}
	}
}

func TestDelimitedGB18030HeaderlessFirstRecord(t *testing.T) {
	for _, ft := range []format.FormatType{format.FormatCSV, format.FormatTSV} {
		t.Run(string(ft), func(t *testing.T) {
			plugin, separator := NewPlugin(nil), ","
			if ft == format.FormatTSV {
				plugin, separator = NewTSVPlugin(nil), "\t"
			}
			data := "\x95\x32\x82\x36" + separator + "1\r\n\x94\x39\xfc\x36" + separator + "2\r\n"
			opts := format.DefaultParseOptions()
			opts.Encoding, opts.HasHeader, opts.Delimiter = "gb18030", false, 0
			description, err := plugin.DescribeTable(context.Background(), strings.NewReader(data), opts)
			if err != nil {
				t.Fatal(err)
			}
			if *description.Table.RowCount != 2 || description.Table.Fields[0].Name != "Column1" || description.AccessIndex != nil {
				t.Fatalf("description=%+v", description)
			}
			stream, err := plugin.OpenTableReader(context.Background(), strings.NewReader(data), opts)
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close(context.Background())
			for i, text := range []string{"𠀀", "😀"} {
				rows, err := stream.ReadRows(context.Background(), 1)
				if err != nil || len(rows) != 1 || rows[0]["Column1"] != text || rows[0]["Column2"] != int64(i+1) {
					t.Fatalf("stream rows=%v error=%v", rows, err)
				}
				rows, err = plugin.SampleTable(context.Background(), strings.NewReader(data), int64(i), 1, opts)
				if err != nil || len(rows) != 1 || rows[0]["Column1"] != text {
					t.Fatalf("sample rows=%v error=%v", rows, err)
				}
			}
		})
	}
}

func TestDelimitedReadRejectsAmbiguousHeaders(t *testing.T) {
	for _, delimiter := range []string{",", "\t"} {
		plugin := NewPlugin(nil)
		if delimiter == "\t" {
			plugin = NewTSVPlugin(nil)
		}
		for _, tc := range []struct {
			names []string
			want  string
		}{
			{[]string{"", "b", "c"}, "empty table header at column 1"},
			{[]string{"a", "", "c"}, "empty table header at column 2"},
			{[]string{"a", "b", "  "}, "empty table header at column 3"},
			{[]string{"id", "b", "id "}, "duplicate table header at column 3 (first at column 1)"},
		} {
			t.Run(string(plugin.Format())+"/"+tc.want, func(t *testing.T) {
				raw := "\ufeff" + strings.Join(tc.names, delimiter) + "\n" + strings.Join([]string{"left", "middle", "right"}, delimiter) + "\n"
				check := func(entry string, err error) {
					t.Helper()
					if err == nil || err.Error() != tc.want {
						t.Errorf("%s: got %v, want %s", entry, err, tc.want)
					}
				}
				ctx := t.Context()
				_, err := plugin.DescribeFormat(ctx, strings.NewReader(raw), nil)
				check("format", err)
				_, err = plugin.DescribeTable(ctx, strings.NewReader(raw), nil)
				check("table", err)
				_, err = plugin.SampleTable(ctx, strings.NewReader(raw), 0, 1, nil)
				check("page", err)
				_, err = plugin.OpenTableReader(ctx, strings.NewReader(raw), nil)
				check("reader", err)
				opts := format.DefaultParseOptions()
				opts.Delimiter = []rune(delimiter)[0]
				opts.TableSample = &format.TableSampleOptions{InputIsPositioned: true, InputHasHeader: true}
				_, err = plugin.SampleTable(ctx, strings.NewReader(strings.TrimPrefix(raw, "\ufeff")), 0, 1, opts)
				check("positioned header", err)
				opts.TableSample.InputHasHeader = false
				for _, name := range tc.names {
					opts.TableSample.Fields = append(opts.TableSample.Fields, datatype.FieldInfo{Name: name})
				}
				_, err = plugin.SampleTable(ctx, strings.NewReader(""), 0, 1, opts)
				check("indexed page", err)
			})
		}
	}
}

func TestDelimitedColumnIdentity(t *testing.T) {
	for _, delimiter := range []string{",", "\t"} {
		plugin := NewPlugin(nil)
		if delimiter == "\t" {
			plugin = NewTSVPlugin(nil)
		}
		raw := strings.Join([]string{" id ", "ID", "last"}, delimiter) + "\n" + strings.Join([]string{"left", "", "right"}, delimiter) + "\n"
		want := []map[string]interface{}{{"id": "left", "ID": nil, "last": "right"}}
		rows, err := plugin.SampleTable(t.Context(), strings.NewReader(raw), 0, 1, nil)
		if err != nil || !reflect.DeepEqual(rows, want) {
			t.Fatalf("%s sample = %v, %v", plugin.Format(), rows, err)
		}
		r, err := plugin.OpenTableReader(t.Context(), strings.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}
		rows, err = r.ReadRows(t.Context(), 1)
		if err != nil || !reflect.DeepEqual(rows, want) {
			t.Fatalf("%s reader = %v, %v", plugin.Format(), rows, err)
		}
		if err = r.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLateWideIntegerAfterInferenceSample(t *testing.T) {
	for _, p := range []*Plugin{NewPlugin(nil), NewTSVPlugin(nil)} {
		t.Run(string(p.Format()), func(t *testing.T) {
			input := "v\n" + strings.Repeat("1\n", 110) + "9223372036854775809\n"
			d, err := p.DescribeTable(t.Context(), strings.NewReader(input), nil)
			if err != nil {
				t.Fatal(err)
			}
			f := d.Table.Fields[0]
			if f.Type != datatype.FieldTypeDecimal || f.Precision != 19 || f.Scale != 0 {
				t.Fatal(f)
			}
			r, err := p.OpenTableReader(t.Context(), strings.NewReader(input), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close(t.Context())
			if _, err = r.ReadRows(t.Context(), 110); err != nil {
				t.Fatal(err)
			}
			rows, err := r.ReadRows(t.Context(), 1)
			if err != nil || len(rows) != 1 || fmt.Sprint(rows[0]["v"]) != "9223372036854775809" || r.Fields()[0].Precision != 19 {
				t.Fatalf("late row=%v, fields=%v, err=%v", rows, r.Fields(), err)
			}
		})
	}
}

func BenchmarkWriteRows(b *testing.B) {
	info := &datatype.TableInfo{Fields: []datatype.FieldInfo{
		{Name: "id", Type: datatype.FieldTypeInt},
		{Name: "name", Type: datatype.FieldTypeString},
		{Name: "date", Type: datatype.FieldTypeString},
		{Name: "amount", Type: datatype.FieldTypeString},
	}}
	rows := make([]map[string]any, 1000)
	for i := range rows {
		rows[i] = map[string]any{"id": int64(i + 100000), "name": "演示客户-123", "date": "2025-01-01", "amount": "123.45"}
	}
	ctx := context.Background()
	writer, err := NewPlugin(nil).OpenTableWriter(ctx, io.Discard, info, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := writer.WriteRows(ctx, rows); err != nil {
			b.Fatal(err)
		}
	}
	if err := writer.Close(ctx); err != nil {
		b.Fatal(err)
	}
}
