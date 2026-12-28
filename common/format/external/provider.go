package external

import (
	"context"
	"fmt"
	"io"

	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
)

// ContentOpener returns a fresh source stream for one external protocol call.
// The external table protocol deliberately does not retain source bytes between
// inspect and read, so callers must reopen the authorized immutable source.
type ContentOpener func(context.Context) (io.ReadCloser, error)

// NewTableProvider adapts the external Arrow table protocol to the common
// BoundTableProvider contract used by Transfer. The caller supplies the
// already-selected tenant binding and an opener for the exact source object.
func NewTableProvider(client *TableClient, kind format.FormatType, tenant uint, locator, version string, open ContentOpener) (format.BoundTableProvider, error) {
	if client == nil || kind == "" || tenant == 0 || locator == "" || version == "" || open == nil {
		return nil, fmt.Errorf("external table provider requires client, tenant, locator, version and content opener")
	}
	return &tableProvider{client: client, kind: kind, tenant: tenant, locator: locator, version: version, open: open}, nil
}

type tableProvider struct {
	client  *TableClient
	kind    format.FormatType
	tenant  uint
	locator string
	version string
	open    ContentOpener
}

func (p *tableProvider) Format() format.FormatType { return p.kind }

func (p *tableProvider) source(ctx context.Context) (Source, io.ReadCloser, error) {
	content, err := p.open(ctx)
	if err != nil {
		return Source{}, nil, err
	}
	return Source{TenantID: p.tenant, Locator: p.locator, Version: p.version, Content: content}, content, nil
}

func (p *tableProvider) DescribeTable(ctx context.Context, options *format.ParseOptions) (*format.TableDescribeResult, error) {
	source, content, err := p.source(ctx)
	if err != nil {
		return nil, err
	}
	defer content.Close()
	inspected, err := p.client.Inspect(ctx, source)
	if err != nil {
		return nil, err
	}
	return format.ApplyFieldSelectionToTableDescribeResult(&inspected.Facts, fieldSelection(options))
}

func (p *tableProvider) SampleTable(ctx context.Context, offset, limit int64, options *format.ParseOptions) ([]map[string]interface{}, error) {
	if offset < 0 || limit <= 0 {
		return nil, fmt.Errorf("external table sample window is invalid")
	}
	reader, err := p.OpenTableReader(ctx, options)
	if err != nil {
		return nil, err
	}
	defer reader.Close(ctx)
	for skipped := int64(0); skipped < offset; {
		rows, err := reader.ReadRows(ctx, int(min(limit, offset-skipped)))
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return []map[string]interface{}{}, nil
		}
		skipped += int64(len(rows))
	}
	return reader.ReadRows(ctx, int(limit))
}

func (p *tableProvider) OpenTableReader(ctx context.Context, options *format.ParseOptions) (format.TableReader, error) {
	if options != nil && options.ResumeMarker != nil {
		return nil, fmt.Errorf("external table reader does not support resume markers")
	}
	source, content, err := p.source(ctx)
	if err != nil {
		return nil, err
	}
	defer content.Close()
	inspected, err := p.client.Inspect(ctx, source)
	if err != nil {
		return nil, err
	}
	fields := inspected.Facts.Table.Fields
	if selected, err := format.ApplyFieldSelectionToTableDescribeResult(&inspected.Facts, fieldSelection(options)); err != nil {
		return nil, err
	} else if selected != nil && selected.Table != nil {
		fields = selected.Table.Fields
	}
	return &tableReader{provider: p, source: source, inspected: inspected, allFields: inspected.Facts.Table.Fields, fields: fields, selection: fieldSelection(options)}, nil
}

type tableReader struct {
	provider  *tableProvider
	source    Source
	inspected *InspectedTable
	allFields []datatype.FieldInfo
	fields    []datatype.FieldInfo
	selection *format.FieldSelectionOptions
	offset    int64
	closed    bool
}

func (r *tableReader) Fields() []datatype.FieldInfo { return datatype.CloneFieldInfos(r.fields) }

func (r *tableReader) Close(context.Context) error {
	r.closed = true
	return nil
}

func (r *tableReader) ReadRows(ctx context.Context, limit int) ([]map[string]interface{}, error) {
	if r.closed {
		return nil, fmt.Errorf("external table reader is closed")
	}
	if limit <= 0 {
		return nil, fmt.Errorf("external table read limit must be positive")
	}
	content, err := r.provider.open(ctx)
	if err != nil {
		return nil, err
	}
	defer content.Close()
	source := r.source
	source.Content = content
	rows := make([]map[string]interface{}, 0, limit)
	window := int64(limit)
	err = r.provider.client.Read(ctx, source, r.inspected, r.offset, &window, func(batch arrow.RecordBatch) error {
		converted, err := recordBatchRows(batch, r.allFields)
		if err != nil {
			return err
		}
		rows = append(rows, format.ApplyFieldSelectionToRows(converted, r.selection)...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	r.offset += int64(len(rows))
	return rows, nil
}

func fieldSelection(options *format.ParseOptions) *format.FieldSelectionOptions {
	if options == nil {
		return nil
	}
	return options.FieldSelection
}

func recordBatchRows(batch arrow.RecordBatch, fields []datatype.FieldInfo) ([]map[string]interface{}, error) {
	if batch == nil || int(batch.NumCols()) != len(fields) {
		return nil, fmt.Errorf("external table stream column count differs from inspection")
	}
	rows := make([]map[string]interface{}, batch.NumRows())
	for i := range rows {
		rows[i] = make(map[string]interface{}, len(fields))
	}
	for column, field := range fields {
		values, err := arrowColumnValues(batch.Column(column))
		if err != nil {
			return nil, fmt.Errorf("external table column %q: %w", field.Name, err)
		}
		if len(values) != len(rows) {
			return nil, fmt.Errorf("external table column %q row count differs from stream", field.Name)
		}
		for row, value := range values {
			rows[row][field.Name] = value
		}
	}
	return rows, nil
}

func arrowColumnValues(column arrow.Array) ([]interface{}, error) {
	values := make([]interface{}, column.Len())
	for i := 0; i < column.Len(); i++ {
		if column.IsNull(i) {
			continue
		}
		switch typed := column.(type) {
		case *array.Boolean:
			values[i] = typed.Value(i)
		case *array.Int64:
			values[i] = typed.Value(i)
		case *array.Float64:
			values[i] = typed.Value(i)
		case *array.String:
			values[i] = typed.Value(i)
		case *array.Binary:
			values[i] = append([]byte(nil), typed.Value(i)...)
		case *array.Date32:
			values[i] = typed.Value(i).ToTime()
		case *array.Timestamp:
			unit, ok := column.DataType().(*arrow.TimestampType)
			if !ok {
				return nil, fmt.Errorf("timestamp column has invalid Arrow type")
			}
			values[i] = typed.Value(i).ToTime(unit.Unit)
		default:
			return nil, fmt.Errorf("unsupported Arrow column type %s", column.DataType())
		}
	}
	return values, nil
}

var _ format.BoundTableProvider = (*tableProvider)(nil)
var _ format.TableReader = (*tableReader)(nil)
