package text

import (
	"context"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
)

const defaultTextReadLimit int64 = 16 * 1024
const offlinePreviewMarker = `<meta name="addp-preview-policy" content="` + string(format.OfflineModel3DPreviewPolicy) + `">`

type Plugin struct {
	formatType format.FormatType
}

func NewPlugin(formatType format.FormatType) Plugin {
	return Plugin{formatType: formatType}
}

func (p Plugin) Format() format.FormatType {
	return p.formatType
}

func (p Plugin) Descriptor() format.FormatDescriptor {
	descriptor := format.FormatDescriptor{
		ID:       "builtin-" + string(p.formatType),
		Format:   p.formatType,
		DataType: datatype.Document,
		Layouts:  []string{format.LayoutSingle},
	}
	switch p.formatType {
	case format.FormatHTML:
		descriptor.I18nKey = "format.html"
		descriptor.Identification = format.FormatIdentification{Extensions: []string{".html"}, MimeTypes: []string{"text/html"}}
	case format.FormatMarkdown:
		descriptor.I18nKey = "format.markdown"
		descriptor.Identification = format.FormatIdentification{
			Extensions: []string{".md", ".markdown"},
			MimeTypes:  []string{"text/markdown", "text/x-markdown"},
		}
	default:
		descriptor.I18nKey = "format.text"
		descriptor.Format = format.FormatText
		descriptor.ID = "builtin-text"
		descriptor.Identification = format.FormatIdentification{
			Extensions: []string{".txt"},
			MimeTypes:  []string{"text/plain"},
		}
	}
	return descriptor
}

func (p Plugin) DescribeDocument(ctx context.Context, input io.Reader, options *format.ParseOptions) (*datatype.DocumentInfo, error) {
	return &datatype.DocumentInfo{
		Encoding: "utf-8",
	}, nil
}

func (p Plugin) ReadDocumentText(ctx context.Context, input io.Reader, limit int64, _ *format.ParseOptions) (string, bool, error) {
	if limit <= 0 {
		limit = defaultTextReadLimit
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}

	data, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil {
		return "", false, err
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}

	truncated := int64(len(data)) > limit
	if truncated {
		data = data[:limit]
	}
	if !utf8.Valid(data) {
		data = []byte(string(data))
	}
	return strings.TrimPrefix(string(data), "\ufeff"), truncated, nil
}

// DescribeFormat records the only controlled HTML extension understood by
// platform consumers. The marker is emitted by Model3D's glb_to_html operator
// and is deliberately limited to a bounded prefix. It is a format fact, never
// an authorization grant.
func (p Plugin) DescribeFormat(ctx context.Context, input io.Reader, _ *format.ParseOptions) (map[string]interface{}, error) {
	if p.formatType != format.FormatHTML {
		return map[string]interface{}{}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(input, 64*1024))
	if err != nil {
		return nil, err
	}
	if strings.Contains(string(data), offlinePreviewMarker) {
		return map[string]interface{}{"preview_policy": format.OfflineModel3DPreviewPolicy}, nil
	}
	return map[string]interface{}{}, nil
}

func init() {
	if err := format.RegisterFormatPlugin(NewPlugin(format.FormatHTML)); err != nil {
		panic(err)
	}
	if err := format.RegisterFormatPlugin(NewPlugin(format.FormatText)); err != nil {
		panic(err)
	}
	if err := format.RegisterFormatPlugin(NewPlugin(format.FormatMarkdown)); err != nil {
		panic(err)
	}
}
