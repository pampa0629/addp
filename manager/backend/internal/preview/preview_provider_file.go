package preview

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/addp/common/contentio"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"

	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/common/resourcetree"
	commonSpatial "github.com/addp/common/spatial"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/objectcontent"
	"github.com/addp/manager/internal/resourceutil"
)

// FileTablePreviewProvider 通用文件表预览 Provider。
// 按 format 层拆分后的能力入口读取 table 信息和样本数据。
type FileTablePreviewProvider struct{}

type tablePreviewContentContext struct {
	reader contentio.Reader
	bucket string
	path   string
}

func NewFileTablePreviewProvider() PreviewProvider {
	return &FileTablePreviewProvider{}
}

func (p *FileTablePreviewProvider) Name() string {
	return "builtin:file-table"
}

func contentReaderContextForPreview(req *PreviewRequest) (plugin.ConnectionInfo, plugin.ContentReadableProvider, plugin.EngineCatalogProvider, error) {
	if req == nil || req.Engine == nil {
		return nil, nil, nil, fmt.Errorf("engine is required")
	}
	pl, err := plugin.Get(req.Engine.EngineType)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("unsupported engine type: %s", req.Engine.EngineType)
	}
	contentReader, ok := pl.(plugin.ContentReadableProvider)
	if !ok {
		return nil, nil, nil, fmt.Errorf("engine %s does not implement ContentReadableProvider", req.Engine.EngineType)
	}
	catalogProvider, _ := pl.(plugin.EngineCatalogProvider)
	connInfo := plugin.ConnectionInfo(req.Engine.ConnectionInfo)
	return connInfo, contentReader, catalogProvider, nil
}

func (p *FileTablePreviewProvider) Preview(ctx context.Context, req *PreviewRequest) (*models.TablePreview, error) {
	if req != nil && req.externalTable != nil {
		return previewExternalObjectTable(ctx, req)
	}
	if req != nil && req.RuntimeTableProvider != nil {
		return previewRuntimeFileTable(ctx, req)
	}
	contentCtx, err := p.contentContextForPreview(req)
	if err != nil {
		return nil, err
	}

	// 使用共享 dataitem 口径识别格式，避免在 provider 内重复维护扩展名别名。
	formatType := p.resolveFormat(req)
	fullPath := contentCtx.path

	// 构建解析选项
	opts, err := p.buildParseOptions(formatType, req)
	if err != nil {
		return nil, err
	}
	contentReader := contentCtx.reader
	if req.TrajectorySelection != nil {
		return p.previewTrajectory(ctx, contentReader, contentCtx.bucket, fullPath, formatType, opts, req)
	}
	if strings.TrimSpace(req.ChildName) != "" {
		resolved, err := p.resolveContainerChild(ctx, contentReader, fullPath, formatType, req)
		if err != nil {
			return nil, err
		}
		contentReader = resolved.Reader
		fullPath = resolved.Ref.Path
		formatType = resolved.Format
		opts = resolved.ParentOptions
		if opts == nil {
			opts, err = p.buildParseOptions(formatType, req)
			if err != nil {
				return nil, err
			}
		}
	}

	if refInfoProvider, err := format.GetMultiTableInfoProvider(formatType); err == nil {
		refSampleReader, err := format.GetMultiTableSampleReader(formatType)
		if err != nil {
			return nil, fmt.Errorf("no multi table sample reader for format %s: %w", formatType, err)
		}
		refs := refsForPreview(fullPath, formatType, req.Attributes)
		preview, err := p.previewRefs(ctx, contentReader, refs, fullPath, contentCtx.bucket, formatType, refInfoProvider, refSampleReader, opts, req)
		if err != nil {
			return nil, err
		}
		attachMultiRefPreview(preview, formatType, refs)
		return preview, nil
	}

	sampleReader, err := format.GetTableSampleReader(formatType)
	if err != nil {
		return nil, fmt.Errorf("no table sample reader for format %s: %w", formatType, err)
	}
	infoProvider, infoErr := format.GetTableInfoProvider(formatType)
	if infoErr != nil && tableInfoFromMetaAttributes(req.Attributes, "table") == nil {
		return nil, fmt.Errorf("no table info provider for format %s: %w", formatType, infoErr)
	}

	// 其他格式：流式处理
	return p.previewStreamable(ctx, contentReader, contentCtx.bucket, fullPath, formatType, infoProvider, sampleReader, opts, req)
}

func resolvePreviewContainerChild(ctx context.Context, parent contentio.Reader, parentPath string, parentFormat format.FormatType, req *PreviewRequest) (*format.ContainerChildResource, error) {
	return resolvePreviewContainerChildFromResource(ctx, parent, contentio.NewRef(parentPath, contentio.RoleMain), parentFormat, req)
}

func resolvePreviewContainerChildFromResource(ctx context.Context, parent contentio.Reader, parentRef contentio.Ref, parentFormat format.FormatType, req *PreviewRequest) (*format.ContainerChildResource, error) {
	child, err := resolvePreviewContainerChildInput(ctx, parent, parentRef, parentFormat, req)
	if err != nil {
		return nil, err
	}
	resolver, err := format.GetContainerChildResolver(parentFormat)
	if err != nil {
		return nil, fmt.Errorf("no container child resolver for format %s: %w", parentFormat, err)
	}
	resolved, err := resolver.ResolveContainerChild(ctx, parent, parentRef, objectcontent.ContainerChildInfoFromMap(child), format.ChildTableParseOptions(req.ChildName, child))
	if err != nil {
		return nil, err
	}
	if resolved == nil {
		return nil, fmt.Errorf("container child %s resolved to nil", req.ChildName)
	}
	if resolved.ResourceKind == format.ContainerChildResourceNative {
		resolved.Reader = resolved.ParentReader
		resolved.Ref = resolved.ParentRef
		resolved.Format = resolved.ParentFormat
	}
	if resolved.Reader == nil {
		return nil, fmt.Errorf("container child %s has no reader", req.ChildName)
	}
	return resolved, nil
}

func resolvePreviewContainerChildInput(ctx context.Context, parent contentio.Reader, parentRef contentio.Ref, parentFormat format.FormatType, req *PreviewRequest) (map[string]interface{}, error) {
	if req == nil {
		return nil, fmt.Errorf("preview request is required")
	}
	childName := strings.TrimSpace(req.ChildName)
	if childName == "" {
		return nil, fmt.Errorf("container child name is required")
	}

	child := containerChildInputForRequest(req.Attributes, childName)
	if datatype.IsConcreteDataType(datatype.ParseDataType(commonJSON.InterfaceString(child["data_type"]))) {
		return child, nil
	}

	provider, err := format.GetContainerInfoProvider(parentFormat)
	if err != nil {
		return nil, fmt.Errorf("no container info provider for format %s: %w", parentFormat, err)
	}
	reader, err := parent.Open(ctx, parentRef)
	if err != nil {
		return nil, fmt.Errorf("failed to open parent container for child discovery: %w", err)
	}
	defer reader.Close()

	info, err := provider.DescribeContainer(ctx, reader, format.ContainerParseOptions(0, 0))
	if err != nil {
		return nil, fmt.Errorf("failed to describe %s container children: %w", parentFormat, err)
	}
	info = objectcontent.ResolveContainerInfoForPreview(info)
	if info != nil {
		for _, describedChild := range info.Children {
			candidate := previewContainerChildInfoMap(describedChild)
			if containerChildNameMatches(candidate, childName) {
				return candidate, nil
			}
		}
	}

	return nil, fmt.Errorf("container child %q not found in %s container", childName, parentFormat)
}

func (p *FileTablePreviewProvider) resolveContainerChild(ctx context.Context, parent contentio.Reader, parentPath string, parentFormat format.FormatType, req *PreviewRequest) (*format.ContainerChildResource, error) {
	return resolvePreviewContainerChild(ctx, parent, parentPath, parentFormat, req)
}

func (p *FileTablePreviewProvider) contentContextForPreview(req *PreviewRequest) (*tablePreviewContentContext, error) {
	connInfo, contentReader, catalogProvider, err := contentReaderContextForPreview(req)
	if err != nil {
		return nil, err
	}
	switch previewRequestCatalogLeafTerm(req) {
	case "object":
		bucket, err := resolveBucket(plugin.GetString(connInfo, "bucket"), req.Schema)
		if err != nil {
			return nil, err
		}
		return &tablePreviewContentContext{
			reader: newObjectCatalogContentReader(contentReader, catalogProvider, connInfo, req.Engine.ID, bucket),
			bucket: bucket,
			path:   objectKeyFromPreviewRequest(req, bucket),
		}, nil
	case "file":
		path := fileSystemPathFromPreviewRequest(req)
		return &tablePreviewContentContext{
			reader: newFileCatalogContentReader(contentReader, catalogProvider, connInfo, req.Engine.ID),
			bucket: req.Schema,
			path:   path,
		}, nil
	default:
		return nil, fmt.Errorf("item type %s does not provide file content table preview", req.ItemType)
	}
}

// previewStreamable 处理具备 table info/sample provider 的单资源表格格式。
func (p *FileTablePreviewProvider) previewStreamable(
	ctx context.Context,
	contentReader contentio.Reader,
	bucket, fullPath string,
	formatType format.FormatType,
	infoProvider format.TableInfoProvider,
	sampleReader format.TableSampleReader,
	opts *format.ParseOptions,
	req *PreviewRequest,
) (*models.TablePreview, error) {
	if err := validateIndexedDelimitedSource(ctx, req, formatType); err != nil {
		return nil, err
	}
	tableInfo := tableInfoFromMetaAttributes(req.Attributes, "table")
	spatialInfo := spatialInfoFromMetaAttributes(req.Attributes)
	if tableInfo == nil {
		if infoProvider == nil {
			return nil, fmt.Errorf("no table info provider for format %s", formatType)
		}
		// 获取对象流
		object, err := contentReader.Open(ctx, contentio.NewRef(fullPath, contentio.RoleMain))
		if err != nil {
			return nil, fmt.Errorf("failed to get object: %w", err)
		}
		defer object.Close()

		// 解析 TableInfo（获取列信息和总行数）
		result, err := infoProvider.DescribeTable(ctx, object, opts)
		if err != nil {
			return nil, fmt.Errorf("failed to parse table info: %w", err)
		}
		tableInfo = format.TableInfoFromDescribeResult(result)
		if encoding := commonJSON.InterfaceString(result.FormatInfo["encoding"]); encoding != "" {
			copied := *opts
			copied.Encoding = encoding
			opts = &copied
		}
		spatialInfo = result.Spatial.Clone()
	}

	// 提取列名
	columns := make([]string, len(tableInfo.Fields))
	for i, field := range tableInfo.Fields {
		columns[i] = field.Name
	}

	// 获取总行数
	var totalCount *int
	if tableInfo.RowCount != nil {
		totalCount = models.ExactPreviewTotal(int(*tableInfo.RowCount))
	}

	// 计算分页参数
	pageSize := req.PageSize
	if pageSize <= 0 || pageSize > 2000 {
		pageSize = 100
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * pageSize
	readLimit := pageSize + 1

	object, sampleOpts, usedAccessIndex, err := p.openSampleReader(ctx, contentReader, fullPath, tableInfo, opts, req, offset, readLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to reopen object for data: %w", err)
	}
	defer object.Close()

	// 读取分页数据
	rows, err := sampleReader.SampleTable(ctx, object, int64(offset), int64(readLimit), sampleOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to read data: %w", err)
	}
	if req.Attributes != nil && format.UsesTextIntegerInference(formatType) {
		for _, row := range rows {
			for _, field := range tableInfo.Fields {
				var observed format.RecordIntegerColumn
				if err := observed.Observe(row[field.Name]); err != nil {
					return nil, err
				}
				var fact datatype.FieldInfo
				observed.Apply(&fact)
				if format.IntegerMetadataNeedsRefresh(fact, field) {
					return nil, ErrPreviewSourceRefreshRequired
				}
			}
		}
	}
	if err := validateIndexedDelimitedSource(ctx, req, formatType); err != nil {
		return nil, err
	}

	// 探测行只用于后续页判断，不进入预览响应或数据保护。
	hasMore := len(rows) > pageSize
	if hasMore {
		rows = rows[:pageSize]
	}

	// 检测几何列（用于空间数据）
	geometryColumns := p.detectGeometryColumns(tableInfo)
	srid := 0
	sourceCRS := ""
	var sourceCRSDefinition *datatype.CRSDefinition
	if spatialInfo != nil {
		srid = spatialInfo.PrimarySRIDValue()
		sourceCRS = spatialInfo.PrimaryCRSRef()
		sourceCRSDefinition = spatialInfo.CRSDefinitionByID(sourceCRS)
	}
	spatialContract := tablePreviewSpatialCRSContract(geometryColumns, srid, sourceCRS, sourceCRSDefinition)
	extent := tablePreviewSpatialExtent(spatialInfo)

	preview := &models.TablePreview{
		Mode:                PreviewModeTable,
		Columns:             columns,
		Fields:              append([]datatype.FieldInfo(nil), tableInfo.Fields...),
		Rows:                rows,
		Total:               totalCount,
		HasMore:             hasMore,
		Page:                page,
		PageSize:            pageSize,
		GeometryColumns:     geometryColumns,
		GeometryColumn:      spatialContract.GeometryColumn,
		SourceSRID:          spatialContract.SourceSRID,
		SourceCRS:           spatialContract.SourceCRS,
		SourceCRSDefinition: spatialContract.SourceCRSDefinition,
		TransformStatus:     spatialContract.TransformStatus,
		PreviewHint:         spatialContract.PreviewHint,
		SRID:                srid,
		Extent:              extent,
		Object: &models.ObjectPreview{
			Bucket:      bucket,
			Path:        fullPath,
			ContentType: p.getContentType(formatType),
			EngineID:    previewRequestEngineID(req),
			StorageRef:  storageRefForPreview(req, bucket, fullPath),
			Download:    previewDownloadPlan(previewRequestEngineID(req), req.ItemType, storageRefForPreview(req, bucket, fullPath), fullPath, p.getContentType(formatType)),
			Content: &models.ObjectPreviewContent{
				Kind: string(formatType),
			},
		},
	}
	if shouldRecommendAccessIndexRefresh(req, formatType, opts, usedAccessIndex) {
		appendPreviewAdvisory(preview, &models.PreviewAdvisory{
			Code:     "access_index_refresh_recommended",
			Severity: "info",
			Action:   "item_refresh",
		})
	}
	return preview, nil
}

func containerChildNameMatches(child map[string]interface{}, childName string) bool {
	for _, key := range []string{"name", "table", "key", "path"} {
		if strings.EqualFold(strings.TrimSpace(commonJSON.InterfaceString(child[key])), childName) {
			return true
		}
	}
	return false
}

func (p *FileTablePreviewProvider) openSampleReader(
	ctx context.Context,
	contentReader contentio.Reader,
	fullPath string,
	tableInfo *datatype.TableInfo,
	opts *format.ParseOptions,
	req *PreviewRequest,
	offset int,
	pageSize int,
) (io.ReadCloser, *format.ParseOptions, bool, error) {
	if reader, sampleOpts, ok := p.openIndexedRangeReader(ctx, tableInfo, opts, req, offset, pageSize); ok {
		return reader, sampleOpts, true, nil
	}
	reader, err := contentReader.Open(ctx, contentio.NewRef(fullPath, contentio.RoleMain))
	return reader, opts, false, err
}

func shouldRecommendAccessIndexRefresh(req *PreviewRequest, formatType format.FormatType, opts *format.ParseOptions, usedAccessIndex bool) bool {
	if req == nil || usedAccessIndex || !isContentFileItemType(req.ItemType) {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(req.ScannedDepth), "deep") {
		return false
	}
	if formatType == "" || formatType == format.FormatUnknown || !format.SupportsAccessIndex(formatType, opts) {
		return false
	}
	return !usableTableAccessIndex(tableAccessIndexFromMetaAttributes(req.Attributes))
}

func storageRefForPreview(req *PreviewRequest, bucket string, fullPath string) string {
	if previewRequestCatalogLeafTerm(req) == "object" {
		if strings.HasPrefix(fullPath, bucket+"/") {
			return fullPath
		}
		return bucket + "/" + strings.TrimPrefix(fullPath, "/")
	}
	return fullPath
}

func (p *FileTablePreviewProvider) openIndexedRangeReader(
	ctx context.Context,
	tableInfo *datatype.TableInfo,
	opts *format.ParseOptions,
	req *PreviewRequest,
	offset int,
	pageSize int,
) (io.ReadCloser, *format.ParseOptions, bool) {
	if req == nil || req.Engine == nil || tableInfo == nil {
		return nil, nil, false
	}
	index := tableAccessIndexFromMetaAttributes(req.Attributes)
	if !usableTableAccessIndex(index) || !format.SupportsAccessIndex(p.resolveFormat(req), opts) {
		return nil, nil, false
	}
	anchor, length := rangeForTableWindow(index, int64(offset), int64(pageSize), resourceutil.Int64Attribute(req.Attributes, "total_size"))
	if length <= 0 {
		return nil, nil, false
	}
	pl, err := plugin.Get(req.Engine.EngineType)
	if err != nil {
		return nil, nil, false
	}
	rangeReader, ok := pl.(plugin.RangeReadableProvider)
	if !ok {
		return nil, nil, false
	}
	connInfo := plugin.ConnectionInfo(req.Engine.ConnectionInfo)
	if previewRequestCatalogLeafTerm(req) == "file" {
		reader, err := rangeReader.OpenRange(ctx, connInfo, req.ProviderPath, plugin.ReadOptions{
			Offset: anchor.ByteOffset,
			Length: length,
		})
		if err != nil {
			return nil, nil, false
		}
		return reader, positionedTableSampleOptions(opts, tableInfo, anchor.Row), true
	}
	bucket := commonJSON.String(req.Attributes, "storage", "bucket")
	if bucket == "" {
		resolved, err := resolveBucket(plugin.GetString(connInfo, "bucket"), req.Schema)
		if err != nil {
			return nil, nil, false
		}
		bucket = resolved
	}
	reader, err := rangeReader.OpenRange(ctx, connInfo, req.ProviderPath, plugin.ReadOptions{
		Offset: anchor.ByteOffset,
		Length: length,
	})
	if err != nil {
		return nil, nil, false
	}
	return reader, positionedTableSampleOptions(opts, tableInfo, anchor.Row), true
}

func positionedTableSampleOptions(opts *format.ParseOptions, tableInfo *datatype.TableInfo, row int64) *format.ParseOptions {
	baseOpts := format.DefaultParseOptions()
	if opts != nil {
		copied := *opts
		baseOpts = &copied
	}
	sampleOpts := *baseOpts
	sampleOpts.TableSample = &format.TableSampleOptions{
		Fields:            tableInfo.Fields,
		InputStartsAtRow:  row,
		InputIsPositioned: true,
	}
	return &sampleOpts
}

func usableTableAccessIndex(index *datatype.AccessIndex) bool {
	return index != nil &&
		index.Kind == datatype.AccessIndexKindSparseRow &&
		index.Unit == datatype.AccessIndexUnitRow &&
		index.OffsetUnit == datatype.AccessIndexOffsetByte &&
		len(index.Anchors) > 0
}

func rangeForTableWindow(index *datatype.AccessIndex, offset, limit, totalSize int64) (datatype.AccessIndexAnchor, int64) {
	anchors := append([]datatype.AccessIndexAnchor(nil), index.Anchors...)
	sort.Slice(anchors, func(i, j int) bool {
		return anchors[i].Row < anchors[j].Row
	})
	anchor := anchors[0]
	for _, candidate := range anchors {
		if candidate.Row <= offset {
			anchor = candidate
			continue
		}
		break
	}
	endRow := offset + limit
	endByte := totalSize
	for _, candidate := range anchors {
		if candidate.Row >= endRow && candidate.ByteOffset > anchor.ByteOffset {
			endByte = candidate.ByteOffset
			break
		}
	}
	if endByte <= anchor.ByteOffset {
		return anchor, 0
	}
	return anchor, endByte - anchor.ByteOffset
}

func tableAccessIndexFromMetaAttributes(attrs map[string]interface{}) *datatype.AccessIndex {
	indexAttrs := commonJSON.Section(attrs, "access_index.table")
	if len(indexAttrs) == 0 {
		return nil
	}
	index := &datatype.AccessIndex{
		Kind:        commonJSON.InterfaceString(indexAttrs["kind"]),
		DataType:    datatype.DataType(commonJSON.InterfaceString(indexAttrs["data_type"])),
		Format:      normalizeObjectContentRequestFormat(commonJSON.InterfaceString(indexAttrs["format"])),
		Unit:        commonJSON.InterfaceString(indexAttrs["unit"]),
		OffsetUnit:  commonJSON.InterfaceString(indexAttrs["offset_unit"]),
		Step:        commonJSON.InterfaceInt64(indexAttrs["step"]),
		RowCount:    commonJSON.InterfaceInt64(indexAttrs["row_count"]),
		HeaderBytes: commonJSON.InterfaceInt64(indexAttrs["header_bytes"]),
		Source:      commonJSON.InterfaceMap(indexAttrs["source"]),
		Anchors:     accessIndexAnchorsFromAttribute(indexAttrs["anchors"]),
	}
	return index
}

func accessIndexAnchorsFromAttribute(value interface{}) []datatype.AccessIndexAnchor {
	items := commonJSON.InterfaceSlice(value)
	anchors := make([]datatype.AccessIndexAnchor, 0, len(items))
	for _, item := range items {
		attrs := commonJSON.InterfaceMap(item)
		if len(attrs) == 0 {
			continue
		}
		anchors = append(anchors, datatype.AccessIndexAnchor{
			Row:        commonJSON.InterfaceInt64(attrs["row"]),
			ByteOffset: commonJSON.InterfaceInt64(attrs["byte_offset"]),
		})
	}
	return anchors
}

func cloneInterfaceMap(values map[string]interface{}) map[string]interface{} {
	if len(values) == 0 {
		return nil
	}
	cloned := make(map[string]interface{}, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

// previewRefs 处理多 ref表格格式。
func (p *FileTablePreviewProvider) previewRefs(
	ctx context.Context,
	reader contentio.Reader,
	refs []format.RelatedRef,
	fullPath string,
	bucket string,
	formatType format.FormatType,
	infoProvider format.MultiTableInfoProvider,
	sampleReader format.MultiTableSampleReader,
	opts *format.ParseOptions,
	req *PreviewRequest,
) (*models.TablePreview, error) {
	// 解析 TableInfo
	tableInfo := tableInfoFromMetaAttributes(req.Attributes, "table")
	spatialInfo := spatialInfoFromMetaAttributes(req.Attributes)
	if tableInfo == nil {
		result, err := infoProvider.DescribeMultiTable(ctx, reader, refs, opts)
		if err != nil {
			return nil, fmt.Errorf("failed to parse %s ref table info: %w", formatType, err)
		}
		tableInfo = format.TableInfoFromDescribeResult(result)
		spatialInfo = result.Spatial.Clone()
	}
	spatialInfo = enrichSpatialInfoFromProjectionRef(ctx, reader, refs, spatialInfo)

	// 提取列名
	columns := make([]string, len(tableInfo.Fields))
	for i, field := range tableInfo.Fields {
		columns[i] = field.Name
	}

	// 获取总行数
	var totalCount *int
	if tableInfo.RowCount != nil {
		totalCount = models.ExactPreviewTotal(int(*tableInfo.RowCount))
	}

	// 计算分页参数
	pageSize := req.PageSize
	if pageSize <= 0 || pageSize > 2000 {
		pageSize = 100
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * pageSize
	readLimit := pageSize + 1

	// 读取分页数据
	rows, err := sampleReader.SampleMultiTable(ctx, reader, refs, int64(offset), int64(readLimit), opts)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s ref table data: %w", formatType, err)
	}

	hasMore := len(rows) > pageSize
	if hasMore {
		rows = rows[:pageSize]
	}

	// 检测几何列
	geometryColumns := p.detectGeometryColumns(tableInfo)
	srid := 0
	sourceCRS := ""
	var sourceCRSDefinition *datatype.CRSDefinition
	if spatialInfo != nil {
		srid = spatialInfo.PrimarySRIDValue()
		sourceCRS = spatialInfo.PrimaryCRSRef()
		sourceCRSDefinition = spatialInfo.CRSDefinitionByID(sourceCRS)
	}
	spatialContract := tablePreviewSpatialCRSContract(geometryColumns, srid, sourceCRS, sourceCRSDefinition)
	extent := tablePreviewSpatialExtent(spatialInfo)

	objectPath := strings.Trim(fullPath, "/")
	if objectPath == "" {
		objectPath = strings.Trim(req.Table, "/")
	}
	storageRef := storageRefForPreview(req, bucket, objectPath)

	return &models.TablePreview{
		Mode:                PreviewModeTable,
		Columns:             columns,
		Fields:              append([]datatype.FieldInfo(nil), tableInfo.Fields...),
		Rows:                rows,
		Total:               totalCount,
		HasMore:             hasMore,
		Page:                page,
		PageSize:            pageSize,
		GeometryColumns:     geometryColumns,
		GeometryColumn:      spatialContract.GeometryColumn,
		SourceSRID:          spatialContract.SourceSRID,
		SourceCRS:           spatialContract.SourceCRS,
		SourceCRSDefinition: spatialContract.SourceCRSDefinition,
		TransformStatus:     spatialContract.TransformStatus,
		PreviewHint:         spatialContract.PreviewHint,
		SRID:                srid,
		Extent:              extent,
		Object: &models.ObjectPreview{
			Bucket:      bucket,
			Path:        objectPath,
			ContentType: p.getContentType(formatType),
			EngineID:    previewRequestEngineID(req),
			StorageRef:  storageRef,
			Download:    previewDownloadPlan(previewRequestEngineID(req), req.ItemType, storageRef, objectPath, "application/zip"),
			Content: &models.ObjectPreviewContent{
				Kind: string(formatType),
			},
		},
	}, nil
}

func enrichSpatialInfoFromProjectionRef(ctx context.Context, reader contentio.Reader, refs []format.RelatedRef, spatialInfo *datatype.SpatialInfo) *datatype.SpatialInfo {
	if reader == nil || spatialInfo == nil {
		return spatialInfo
	}
	sourceCRS := strings.TrimSpace(spatialInfo.PrimaryCRSRef())
	if strings.HasPrefix(strings.ToUpper(sourceCRS), "EPSG:") && spatialInfo.CRSDefinitionByID(sourceCRS) != nil {
		return spatialInfo
	}
	var projectionRef *format.RelatedRef
	for i := range refs {
		ref := refs[i]
		if strings.EqualFold(strings.TrimSpace(ref.Ref.Role), "projection") || strings.EqualFold(filepath.Ext(ref.Ref.Path), ".prj") {
			projectionRef = &ref
			break
		}
	}
	if projectionRef == nil {
		return spatialInfo
	}
	content, err := reader.Open(ctx, projectionRef.Ref)
	if err != nil {
		return spatialInfo
	}
	defer content.Close()
	data, err := io.ReadAll(io.LimitReader(content, 256*1024))
	if err != nil {
		return spatialInfo
	}
	definition := strings.TrimSpace(string(data))
	if definition == "" {
		return spatialInfo
	}
	srid := commonSpatial.ParseSRID(definition)
	if srid > 0 {
		sourceCRS = datatype.EPSGCRSRef(srid)
	} else if sourceCRS == "" {
		sourceCRS = datatype.CustomCRSRef(definition)
	}
	if sourceCRS == "" {
		return spatialInfo
	}
	enriched := spatialInfo.Clone()
	if srid > 0 {
		enriched.SRID = &srid
	}
	if enriched.CRSRef == "" || srid > 0 {
		enriched.CRSRef = sourceCRS
	}
	if len(enriched.GeometryColumns) > 0 && srid > 0 {
		enriched.GeometryColumns[0].SRID = &srid
	}
	if len(enriched.GeometryColumns) > 0 && (strings.TrimSpace(enriched.GeometryColumns[0].CRSRef) == "" || srid > 0) {
		enriched.GeometryColumns[0].CRSRef = sourceCRS
	}
	enriched.CRSDefinitions = append(enriched.CRSDefinitions, datatype.CRSDefinition{
		ID:                 sourceCRS,
		DefinitionEncoding: datatype.CRSDefinitionEncodingESRIWKT,
		Definition:         definition,
		Source:             datatype.CRSDefinitionSourceSidecarPRJ,
	})
	return enriched
}

func tablePreviewSpatialExtent(spatialInfo *datatype.SpatialInfo) []float64 {
	if spatialInfo == nil || spatialInfo.Extent == nil {
		return nil
	}
	extent := *spatialInfo.Extent
	return []float64{extent[0], extent[1], extent[2], extent[3]}
}

func attachMultiRefPreview(preview *models.TablePreview, formatType format.FormatType, refs []format.RelatedRef) {
	if preview == nil || preview.Object == nil || len(refs) == 0 {
		return
	}
	previewRefs := refPreviewDescriptors(formatType, refs)
	if preview.Object.Content == nil {
		preview.Object.Content = &models.ObjectPreviewContent{}
	}
	if preview.Object.Content.Metadata == nil {
		preview.Object.Content.Metadata = map[string]interface{}{}
	}
	preview.Object.Content.Metadata["refs"] = previewRefs
	preview.Object.Content.Metadata["layout"] = "multi"
	if preview.Object.Download != nil {
		preview.Object.Download.Kind = models.DownloadKindBundle
		preview.Object.Download.ContentType = "application/zip"
		preview.Object.Download.FileName = bundlePreviewFileName(preview.Object.StorageRef, formatType)
	}
}

func previewDownloadPlan(engineID uint, itemType string, storageRef, fileName, contentType string) *models.DownloadPlan {
	storageRef = strings.Trim(storageRef, "/")
	if engineID == 0 || storageRef == "" {
		return nil
	}
	fileName = path.Base(strings.Trim(fileName, "/"))
	if fileName == "." || fileName == "/" || fileName == "" {
		fileName = path.Base(storageRef)
	}
	downloadLocator := (&resourcetree.ResourceLocator{
		EngineID: engineID,
		Path:     resourcetree.ParseFullNamePath("", itemType, storageRef),
		Type:     resourcetree.ResourceType(strings.TrimSpace(itemType)),
	}).ToURI()
	return &models.DownloadPlan{
		Kind:        models.DownloadKindStream,
		URL:         "/api/v1/manager/downloads/file?locator=" + url.QueryEscape(downloadLocator),
		FileName:    fileName,
		ContentType: contentType,
		Refs: []models.DownloadRef{{
			StorageRef: storageRef,
			Role:       "main",
			Required:   true,
			Primary:    true,
			FileName:   fileName,
		}},
	}
}

func previewRequestEngineID(req *PreviewRequest) uint {
	if req == nil || req.Engine == nil {
		return 0
	}
	return req.Engine.ID
}

func bundlePreviewFileName(storageRef string, formatType format.FormatType) string {
	base := strings.TrimSuffix(path.Base(storageRef), path.Ext(storageRef))
	formatName := string(formatType)
	if formatName != "" && formatType != format.FormatUnknown && !strings.Contains(strings.ToLower(base), strings.ToLower(formatName)) {
		base += "." + formatName
	}
	if base == "" {
		base = "download"
	}
	return base + ".zip"
}

func refAttributeDescriptors(formatType format.FormatType, refs []format.RelatedRef) []map[string]interface{} {
	descriptors := format.DescribeRefs(formatType, refs)
	result := make([]map[string]interface{}, 0, len(descriptors))
	seen := map[string]bool{}
	for index, descriptor := range descriptors {
		key := strings.TrimSpace(descriptor.Key)
		if key == "" {
			key = strings.TrimSpace(descriptor.Role)
		}
		if key == "" {
			key = fmt.Sprintf("%d", index)
		}
		identity := strings.Trim(descriptor.Path, "/") + "|" + strings.TrimSpace(descriptor.Role)
		if seen[identity] {
			continue
		}
		seen[identity] = true
		item := map[string]interface{}{
			"key":      key,
			"path":     descriptor.Path,
			"role":     descriptor.Role,
			"label":    descriptor.Label,
			"required": descriptor.Required,
			"primary":  descriptor.Primary,
		}
		if descriptor.DataType != "" {
			item["data_type"] = descriptor.DataType
		}
		if descriptor.Format != "" {
			item["format"] = string(descriptor.Format)
		}
		if descriptor.Extension != "" {
			item["extension"] = descriptor.Extension
		}
		result = append(result, item)
	}
	return result
}

func refPreviewDescriptors(formatType format.FormatType, refs []format.RelatedRef) []map[string]interface{} {
	result := refAttributeDescriptors(formatType, refs)
	descriptors := format.DescribeRefs(formatType, refs)
	for index, descriptor := range descriptors {
		if index >= len(result) {
			break
		}
		item := result[index]
		hint := previewHintForRefDescriptor(&descriptor, descriptor.Path)
		item["preview_data_type"] = hint.DataType
		item["preview_format"] = string(hint.Format)
		item["preview_material"] = hint.Material
		item["preview_renderer"] = hint.Renderer
		item["previewable"] = hint.Previewable
	}
	return result
}

// buildParseOptions 根据 Meta 已识别的格式类型构建解析选项。
func (p *FileTablePreviewProvider) buildParseOptions(formatType format.FormatType, req ...*PreviewRequest) (*format.ParseOptions, error) {
	opts := &format.ParseOptions{
		HasHeader:  true,
		SampleSize: 100,
	}
	if len(req) > 0 && req[0] != nil && strings.TrimSpace(req[0].ChildName) != "" {
		return format.ChildTableParseOptions(req[0].ChildName, containerChildInputForRequest(req[0].Attributes, req[0].ChildName)), nil
	}
	if len(req) > 0 && req[0] != nil {
		opts.Encoding = commonJSON.String(req[0].Attributes, "format_info."+string(formatType), "encoding")
		if formatType == format.FormatCSV || formatType == format.FormatTSV {
			header, err := format.HeaderModeFromOptions(commonJSON.Section(req[0].Attributes, "type_info.table.native"))
			if err != nil {
				return nil, err
			}
			if header != nil {
				opts.HasHeader = *header
			}
		}
	}
	return opts, nil
}

func containerChildInputForRequest(attrs map[string]interface{}, childName string) map[string]interface{} {
	childName = strings.TrimSpace(childName)
	if childName == "" {
		return nil
	}
	containerAttrs := commonJSON.Section(attrs, "type_info.container")
	if resolved := objectcontent.ResolveContainerAttributeChildrenForPreview(formatNameFromMetaAttributes(attrs), commonJSON.InterfaceSlice(containerAttrs["children"])); resolved != nil && len(resolved.Children) > 0 {
		for _, child := range resolved.Children {
			if len(child) > 0 && containerChildNameMatches(child, childName) {
				return child
			}
		}
	}
	for _, item := range commonJSON.InterfaceSlice(containerAttrs["children"]) {
		child := commonJSON.InterfaceMap(item)
		if len(child) > 0 && containerChildNameMatches(child, childName) {
			return child
		}
	}
	return map[string]interface{}{"name": childName}
}

func containerChildKindFromMap(child map[string]interface{}) string {
	return strings.TrimSpace(commonJSON.InterfaceString(child["child_kind"]))
}

func (p *FileTablePreviewProvider) resolveFormat(req *PreviewRequest) format.FormatType {
	if req == nil {
		return format.FormatUnknown
	}
	return fileFormatTypeFromMetaAttributes(req.Attributes)
}

func normalizeFileTableFormat(formatName string) format.FormatType {
	return format.NormalizeFormat(formatName)
}

func normalizeObjectContentRequestFormat(formatName string) string {
	normalized := format.NormalizeFormat(formatName)
	if normalized == "" || normalized == format.FormatUnknown {
		return ""
	}
	return string(normalized)
}

func objectKeyFromPreviewRequest(req *PreviewRequest, bucket string) string {
	if req == nil {
		return ""
	}
	for _, path := range []string{
		req.PhysicalPath,
	} {
		path = strings.Trim(path, "/")
		if strings.HasPrefix(path, bucket+"/") {
			return strings.TrimPrefix(path, bucket+"/")
		}
		if path != "" {
			return path
		}
	}
	fullPath := req.Table
	if req.Schema != "" && req.Schema != bucket {
		fullPath = filepath.Join(req.Schema, req.Table)
	}
	return strings.Trim(fullPath, "/")
}

func fileSystemPathFromPreviewRequest(req *PreviewRequest) string {
	if req == nil {
		return ""
	}
	if req.PhysicalPath != "" {
		return strings.Trim(req.PhysicalPath, "/")
	}
	return strings.Trim(nfsPhysicalPath(req.Schema, req.Table), "/")
}

// detectGeometryColumns 检测几何列
func (p *FileTablePreviewProvider) detectGeometryColumns(tableInfo *datatype.TableInfo) []string {
	var geometryColumns []string
	for _, field := range tableInfo.Fields {
		if field.Type == datatype.FieldTypeGeometry {
			geometryColumns = append(geometryColumns, field.Name)
		}
	}
	return geometryColumns
}

// getContentType 根据格式类型返回 MIME 类型
func (p *FileTablePreviewProvider) getContentType(formatType format.FormatType) string {
	contentType := format.FormatToMIME(formatType)
	if contentType == "" {
		return "application/octet-stream"
	}
	return contentType
}
