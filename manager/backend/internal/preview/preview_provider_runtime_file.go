package preview

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/manager/internal/models"
)

func previewRuntimeFileTable(ctx context.Context, req *PreviewRequest) (*models.TablePreview, error) {
	page, size := req.Page, req.PageSize
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 2000 || page > math.MaxInt/size {
		return nil, fmt.Errorf("runtime table preview window exceeds budget")
	}
	options := format.DefaultParseOptions()
	options.ExtraParams = map[string]interface{}{}
	// Bind the metadata version as well as the version of this particular read.
	version := runtimeTableSourceVersion(req.Attributes, req.RuntimeTableProvider.Format())
	if version == "" {
		return nil, ErrPreviewSourceRefreshRequired
	}
	options.ExtraParams["source_version"] = version
	described, err := req.RuntimeTableProvider.DescribeTable(ctx, options)
	if err != nil {
		if errors.Is(err, format.ErrTableSourceChanged) {
			return nil, ErrPreviewSourceRefreshRequired
		}
		return nil, err
	}
	rows, err := req.RuntimeTableProvider.SampleTable(ctx, int64((page-1)*size), int64(size), options)
	if err != nil {
		if errors.Is(err, format.ErrTableSourceChanged) {
			return nil, ErrPreviewSourceRefreshRequired
		}
		return nil, err
	}
	return runtimeFileTablePage(described.Table, rows, page, size), nil
}

func runtimeTableSourceVersion(attrs map[string]interface{}, formatType format.FormatType) string {
	if formatType != format.FormatUnknown {
		if version := commonJSON.String(attrs, "format_info."+string(formatType), "source_version"); version != "" {
			return version
		}
	}
	// External format scans retain the immutable content hash in storage. It is
	// the source version when the plugin's inspect response does not add a
	// format-specific source_version fact.
	if version := commonJSON.String(attrs, "storage", "content_hash"); version != "" {
		return version
	}
	return commonJSON.String(attrs, "storage", "etag")
}

func runtimeFileTablePage(table *datatype.TableInfo, rows []map[string]interface{}, page, size int) *models.TablePreview {
	fields := table.Fields
	columns := make([]string, len(fields))
	meta := make([]models.ColumnMetadata, len(fields))
	for i, f := range fields {
		columns[i] = f.Name
		meta[i] = models.ColumnMetadata{ColumnName: f.Name, Type: string(f.Type), IsNullable: f.Nullable}
	}
	total := int(*table.RowCount)
	return &models.TablePreview{Mode: PreviewModeTable, Fields: fields, Columns: columns, ColumnMetadata: meta, Rows: rows, Total: models.ExactPreviewTotal(total), HasMore: page*size < total, Page: page, PageSize: size}
}
