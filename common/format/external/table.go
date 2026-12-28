// Package external consumes the read-only table protocol of an approved format
// plugin. The caller owns release selection, tenant checks and source access.
package external

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/ipc"
)

// TableClient addresses one release on an already authenticated, selected host.
type TableClient struct {
	base         url.URL
	http         http.Client
	tenantID     uint
	checkRelease func(context.Context) error
}

func NewTableClient(endpoint string, transport http.RoundTripper) (*TableClient, error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("invalid external format endpoint")
	}
	return &TableClient{base: *u, http: http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *TableClient) post(ctx context.Context, op string, q url.Values, body io.Reader, want string) (io.ReadCloser, error) {
	u := c.base.JoinPath(op)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Accept", want)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("format %s returned HTTP %d", op, resp.StatusCode)
	}
	kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || kind != want {
		resp.Body.Close()
		return nil, fmt.Errorf("unexpected response type for format %s", op)
	}
	return resp.Body, nil
}

func decodeReply(body io.ReadCloser, target any) error {
	defer body.Close()
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(target); err != nil {
		return fmt.Errorf("invalid format response: %w", err)
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return fmt.Errorf("trailing data in format response")
	}
	return nil
}

func (c *TableClient) Probe(ctx context.Context, prefix []byte) (bool, error) {
	body, err := c.post(ctx, "probe", nil, bytes.NewReader(prefix[:min(len(prefix), 8192)]), "application/json")
	if err != nil {
		return false, err
	}
	var reply struct {
		Matched *bool `json:"matched"`
	}
	if err := decodeReply(body, &reply); err != nil {
		return false, err
	}
	if reply.Matched == nil {
		return false, fmt.Errorf("format probe omitted matched")
	}
	return *reply.Matched, nil
}

// InspectedTable binds the column order, physical types and exact count against
// which every window of the same source version will be checked.
type InspectedTable struct {
	tenantID uint
	locator  string
	client   *TableClient
	version  string
	Facts    format.TableDescribeResult
	schema   *arrow.Schema
	rows     int64
}

// Source is opened by the authorized owner against an immutable source version.
type Source struct {
	TenantID uint
	Locator  string // Canonical source locator, retained by the caller side only.
	Version  string
	Content  io.Reader
}

func (c *TableClient) Inspect(ctx context.Context, source Source) (*InspectedTable, error) {
	if source.TenantID == 0 || (c.tenantID != 0 && c.tenantID != source.TenantID) || source.Locator == "" || source.Version == "" || source.Content == nil {
		return nil, fmt.Errorf("versioned source required")
	}
	body, err := c.post(ctx, "inspect", nil, source.Content, "application/json")
	if err != nil {
		return nil, err
	}
	var reply struct {
		Table      *datatype.TableInfo `json:"table"`
		FormatInfo map[string]any      `json:"format_info"`
	}
	if err := decodeReply(body, &reply); err != nil {
		return nil, err
	}
	t := reply.Table
	if t == nil || t.RowCount == nil || *t.RowCount < 0 || len(t.Fields) == 0 {
		return nil, fmt.Errorf("format inspection requires an exact row count and fields")
	}
	fields := make([]arrow.Field, len(t.Fields))
	names := make(map[string]bool, len(fields))
	for i, f := range t.Fields {
		if f.Name == "" || names[f.Name] {
			return nil, fmt.Errorf("invalid field name at column %d", i+1)
		}
		names[f.Name] = true
		fieldType := datatype.ParseFieldType(string(f.Type))
		normalizedType := strings.ToLower(strings.TrimSpace(string(f.Type)))
		if !datatype.IsKnownFieldType(fieldType) || (fieldType == datatype.FieldTypeUnknown && normalizedType != string(datatype.FieldTypeUnknown)) {
			return nil, fmt.Errorf("unsupported external table type %q at column %d", f.Type, i+1)
		}
		fields[i] = arrow.Field{Name: f.Name, Type: externalArrowDataType(fieldType), Nullable: f.Nullable}
	}
	return &InspectedTable{tenantID: source.TenantID, locator: source.Locator, client: c, version: source.Version, Facts: format.TableDescribeResult{Table: t, FormatInfo: reply.FormatInfo}, schema: arrow.NewSchema(fields, nil), rows: *t.RowCount}, nil
}

// externalArrowDataType mirrors the canonical Arrow stream encoding used by
// common/engine/plugin.BatchArrowStreamWriter. Keeping the mapping here avoids
// making the format protocol client depend on the engine plugin package, which
// would introduce an import cycle through common/format.
func externalArrowDataType(fieldType datatype.FieldType) arrow.DataType {
	switch fieldType {
	case datatype.FieldTypeBool:
		return arrow.FixedWidthTypes.Boolean
	case datatype.FieldTypeInt, datatype.FieldTypeBigInt:
		return arrow.PrimitiveTypes.Int64
	case datatype.FieldTypeFloat, datatype.FieldTypeDouble:
		return arrow.PrimitiveTypes.Float64
	case datatype.FieldTypeBytes, datatype.FieldTypeGeometry:
		return arrow.BinaryTypes.Binary
	case datatype.FieldTypeDate:
		return arrow.FixedWidthTypes.Date32
	case datatype.FieldTypeTimestamp:
		return &arrow.TimestampType{Unit: arrow.Microsecond, TimeZone: "UTC"}
	default:
		// String, time, JSON, arrays, UUID, decimal, mixed and unknown values
		// use the existing lossless textual representation in the shared Arrow
		// writer. The protocol carries the semantic type separately in inspect.
		return arrow.BinaryTypes.String
	}
}

// Read delivers each borrowed record batch before advancing the stream. A nil
// limit requests all remaining rows. The owner rechecks entitlement before
// delivery and commits its target only after Read succeeds.
func (c *TableClient) Read(ctx context.Context, source Source, table *InspectedTable, offset int64, limit *int64, deliver func(arrow.RecordBatch) error) error {
	if table == nil || table.client != c || table.tenantID != source.TenantID || table.locator != source.Locator || table.version != source.Version || source.Content == nil || offset < 0 || (limit != nil && *limit <= 0) || deliver == nil {
		return fmt.Errorf("invalid external table read")
	}
	q := url.Values{"offset": []string{strconv.FormatInt(offset, 10)}}
	remaining := max(int64(0), table.rows-offset)
	if limit != nil {
		remaining = min(remaining, *limit)
		q.Set("limit", strconv.FormatInt(*limit, 10))
	}
	body, err := c.post(ctx, "read", q, source.Content, "application/vnd.apache.arrow.stream")
	if err != nil {
		return err
	}
	defer body.Close()
	r, err := ipc.NewReader(body)
	if err != nil {
		return err
	}
	defer r.Release()
	if !table.schema.Equal(r.Schema()) {
		return fmt.Errorf("format stream schema differs from inspection")
	}
	for r.Next() {
		batch := r.RecordBatch()
		if batch.NumRows() > remaining {
			return fmt.Errorf("format stream exceeds requested window")
		}
		for i, field := range table.schema.Fields() {
			if !field.Nullable && batch.Column(i).NullN() > 0 {
				return fmt.Errorf("null in required column %d", i+1)
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.checkRelease != nil {
			if err := c.checkRelease(ctx); err != nil {
				return err
			}
		}
		if err := deliver(batch); err != nil {
			return err
		}
		remaining -= batch.NumRows()
	}
	if err := r.Err(); err != nil {
		return err
	}
	if remaining != 0 {
		return fmt.Errorf("format stream ended with %d rows missing", remaining)
	}
	return ctx.Err()
}
