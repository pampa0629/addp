package preview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/common/format/external"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/manager/internal/models"
	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
)

func externalObjectTable(engineType, itemType string, attrs map[string]interface{}) bool {
	return engineType == "minio" && itemType == "object" &&
		itemDataTypeFromMetaAttributes(attrs) == "table" && itemLayoutFromMetaAttributes(attrs) == format.LayoutSingle &&
		commonJSON.String(attrs, "item.format_plugin", "id") != "" &&
		commonJSON.String(attrs, "item.format_plugin", "version") != ""
}

func previewExternalObjectTable(ctx context.Context, req *PreviewRequest) (*models.TablePreview, error) {
	page, size := max(req.Page, 1), req.PageSize
	if size <= 0 {
		size = 20
	}
	if size > 2000 || page > math.MaxInt/size {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, errors.New("external table preview window exceeds budget"))
	}
	if req.TenantID == nil || *req.TenantID == 0 || req.CheckNativeTableRead == nil {
		return nil, ErrSourceAuthorizationRequired
	}
	check := func() error { return req.CheckNativeTableRead(ctx, req.ProviderPath) }
	if err := check(); err != nil {
		return nil, err
	}
	version := commonJSON.String(req.Attributes, "storage", "content_hash")
	sizeBytes := commonJSON.Int64(req.Attributes, "storage", "total_size")
	if req.ScannedDepth != "deep" || commonJSON.String(req.Attributes, "storage", "content_hash_algorithm") != "sha256" ||
		len(version) != sha256.Size*2 || sizeBytes <= 0 || sizeBytes == math.MaxInt64 || req.ProviderPath.StringPath() != req.PhysicalPath {
		return nil, ErrPreviewSourceRefreshRequired
	}
	reader, release, err := req.externalTable(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve external table: %v", ErrPreviewSourceUnavailable, err)
	}
	if release.Descriptor.ID != commonJSON.String(req.Attributes, "item.format_plugin", "id") {
		return nil, ErrPreviewSourceRefreshRequired
	}
	snapshot, err := os.CreateTemp("", "addp-external-table-preview-*")
	if err != nil {
		return nil, fmt.Errorf("%w: stage external table: %v", ErrPreviewSourceUnavailable, err)
	}
	defer func() {
		snapshot.Close()
		os.Remove(snapshot.Name())
	}()
	if err := stageExternalObjectTable(ctx, req, snapshot, sizeBytes, version); err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	source := external.Source{TenantID: *req.TenantID, Locator: req.Locator, Version: version, Content: io.NewSectionReader(snapshot, 0, sizeBytes)}
	table, err := reader.Inspect(ctx, source)
	if err != nil {
		return nil, fmt.Errorf("%w: inspect external table: %v", ErrPreviewSourceUnavailable, err)
	}
	if req.CheckTableSchema != nil {
		if err := req.CheckTableSchema(table.Facts.Table.Fields); err != nil {
			return nil, err
		}
	}
	if err := check(); err != nil {
		return nil, err
	}
	source.Content = io.NewSectionReader(snapshot, 0, sizeBytes)
	offset, limit := int64((page-1)*size), int64(size)
	rows := make([]map[string]interface{}, 0, size)
	fields := table.Facts.Table.Fields
	var authorizationErr error
	err = reader.Read(ctx, source, table, offset, &limit, func(batch arrow.RecordBatch) error {
		if authorizationErr = check(); authorizationErr != nil {
			return authorizationErr
		}
		for index := 0; index < int(batch.NumRows()); index++ {
			row := make(map[string]interface{}, len(fields))
			for column, field := range fields {
				value, err := externalArrowPreviewValue(batch.Column(column), index)
				if err != nil {
					return err
				}
				row[field.Name] = value
			}
			rows = append(rows, row)
		}
		return nil
	})
	if authorizationErr != nil {
		return nil, authorizationErr
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read external table: %v", ErrPreviewSourceUnavailable, err)
	}
	if err := check(); err != nil {
		return nil, err
	}
	return runtimeFileTablePage(table.Facts.Table, rows, page, size), nil
}

// externalArrowPreviewValue converts the bounded Arrow types declared by the
// external table protocol into values suitable for the Manager preview DTO.
// TableClient validates the schema before this point, so unsupported Arrow
// types indicate a protocol implementation error and are returned explicitly
// instead of causing a type assertion panic.
func externalArrowPreviewValue(column arrow.Array, index int) (interface{}, error) {
	if column.IsNull(index) {
		return nil, nil
	}
	switch values := column.(type) {
	case *array.Boolean:
		return values.Value(index), nil
	case *array.Int64:
		return values.Value(index), nil
	case *array.Float64:
		return values.Value(index), nil
	case *array.String:
		return values.Value(index), nil
	case *array.Binary:
		return append([]byte(nil), values.Value(index)...), nil
	case *array.Date32:
		return values.Value(index).ToTime(), nil
	case *array.Timestamp:
		return values.Value(index).ToTime(arrow.Microsecond), nil
	default:
		return nil, fmt.Errorf("unsupported external Arrow preview column %T", column)
	}
}

// The source can change between store calls. Both host requests use one
// request-local snapshot verified against the SHA-256 recorded by the scan.
func stageExternalObjectTable(ctx context.Context, req *PreviewRequest, snapshot io.Writer, size int64, version string) error {
	reader, ok := req.EnginePlugin.(plugin.ContentReadableProvider)
	if !ok {
		return ErrPreviewSourceUnavailable
	}
	body, err := reader.OpenContent(ctx, plugin.ConnectionInfo(req.Engine.ConnectionInfo), req.ProviderPath, plugin.ReadOptions{})
	if err != nil {
		return fmt.Errorf("%w: open external table: %v", ErrPreviewSourceUnavailable, err)
	}
	defer body.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(snapshot, hash), io.LimitReader(body, size+1))
	if err != nil {
		return fmt.Errorf("%w: stage external table source: %v", ErrPreviewSourceUnavailable, err)
	}
	if n != size || hex.EncodeToString(hash.Sum(nil)) != version {
		return ErrPreviewSourceRefreshRequired
	}
	return nil
}
