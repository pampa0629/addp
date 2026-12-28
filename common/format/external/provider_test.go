package external

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
)

func TestTableProviderAdaptsVersionedArrowReads(t *testing.T) {
	values := arrowBytes(t, "DEPTH", 1.5, 2.5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/release/inspect":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"table":{"fields":[{"name":"DEPTH","type":"double","nullable":true}],"row_count":2}}`))
		case "/release/read":
			w.Header().Set("Content-Type", "application/vnd.apache.arrow.stream")
			if r.URL.Query().Get("offset") == "2" {
				_, _ = w.Write(arrowBytes(t, "DEPTH"))
			} else {
				_, _ = w.Write(values)
			}
		default:
			t.Fatalf("unexpected external path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client, err := NewTableClient(server.URL+"/release", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	opens := 0
	provider, err := NewTableProvider(client, format.FormatType("well_log_las"), 3, "addp://engine/1/path/log.las", "v1", func(_ context.Context) (io.ReadCloser, error) {
		opens++
		return io.NopCloser(strings.NewReader("source bytes")), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := provider.OpenTableReader(t.Context(), &format.ParseOptions{ExtraParams: map[string]interface{}{"source_version": "v1"}})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := reader.ReadRows(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0]["DEPTH"] != 1.5 || rows[1]["DEPTH"] != 2.5 {
		t.Fatalf("rows = %#v", rows)
	}
	if got := reader.Fields(); len(got) != 1 || got[0].Type != datatype.FieldTypeDouble {
		t.Fatalf("fields = %#v", got)
	}
	if _, err := reader.ReadRows(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if opens != 3 {
		t.Fatalf("source opens = %d, want inspect plus two reads", opens)
	}
}
