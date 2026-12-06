package external

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
)

const inspection = `{"table":{"fields":[{"name":"DEPTH","type":"double","nullable":true}],"row_count":3},"format_info":{"depth_unit":"FT"}}`

func arrowBytes(t *testing.T, name string, values ...any) []byte {
	t.Helper()
	var buf bytes.Buffer
	fields := []datatype.FieldInfo{{Name: name, Type: datatype.FieldTypeDouble, Nullable: true}}
	w, e := plugin.NewBatchArrowStreamWriter(&buf, fields)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range values {
		e = w.WriteBatch(&plugin.BatchData{Fields: fields, Rows: []map[string]any{{name: v}}})
		if e != nil {
			t.Fatal(e)
		}
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes()
}

func TestVersionedExternalTable(t *testing.T) {
	full, page, empty := arrowBytes(t, "DEPTH", 0., nil, 1.25), arrowBytes(t, "DEPTH", nil, 1.25), arrowBytes(t, "DEPTH")
	const raw = "source bytes"
	src := func() Source { return Source{1, "addp://engine/1/path/log.las", "v1", strings.NewReader(raw)} }
	var reads atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/octet-stream" {
			t.Error("invalid request")
		}
		if r.URL.Path != "/release/probe" && string(data) != raw {
			t.Error("wrong source")
		}
		switch r.URL.Path {
		case "/release/probe":
			if len(data) != 8192 {
				t.Errorf("probe read %d bytes", len(data))
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"matched":true}`)
		case "/release/inspect":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, inspection)
		case "/release/read":
			reads.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apache.arrow.stream")
			switch r.URL.RawQuery {
			case "offset=0":
				w.Write(full)
			case "limit=20&offset=1":
				w.Write(page)
			case "limit=20&offset=3":
				w.Write(empty)
			default:
				t.Error(r.URL.RawQuery)
			}
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer h.Close()
	client, err := NewTableClient(h.URL+"/release", h.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if matched, err := client.Probe(ctx, make([]byte, 10000)); err != nil || !matched {
		t.Fatalf("probe %v %v", matched, err)
	}
	meta, err := client.Inspect(ctx, src())
	if err != nil {
		t.Fatal(err)
	}
	if meta.Facts.FormatInfo["depth_unit"] != "FT" {
		t.Fatal(meta.Facts)
	}
	limit := int64(20)
	for _, tc := range []struct {
		offset int64
		limit  *int64
		want   []any
	}{{0, nil, []any{0., nil, 1.25}}, {1, &limit, []any{nil, 1.25}}, {3, &limit, nil}} {
		pos := 0
		err := client.Read(ctx, src(), meta, tc.offset, tc.limit, func(batch arrow.RecordBatch) error {
			col := batch.Column(0).(*array.Float64)
			for j := 0; j < col.Len(); j++ {
				var v any
				if !col.IsNull(j) {
					v = col.Value(j)
				}
				if pos >= len(tc.want) || v != tc.want[pos] {
					t.Fatalf("row %d got %v", pos, v)
				}
				pos++
			}
			return nil
		})
		if err != nil || pos != len(tc.want) {
			t.Fatalf("read %d: %d, %v", tc.offset, pos, err)
		}
	}
	deny := errors.New("consumer revoked")
	fail := func(arrow.RecordBatch) error { return deny }
	if err := client.Read(ctx, src(), meta, 0, nil, fail); !errors.Is(err, deny) {
		t.Fatal(err)
	}
	wrong := src()
	wrong.Version = "v2"
	if err := client.Read(ctx, wrong, meta, 0, nil, fail); err == nil {
		t.Fatal("changed source accepted")
	}
	otherFile := src()
	otherFile.Locator = "addp://engine/1/path/other.las"
	if err := client.Read(ctx, otherFile, meta, 0, nil, fail); err == nil {
		t.Fatal("different source with same version accepted")
	}
	otherTenant := src()
	otherTenant.TenantID++
	if err := client.Read(ctx, otherTenant, meta, 0, nil, fail); err == nil {
		t.Fatal("different tenant accepted")
	}
	second, _ := NewTableClient(h.URL+"/release", nil)
	if err := second.Read(ctx, src(), meta, 0, nil, fail); err == nil {
		t.Fatal("cross binding accepted")
	}
	if reads.Load() != 4 {
		t.Fatalf("unexpected reads %d", reads.Load())
	}
}

func TestRejectInvalidReplies(t *testing.T) {
	valid := arrowBytes(t, "DEPTH", 1., 2., 3.)
	for _, tc := range []struct {
		name string
		body []byte
	}{{"short", arrowBytes(t, "DEPTH", 1.)}, {"long", arrowBytes(t, "DEPTH", 1., 2., 3., 4.)}, {"wrong column", arrowBytes(t, "TEMP", 1., 2., 3.)}, {"truncated", valid[:len(valid)/2]}} {
		t.Run(tc.name, func(t *testing.T) {
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/inspect" {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, inspection)
					return
				}
				w.Header().Set("Content-Type", "application/vnd.apache.arrow.stream")
				w.Write(tc.body)
			}))
			defer h.Close()
			c, _ := NewTableClient(h.URL, nil)
			s := Source{1, "addp://engine/1/path/log.las", "v", strings.NewReader("")}
			ctx := context.Background()
			meta, e := c.Inspect(ctx, s)
			if e != nil {
				t.Fatal(e)
			}
			if e := c.Read(ctx, s, meta, 0, nil, func(arrow.RecordBatch) error { return nil }); e == nil {
				t.Fatal("invalid stream accepted")
			}
		})
	}
}

func TestRejectRedirectAndMissingProbe(t *testing.T) {
	var forwarded atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Store(true) }))
	defer other.Close()
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/inspect" {
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, "{}")
	}))
	defer h.Close()
	c, _ := NewTableClient(h.URL, nil)
	ctx := context.Background()
	if _, e := c.Probe(ctx, []byte("prefix")); e == nil {
		t.Fatal("missing decision accepted")
	}
	if _, e := c.Inspect(ctx, Source{1, "addp://engine/1/path/log.las", "v", strings.NewReader("original")}); e == nil || forwarded.Load() {
		t.Fatal("redirect followed or accepted")
	}
}
