package preview

import (
	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
	"testing"
)

func TestExactIntegerFilePreviewPages(t *testing.T) {
	for _, tc := range []struct {
		ft      format.FormatType
		content string
	}{
		{format.FormatCSV, "v\n9223372036854775808\n9223372036854775809\n"},
		{format.FormatJSON, `[{"v":9223372036854775808},{"v":9223372036854775809}]`},
	} {
		t.Run(string(tc.ft), func(t *testing.T) {
			p := &FileTablePreviewProvider{}
			info, err := format.GetTableInfoProvider(tc.ft)
			if err != nil {
				t.Fatal(err)
			}
			sample, err := format.GetTableSampleReader(tc.ft)
			if err != nil {
				t.Fatal(err)
			}
			for i, want := range []string{"9223372036854775808", "9223372036854775809"} {
				req := &PreviewRequest{Page: i + 1, PageSize: 1, Table: "sample." + string(tc.ft)}
				result, err := p.previewStreamable(t.Context(), staticContentReader{content: []byte(tc.content)}, "", req.Table, tc.ft, info, sample, mustFileParseOptions(t, p, tc.ft, req), req)
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Fields) != 1 || result.Fields[0].Type != datatype.FieldTypeDecimal || result.Fields[0].Precision != 19 {
					t.Fatal(result.Fields)
				}
				wire, err := datatype.RowsForJSON(result.Fields, result.Rows)
				if err != nil || len(wire) != 1 || wire[0]["v"] != want || result.HasMore != (i == 0) {
					t.Fatalf("page %d = %v, error=%v has_more=%v", i+1, wire, err, result.HasMore)
				}
			}
		})
	}
}

func TestExactIntegerPreviewRequiresRefreshOfOldFloatMetadata(t *testing.T) {
	p := &FileTablePreviewProvider{}
	req := &PreviewRequest{Page: 1, PageSize: 1, Table: "source.csv", Attributes: map[string]any{"type_info": map[string]any{"table": map[string]any{"fields": []any{map[string]any{"name": "v", "type": "double"}}}}}}
	sample, err := format.GetTableSampleReader(format.FormatCSV)
	if err != nil {
		t.Fatal(err)
	}
	result, err := p.previewStreamable(t.Context(), staticContentReader{content: []byte("v\n9223372036854775809\n")}, "", req.Table, format.FormatCSV, nil, sample, mustFileParseOptions(t, p, format.FormatCSV, req), req)
	if result != nil || err != ErrPreviewSourceRefreshRequired {
		t.Fatalf("stale preview: result=%+v err=%v", result, err)
	}
}
