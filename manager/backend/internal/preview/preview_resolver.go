package preview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/instanceprovider"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/workflowaccess"
	"github.com/addp/common/federatedquery"
	"github.com/addp/common/format"
	"github.com/addp/common/format/external"
	"github.com/addp/common/format/plugins/iceberg"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/common/logger"
	commonModels "github.com/addp/common/models"
	commonquery "github.com/addp/common/query"
	"github.com/addp/common/resourcetree"
	"github.com/addp/manager/internal/dataprofile"
	"github.com/addp/manager/internal/engineaccess"
	"github.com/addp/manager/internal/models"
)

var ErrPreviewRequiresScannedMeta = errors.New("preview requires scanned meta item or node")
var ErrPreviewMetadataUnavailable = errors.New("preview metadata dependency unavailable")
var ErrEngineAccessDenied = errors.New("engine not accessible for current tenant")
var ErrEngineLifecycleConflict = errors.New("source engine lifecycle prevents the connection")

func previewMetadataLookupError(err error) error {
	if err != nil {
		if status, ok := commonClient.TenantAPIStatusCode(err); !ok || status != http.StatusNotFound {
			return ErrPreviewMetadataUnavailable
		}
	}
	return ErrPreviewRequiresScannedMeta
}

// PreviewResolver 数据预览解析器
// 职责：
// 1. 解析 ResourceLocator URI
// 2. 选择合适的 PreviewProvider（通过 Registry）
// 3. 执行预览
// 4. 组装 PreviewResult
//
// 注意：重命名自 PreviewOrchestrator，避免与 Orchestrator 模块混淆
type PreviewResolver struct {
	registry                 *PreviewRegistry
	systemClient             *commonClient.SystemClient
	metaClient               *commonClient.MetaClient
	runtimeListClient        workflowRuntimeDescriptorListClient
	runtimeListClientFactory func(uint) workflowRuntimeDescriptorListClient
	formatSystem             *commonClient.SystemServiceClient
}

type workflowRuntimeDescriptorListClient interface {
	ListEngineRuntimeDescriptors(context.Context) ([]commonModels.EngineRuntimeDescriptor, error)
}

// NewPreviewResolver 创建预览解析器
func NewPreviewResolver(
	registry *PreviewRegistry,
	systemClient *commonClient.SystemClient,
	metaClient *commonClient.MetaClient,
	runtimeClients ...workflowRuntimeDescriptorListClient,
) *PreviewResolver {
	if registry == nil {
		registry = NewPreviewRegistry()
	}

	var runtimeClient workflowRuntimeDescriptorListClient
	if len(runtimeClients) > 0 {
		runtimeClient = runtimeClients[0]
	}
	resolver := &PreviewResolver{
		registry:          registry,
		systemClient:      systemClient,
		metaClient:        metaClient,
		runtimeListClient: runtimeClient,
	}
	if systemRuntime, ok := runtimeClient.(*commonClient.SystemServiceClient); ok {
		resolver.formatSystem = systemRuntime
		resolver.runtimeListClientFactory = func(tenantID uint) workflowRuntimeDescriptorListClient {
			return systemRuntime.WithTenantID(tenantID)
		}
	}
	return resolver
}

func (r *PreviewResolver) runtimeDescriptorListClientForTenant(tenantID *uint) workflowRuntimeDescriptorListClient {
	if r == nil {
		return nil
	}
	if r.runtimeListClient == nil || tenantID == nil || *tenantID == 0 || r.runtimeListClientFactory == nil {
		return r.runtimeListClient
	}
	return r.runtimeListClientFactory(*tenantID)
}

// PreviewRequest 新的预览请求（基于 ResourceLocator）
type PreviewResolverRequest struct {
	CheckDatasetRead        func(context.Context) error
	CheckModelInventoryRead func(context.Context, plugin.EngineCatalogPath) error
	RasterMessage           string
	MetaItem                *commonModels.MetaItem // Actual tenant-bound Meta record for this synchronous request only.
	GridSlice               []format.GridSliceSelection
	CheckContainerSliceRead func(context.Context, plugin.EngineCatalogPath) error
	TrajectorySelection     *models.TrajectorySelection
	CheckTrajectoryRead     func() error
	CheckWholeContainerRead func(context.Context, plugin.EngineCatalogPath) error
	parquetDataset          *parquetDatasetAccess
	IcebergPage             func(context.Context, *PreviewRequest) (*models.TablePreview, error)
	CheckNativeTableRead    func(context.Context, plugin.EngineCatalogPath) error
	CheckTableSchema        func([]datatype.FieldInfo) error
	Locator                 *resourcetree.ResourceLocator // 资源定位符
	Engine                  *commonModels.Engine          // 引擎信息
	Metadata                *commonModels.MetaNode        // 可选：Meta 节点数据
	Pagination              *Pagination                   // 分页参数
	TenantID                *uint                         // 租户 ID
	MetaItemID              *uint                         // MetaItem ID，只有数据项预览存在
	ItemName                string                        // MetaItem name，只有数据项预览存在
	ItemFullName            string                        // MetaItem full_name，只有数据项预览存在
	ItemFingerprint         string                        // 标准数据项指纹，GenerateItemFingerprint(engine_id, full_name)
	ItemType                string                        // 数据项类型（如 "table"），来自 MetaItem
	ItemRowCount            *int64                        // 表/集合行数，来自 MetaItem.RowCount
	ItemScannedDepth        string                        // Meta item 当前扫描深度
	PhysicalPath            string                        // 物理路径（来自 meta_item.attributes.storage.physical_path）
	ScopePath               string                        // 范围路径（来自 meta_item.attributes.storage.physical_path）
	ChildName               string                        // 容器内部 child 名称，例如 Excel sheet
	RefPath                 string                        // multi child 内的单个ref 路径，指向容器内原始对象
	NestedChildPath         string                        // 当前 child 是容器时，继续寻址其内部 child 的相对路径
	GraphSample             plugin.GraphSampleFilter      // 图预览样本过滤条件
	DataScope               dataprofile.DataScope         // Manager 剖析内部使用的数据范围；公共预览不接受该参数
	QueryCatalogPath        *plugin.EngineCatalogPath     // Only set from tenant-bound Meta ancestor facts, never caller locator names.
	TablePage               *TablePageRequest
	KeyValueOptions         plugin.KeyValueReadOptions
}

// Pagination 分页参数
type Pagination struct {
	Page     int
	PageSize int
}

// PreviewResult 预览结果（新结构）
type PreviewResult struct {
	PreviewType string      `json:"preview_type"` // "table"/"object"/"node"/"unsupported"/"metadata_only"
	Data        interface{} `json:"data"`         // 预览数据

	// 预览上下文元数据
	Metadata *PreviewMetadata `json:"metadata"`
}

// PreviewMetadata 预览上下文元数据
type PreviewMetadata struct {
	Locator         string                                        `json:"locator"`                    // ResourceLocator URI
	EngineName      string                                        `json:"engine_name"`                // 引擎名称
	ResourceType    string                                        `json:"resource_type"`              // 引擎类型（postgresql/minio）
	MetaScanned     bool                                          `json:"meta_scanned"`               // 是否已被 Meta 扫描
	ScannedDepth    string                                        `json:"scanned_depth,omitempty"`    // Meta 扫描深度
	ItemID          *uint                                         `json:"item_id,omitempty"`          // MetaItem ID
	FullName        string                                        `json:"full_name,omitempty"`        // MetaItem full_name
	ItemFingerprint string                                        `json:"item_fingerprint,omitempty"` // 标准数据项指纹
	EngineType      string                                        `json:"engine_type,omitempty"`      // Source Engine 类型
	SchemaCoverage  string                                        `json:"schema_coverage,omitempty"`  // complete/sampled/unknown
	QueryReferences map[string]commonquery.ResourceQueryReference `json:"query_references,omitempty"` // Owner确认的原始名称分段
	ItemCount       *int64                                        `json:"item_count"`                 // 项目数（来自 Meta）
	SizeBytes       *int64                                        `json:"size_bytes"`                 // 大小（来自 Meta）
}

// ResourceFacts 是供生成类 Tool 消费的受限资源事实，不包含原始数据行。
type ResourceFacts struct {
	Locator          string                                        `json:"locator"`
	EngineID         uint                                          `json:"engine_id"`
	EngineName       string                                        `json:"engine_name"`
	SourceEngineType string                                        `json:"source_engine_type"`
	ItemID           uint                                          `json:"item_id"`
	ItemType         string                                        `json:"item_type"`
	DataType         string                                        `json:"data_type"`
	FullName         string                                        `json:"full_name"`
	ItemFingerprint  string                                        `json:"item_fingerprint"`
	ScannedDepth     string                                        `json:"scanned_depth"`
	SchemaCoverage   string                                        `json:"schema_coverage"`
	QueryReferences  map[string]commonquery.ResourceQueryReference `json:"query_references"`
	Fields           []datatype.FieldInfo                          `json:"fields,omitempty"`
	GeometryColumn   string                                        `json:"geometry_column,omitempty"`
	GeometryType     string                                        `json:"geometry_type,omitempty"`
	CRS              string                                        `json:"crs,omitempty"`
}

// Preview 执行预览。预览必须基于已经由 Meta 扫描入库的节点或 item。
func (r *PreviewResolver) Preview(ctx context.Context, req *PreviewResolverRequest) (*PreviewResult, error) {
	return r.PreviewWithQueryExecutor(ctx, req, nil)
}

// PreviewWithQueryExecutor binds request-scoped authorization without storing
// credentials on the shared resolver. PostgreSQL has no unchecked fallback.
func (r *PreviewResolver) PreviewWithQueryExecutor(ctx context.Context, req *PreviewResolverRequest, execute PreparedPreviewExecutor) (*PreviewResult, error) {
	// 1. 验证参数
	if req.Locator == nil {
		return nil, fmt.Errorf("locator is required")
	}
	if req.Engine == nil {
		return nil, fmt.Errorf("engine is required")
	}

	if req.Metadata == nil {
		return nil, ErrPreviewRequiresScannedMeta
	}

	// 3. 转换为Provider 执行请求
	providerReq, err := r.buildProviderRequest(req)
	if err != nil {
		return nil, err
	}
	if (providerReq.EnginePlugin.Type() == "mongodb" && req.ItemType == plugin.EngineCatalogTermCollection) || providerReq.EnginePlugin.Type() == "redis" || providerReq.EnginePlugin.Type() == "kafka" {
		// The locator selects the cursor, while Meta selects the protection
		// rules. Both must refer to the same collection, keyspace or topic.
		item := req.MetaItem
		provider, ok := providerReq.EnginePlugin.(plugin.EngineCatalogModelProvider)
		if !ok {
			return nil, ErrPreviewRequiresScannedMeta
		}
		identity, err := resourcetree.DataItemIdentityFromCatalogPath(provider.EngineCatalogModel(), providerReq.ProviderPath)
		if err != nil || item == nil || item.ID == 0 || req.TenantID == nil || *req.TenantID == 0 ||
			item.TenantID != *req.TenantID || item.EngineID != req.Engine.ID || item.EngineID != identity.EngineID ||
			item.ItemType != identity.ItemType || item.Name != providerReq.Table || item.FullName != identity.FullName ||
			item.Fingerprint != identity.Fingerprint || req.ItemFingerprint != identity.Fingerprint {
			return nil, ErrPreviewRequiresScannedMeta
		}
		req.CheckDatasetRead = providerReq.checkNativeItemRead
	}
	providerReq.executePrepared = execute
	if execute != nil && plugin.SupportsSharedSQLPoolPolicy(providerReq.EnginePlugin) {
		// Leave time to return a classified failure before the browser deadline.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 55*time.Second)
		defer cancel()
	}
	if err := checkWholeContainerRead(ctx, req, providerReq); err != nil {
		return nil, err
	}
	if req.IsMinIOParquetDataset() {
		if err := req.CheckParquetDatasetRead(ctx); err != nil {
			return nil, err
		}
		providerReq.parquetDatasetRoot = &req.parquetDataset.root
	}

	if formatNameFromMetaAttributes(providerReq.Attributes) == "gim" {
		return r.previewGIM(ctx, req, providerReq)
	}
	if req.GridSlice != nil {
		return r.previewContainerSlice(ctx, req, providerReq)
	}

	// 4. 按 Meta 标准属性确定性选择预览插件
	if err := validateTrajectoryTarget(providerReq); err != nil {
		return nil, err
	}
	provider, err := r.resolveProviderByMeta(req, providerReq)
	if err != nil {
		logger.L().Warn("未找到合适的预览插件", "locator", req.Locator.ToURI(), "error", err)
		return &PreviewResult{
			PreviewType: "unsupported",
			Data:        nil,
			Metadata:    r.buildMetadata(req),
		}, nil
	}
	externalTable := externalObjectTable(req.Engine.EngineType, req.ItemType, req.MetadataAttributes())
	if externalTable {
		if req.ChildName != "" || req.RefPath != "" || req.NestedChildPath != "" || req.TrajectorySelection != nil {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, errors.New("external table has no child or alternate selection"))
		}
		providerReq.externalTable = func(ctx context.Context) (*external.TableClient, format.ExternalTableRelease, error) {
			return external.OpenTenantTable(ctx, r.formatSystem, *req.TenantID, format.FormatType(formatNameFromMetaAttributes(providerReq.Attributes)))
		}
	} else if refProvider := r.resolveRefPreviewProvider(req, providerReq); refProvider != nil {
		provider = refProvider
	}
	if !externalTable && (provider.Name() == "builtin:scope-table" || provider.Name() == "builtin:file-table") {
		if err := r.bindRuntimeScopeTableReader(ctx, req, providerReq); err != nil {
			return nil, err
		}
	}

	logger.L().Info("选择预览插件", "provider", provider.Name(), "locator", req.Locator.ToURI(), "item_type", req.ItemType)

	// 5. 执行预览
	tablePreview, err := provider.Preview(ctx, providerReq)
	if err != nil {
		return nil, fmt.Errorf("preview failed: %w", err)
	}

	// 6. 补充 item_meta（来自 meta）
	r.attachItemMeta(tablePreview, req)

	// 7. 组装新的 PreviewResult
	result := r.buildPreviewResult(tablePreview, req)

	return result, nil
}

func (r *PreviewResolver) resolveRefPreviewProvider(req *PreviewResolverRequest, providerReq *PreviewRequest) PreviewProvider {
	if r == nil || r.registry == nil || req == nil || providerReq == nil {
		return nil
	}
	if strings.TrimSpace(req.ChildName) != "" || strings.TrimSpace(req.RefPath) == "" {
		return nil
	}
	if !isContentFileItemType(providerReq.ItemType) {
		return nil
	}
	if provider, err := r.registry.GetByName("builtin:ref-file"); err == nil {
		return provider
	}
	return nil
}

// PreviewFromURI 从 URI 执行预览（便捷方法）
func (r *PreviewResolver) PreviewFromURI(ctx context.Context, locatorURI string, page, pageSize int, childName string, tenantID *uint) (*PreviewResult, error) {
	return r.PreviewFromURIWithSelection(ctx, locatorURI, page, pageSize, childName, "", "", plugin.GraphSampleFilter{}, tenantID)
}

// ResourceFactsFromURI 只解析 Engine 与 Meta 扫描事实，不调用 PreviewProvider 读取数据行。
func (r *PreviewResolver) ResourceFactsFromURI(ctx context.Context, locatorURI string, tenantID *uint) (*ResourceFacts, error) {
	req, err := r.ResolveRequestFromURIWithSelection(ctx, locatorURI, 1, 1, "", "", "", plugin.GraphSampleFilter{}, tenantID)
	if err != nil {
		return nil, err
	}
	if req.MetaItemID == nil || *req.MetaItemID == 0 {
		return nil, ErrPreviewRequiresScannedMeta
	}
	if r.metaClient == nil {
		return nil, ErrPreviewRequiresScannedMeta
	}
	ancestors, err := r.metaClient.WithTenantID(*tenantID).GetItemAncestors(ctx, *req.MetaItemID)
	if err != nil {
		return nil, previewMetadataLookupError(err)
	}
	path, err := queryCatalogPathFromMeta(req, ancestors)
	if err != nil {
		return nil, err
	}
	req.QueryCatalogPath = &path
	return r.buildResourceFacts(req)
}

func (r *PreviewResolver) buildResourceFacts(req *PreviewResolverRequest) (*ResourceFacts, error) {
	if req == nil || req.Locator == nil || req.Engine == nil || req.MetaItemID == nil || *req.MetaItemID == 0 {
		return nil, ErrPreviewRequiresScannedMeta
	}
	dataType := itemDataTypeFromMetaAttributes(req.MetadataAttributes())
	if dataType == "" {
		return nil, ErrPreviewRequiresScannedMeta
	}
	metadata := r.buildMetadata(req)
	queryReferences := metadata.QueryReferences
	if queryReferences == nil {
		queryReferences = map[string]commonquery.ResourceQueryReference{}
	}
	facts := &ResourceFacts{
		Locator:          req.Locator.ToURI(),
		EngineID:         req.Engine.ID,
		EngineName:       req.Engine.Name,
		SourceEngineType: metadata.EngineType,
		ItemID:           *req.MetaItemID,
		ItemType:         req.ItemType,
		DataType:         dataType,
		FullName:         metadata.FullName,
		ItemFingerprint:  metadata.ItemFingerprint,
		ScannedDepth:     metadata.ScannedDepth,
		SchemaCoverage:   metadata.SchemaCoverage,
		QueryReferences:  queryReferences,
	}
	if tableInfo := tableInfoFromMetaAttributes(req.MetadataAttributes(), req.ItemName); tableInfo != nil {
		fields := tableInfo.Fields
		if len(fields) > 200 {
			fields = fields[:200]
		}
		facts.Fields = append([]datatype.FieldInfo(nil), fields...)
	}
	if spatialInfo := spatialInfoFromMetaAttributes(req.MetadataAttributes()); spatialInfo != nil {
		facts.GeometryColumn = spatialInfo.PrimaryGeometryColumn
		facts.CRS = spatialInfo.CRSRef
		for _, column := range spatialInfo.GeometryColumns {
			if column.Name == facts.GeometryColumn {
				facts.GeometryType = column.GeometryType
				if facts.CRS == "" {
					facts.CRS = column.CRSRef
				}
				break
			}
		}
	}
	return facts, nil
}

func (r *PreviewResolver) PreviewFromURIWithSelection(ctx context.Context, locatorURI string, page, pageSize int, childName, refPath, nestedChildPath string, graphSample plugin.GraphSampleFilter, tenantID *uint) (*PreviewResult, error) {
	req, err := r.ResolveRequestFromURIWithSelection(ctx, locatorURI, page, pageSize, childName, refPath, nestedChildPath, graphSample, tenantID)
	if err != nil {
		return nil, err
	}
	return r.Preview(ctx, req)
}

func (r *PreviewResolver) ResolveRequestFromURIWithSelection(ctx context.Context, locatorURI string, page, pageSize int, childName, refPath, nestedChildPath string, graphSample plugin.GraphSampleFilter, tenantID *uint) (*PreviewResolverRequest, error) {
	// 1. 解析 Locator
	loc, err := resourcetree.ParseURI(locatorURI)
	if err != nil {
		return nil, fmt.Errorf("invalid locator: %w", err)
	}

	// 2. 通过 SystemClient 获取引擎信息
	if r.systemClient == nil {
		return nil, fmt.Errorf("system client not available")
	}

	if tenantID == nil || *tenantID == 0 {
		return nil, ErrEngineAccessDenied
	}
	engine, err := r.systemClient.GetEngineForTenant(ctx, *tenantID, loc.EngineID)
	if err != nil {
		if status, ok := commonClient.SystemAPIStatusCode(err); ok && status == http.StatusConflict {
			return nil, ErrEngineLifecycleConflict
		}
		return nil, fmt.Errorf("failed to get engine: %w", err)
	}

	// 验证租户权限
	if tenantID != nil && engine.TenantID != nil && *engine.TenantID != *tenantID {
		return nil, ErrEngineAccessDenied
	}
	if err := engineaccess.EnsureAvailable(engine); err != nil {
		return nil, err
	}

	// 3. 尝试从 Meta 获取元数据。
	// ResourceLocator 中的真实 node_id / item_id 是最可靠的身份来源；路径型 locator 的 type 只作为路由提示。
	var metaNode *commonModels.MetaNode
	var metaItem *commonModels.MetaItem
	identityResolved := false
	metaClient := r.metaClient
	if metaClient != nil && tenantID != nil {
		metaClient = metaClient.WithTenantID(*tenantID)
	}
	if metaClient != nil {

		if loc.ItemID != nil && *loc.ItemID > 0 {
			itemID := *loc.ItemID
			item, err := metaClient.GetItemByID(ctx, itemID)
			if err == nil && item != nil {
				if item.ID != itemID {
					return nil, ErrPreviewRequiresScannedMeta
				}
				metaItem = item
				identityResolved = true
				logger.L().Debug("从 Meta 通过 item_id 获取到 MetaItem",
					"item_id", itemID,
					"item_type", item.ItemType)
			} else {
				logger.L().Debug("未从 Meta 通过 item_id 获取到 MetaItem",
					"item_id", itemID,
					"error", err)
				return nil, previewMetadataLookupError(err)
			}
		} else if loc.NodeID != nil && *loc.NodeID > 0 {
			nodeID := *loc.NodeID
			node, err := metaClient.GetNodeByID(ctx, nodeID)
			if err == nil && node != nil {
				metaNode = node
				identityResolved = true
				logger.L().Debug("从 Meta 通过 node_id 获取到节点元数据",
					"node_id", nodeID,
					"node_type", node.NodeType,
					"total_size_bytes", node.TotalSizeBytes)
			} else {
				logger.L().Debug("未从 Meta 通过 node_id 获取到节点元数据",
					"node_id", nodeID,
					"error", err)
				return nil, previewMetadataLookupError(err)
			}
		}
	}

	if metaClient != nil {
		if !identityResolved && len(loc.Path) > 0 {
			catalogPath := strings.Join(loc.Path, "/")
			if engine.EngineType == "iceberg_rest" {
				catalogPath, err = loc.FullNameForEngine(engine.EngineType)
				if err != nil {
					return nil, ErrPreviewRequiresScannedMeta
				}
			}
			if isPreviewItemLocator(loc) {
				item, err := metaClient.GetItemByCatalogPath(ctx, loc.EngineID, catalogPath)
				if err == nil && item != nil {
					metaItem = item
					logger.L().Debug("从 Meta 获取到数据项元数据",
						"catalog_path", catalogPath,
						"size_bytes", item.SizeBytes)
				} else {
					logger.L().Debug("未从 Meta 获取到数据项元数据",
						"catalog_path", catalogPath,
						"error", err)
					return nil, previewMetadataLookupError(err)
				}
			} else {
				// Bucket 或 Prefix 路径
				node, err := metaClient.GetNodeByCatalogPath(ctx, loc.EngineID, catalogPath)
				if err == nil && node != nil {
					metaNode = node
					logger.L().Debug("从 Meta 获取到节点元数据",
						"catalog_path", catalogPath,
						"total_size_bytes", node.TotalSizeBytes)
				} else {
					return nil, previewMetadataLookupError(err)
				}
			}
		}
	}

	if metaNode == nil && metaItem == nil {
		return nil, ErrPreviewRequiresScannedMeta
	}
	if metaNode != nil && engine.EngineType == "minio" &&
		(metaNode.TenantID != *tenantID || metaNode.EngineID != engine.ID || metaNode.FullName != strings.Join(loc.Path, "/")) {
		return nil, ErrPreviewRequiresScannedMeta
	}

	if metaItem != nil && engine.EngineType == "iceberg_rest" {
		facts, err := metaClient.GetItemAncestors(ctx, metaItem.ID)
		if err != nil {
			return nil, previewMetadataLookupError(err)
		}
		path, err := resourcetree.CatalogPathFromMetaItem(plugin.IcebergCatalogModel(), engine.ID, *tenantID, metaItem.ID, facts)
		if err != nil {
			return nil, ErrPreviewRequiresScannedMeta
		}
		identity, err := resourcetree.DataItemIdentityFromCatalogPath(plugin.IcebergCatalogModel(), path)
		if err != nil || identity.FullName != facts.Item.FullName || identity.FullName != metaItem.FullName {
			return nil, ErrPreviewRequiresScannedMeta
		}
		names := make([]string, 0, len(path.Segments)-1)
		for _, segment := range path.Segments[1:] {
			names = append(names, segment.Name)
		}
		if len(loc.Path) > 0 && !slices.Equal(names, loc.Path) {
			return nil, ErrPreviewRequiresScannedMeta
		}
		loc.Path = names
		metaItem = &facts.Item
	}
	// Git retains the scanned ref kind and segment boundaries. Other filesystems use FullName.
	if engine.EngineType == "git" {
		if tenantID == nil || engine.ID != loc.EngineID {
			return nil, ErrPreviewRequiresScannedMeta
		}
		path, ok := engineaccess.GitFileTarget(loc, metaItem, *tenantID)
		if !ok {
			return nil, ErrPreviewRequiresScannedMeta
		}
		loc, err = resourcetree.LocatorFromCatalogPath(*path, resourcetree.TypeFile, nil, &metaItem.ID)
		if err != nil {
			return nil, ErrPreviewRequiresScannedMeta
		}
	} else if metaItem != nil && isFileSystemType(engine.EngineType) && metaItem.FullName != "" {
		parts := strings.Split(strings.Trim(metaItem.FullName, "/"), "/")
		if len(parts) > 0 {
			loc.Path = parts
		}
	}
	if metaItem != nil {
		itemID := metaItem.ID
		loc.ItemID = &itemID
		if strings.TrimSpace(metaItem.ItemType) != "" {
			loc.Type = resourcetree.ResourceType(metaItem.ItemType)
		}
	}

	// 4. 构建请求
	req := &PreviewResolverRequest{
		Locator: loc,
		Engine:  engine,
		Pagination: &Pagination{
			Page:     page,
			PageSize: pageSize,
		},
		TenantID:        tenantID,
		ChildName:       childName,
		RefPath:         strings.Trim(refPath, "/"),
		NestedChildPath: strings.Trim(nestedChildPath, "/"),
		GraphSample:     graphSample.Clone(),
	}

	locatorType := strings.ToLower(strings.TrimSpace(string(loc.Type)))
	if isPreviewItemType(locatorType) {
		req.ItemType = locatorType
	}

	// 设置元数据（如果有）
	if metaNode != nil {
		req.Metadata = metaNode
		// 从 MetaNode 的 NodeType 推断 ItemType
		if metaNode.NodeType != "" && metaNode.NodeType != "directory" && metaNode.NodeType != "bucket" && metaNode.NodeType != "dir" && metaNode.NodeType != "root" {
			req.ItemType = metaNode.NodeType
		}
	} else if metaItem != nil {
		itemID := metaItem.ID
		// 将 MetaItem 转换为 MetaNode 格式
		sizeBytes := int64(0)
		if metaItem.SizeBytes != nil {
			sizeBytes = *metaItem.SizeBytes
		}
		attrs := cloneMetaAttributes(metaItem.Attributes)
		req.MetaItem = metaItem
		req.MetaItemID = &itemID
		req.ItemName = metaItem.Name
		req.ItemFullName = metaItem.FullName
		req.ItemFingerprint = commonModels.GenerateItemFingerprint(metaItem.EngineID, metaItem.FullName)
		req.ItemRowCount = metaItem.RowCount
		req.ItemScannedDepth = metaItem.ScannedDepth
		req.Metadata = &commonModels.MetaNode{
			ID:             metaItem.ID,
			TenantID:       metaItem.TenantID,
			EngineID:       metaItem.EngineID,
			Path:           metaItem.FullName,
			FullName:       metaItem.FullName,
			ScannedDepth:   metaItem.ScannedDepth,
			ItemCount:      1,
			TotalSizeBytes: sizeBytes,
			LastScanAt:     metaItem.ScannedAt,
			Attributes:     attrs,
		}
		req.ItemType = metaItem.ItemType
		req.PhysicalPath, req.ScopePath = previewResourcePaths(attrs)
		if req.requiresMinIOObjectCheck() {
			// The authorization target and the bytes opened by the provider must
			// refer to the same persisted object, even when item_id resolved it.
			parts := strings.Split(metaItem.FullName, "/")
			bucket := plugin.GetString(plugin.ConnectionInfo(engine.ConnectionInfo), "bucket")
			if len(parts) < 2 || metaItem.TenantID != *tenantID || metaItem.EngineID != engine.ID ||
				metaItem.Fingerprint != req.ItemFingerprint || req.PhysicalPath != metaItem.FullName ||
				(len(loc.Path) > 0 && !slices.Equal(loc.Path, parts)) || (bucket != "" && bucket != parts[0]) ||
				req.ChildName != "" || req.RefPath != "" || req.NestedChildPath != "" {
				return nil, ErrPreviewRequiresScannedMeta
			}
			loc.Path = parts
		}
	}

	return req, nil
}

func cloneMetaAttributes(attrs map[string]interface{}) map[string]interface{} {
	if len(attrs) == 0 {
		return map[string]interface{}{}
	}
	cloned := make(map[string]interface{}, len(attrs))
	for k, v := range attrs {
		cloned[k] = v
	}
	return cloned
}

func previewResourcePaths(attrs map[string]interface{}) (physicalPath string, scopePath string) {
	physPath := physicalPathFromMetaAttributes(attrs)
	if physPath == "" {
		return "", ""
	}
	switch itemLayoutFromMetaAttributes(attrs) {
	case "single":
		return physPath, ""
	case "whole":
		return "", physPath
	default:
		return "", ""
	}
}

func isPreviewItemLocator(loc *resourcetree.ResourceLocator) bool {
	if loc == nil {
		return false
	}
	return isPreviewItemType(strings.ToLower(strings.TrimSpace(string(loc.Type))))
}

func isEngineCatalogContentEngine(engineType string) bool {
	return IsContentCatalogEngine(engineType)
}

func isContentFileItemType(itemType string) bool {
	switch strings.ToLower(strings.TrimSpace(itemType)) {
	case "object", "file":
		return true
	default:
		return false
	}
}

func isPreviewItemType(itemType string) bool {
	switch itemType {
	case "table", "view", "materialized_view", "collection", "index", "graph", "topic", "keyspace", "object", "file":
		return true
	default:
		return false
	}
}

// DetectPreviewType 检测预览类型
func (r *PreviewResolver) DetectPreviewType(loc *resourcetree.ResourceLocator, engine *commonModels.Engine) string {
	req := &PreviewResolverRequest{
		Locator: loc,
		Engine:  engine,
	}
	if loc != nil {
		req.ItemType = strings.ToLower(strings.TrimSpace(string(loc.Type)))
	}
	providerReq, err := r.buildProviderRequest(req)
	if err != nil {
		return "unsupported"
	}

	provider, err := r.resolveProviderByMeta(req, providerReq)
	if err != nil {
		return "unsupported"
	}

	return provider.Name()
}

// 内部辅助方法

// buildProviderRequest 根据 Resolver 请求构造 PreviewProvider 执行请求
func (r *PreviewResolver) buildProviderRequest(req *PreviewResolverRequest) (*PreviewRequest, error) {
	schema := ""
	table := ""
	providerPath := plugin.EngineCatalogPath{}

	// 对于对象存储类型，schema 是根名称，table 是完整的子路径
	// 对于文件系统类型，根目录下文件需要映射为 schema="" + table="文件名"，避免被识别为目录
	// 对于关系型数据库，schema 是第一个组件，table 是第二个组件
	if isObjectStorageType(req.Engine.EngineType) {
		// 对象存储: path = [bucket, ...subPath]
		if len(req.Locator.Path) >= 1 {
			schema = req.Locator.Path[0]
			if len(req.Locator.Path) > 1 {
				table = strings.Join(req.Locator.Path[1:], "/")
			}
		}
	} else if isFileSystemType(req.Engine.EngineType) {
		// 文件系统:
		// 1) 目录节点: path=[rootName,...subPath] -> schema=rootName, table=subPath
		// 2) 根目录下文件: path=[fileName] -> schema="", table=fileName
		nodeType := strings.ToLower(string(req.Locator.Type))
		if len(req.Locator.Path) == 1 && (nodeType == "file" || nodeType == "object") {
			table = req.Locator.Path[0]
		} else if len(req.Locator.Path) >= 1 {
			schema = req.Locator.Path[0]
			if len(req.Locator.Path) > 1 {
				table = strings.Join(req.Locator.Path[1:], "/")
			}
		}
	} else {
		// 关系型数据库/NoSQL: path = [schema/database, table/collection]
		if len(req.Locator.Path) >= 2 {
			schema = req.Locator.Path[0]
			table = req.Locator.Path[1]
		} else if len(req.Locator.Path) == 1 {
			schema = req.Locator.Path[0]
		}
	}

	page := 1
	pageSize := 20
	if req.Pagination != nil {
		page = req.Pagination.Page
		pageSize = req.Pagination.PageSize
	}

	// Opening a dataset with the SDX SDK can perform source DDL. Keep
	// private geometry out of the native PostgreSQL preview path as well.
	if instanceprovider.IsSuperMapSDXPostgreSQLTable(req.Engine, schema, table) {
		return nil, ErrPreviewSDXDatasetUnsupported
	}
	plug, err := plugin.Get(req.Engine.EngineType)
	if err != nil {
		return nil, err
	}
	modelProvider, ok := plug.(plugin.EngineCatalogModelProvider)
	if !ok {
		return nil, fmt.Errorf("engine %s does not implement EngineCatalogModelProvider", req.Engine.EngineType)
	}
	levels := modelProvider.EngineCatalogModel().Levels
	if len(levels) == 1 && levels[0].Role == plugin.EngineCatalogRoleLeaf && len(req.Locator.Path) == 1 {
		schema, table = "", req.Locator.Path[0]
	}
	providerPath, err = resourcetree.EngineCatalogPathFromLocator(modelProvider.EngineCatalogModel(), req.Locator)
	if err != nil {
		return nil, fmt.Errorf("failed to build provider catalog path: %w", err)
	}

	// 转换 commonModels.Engine 为 models.Engine
	managerEngine := &models.Engine{
		ID:             req.Engine.ID,
		Name:           req.Engine.Name,
		EngineType:     req.Engine.EngineType,
		Version:        req.Engine.Version,
		ConnectionInfo: models.ConnectionInfo(req.Engine.ConnectionInfo),
		Description:    req.Engine.Description,
		LifecycleState: req.Engine.LifecycleState,
		TenantID:       req.Engine.TenantID,
		CreatedBy:      req.Engine.CreatedBy,
		CreatedAt:      req.Engine.CreatedAt,
		UpdatedAt:      req.Engine.UpdatedAt,
	}

	return &PreviewRequest{
		Locator:              req.Locator.ToURI(),
		TablePage:            req.TablePage,
		KeyValueOptions:      req.KeyValueOptions,
		TrajectorySelection:  req.TrajectorySelection,
		CheckTrajectoryRead:  req.CheckTrajectoryRead,
		CheckTableSchema:     req.CheckTableSchema,
		CheckNativeTableRead: req.CheckNativeTableRead,
		IcebergPage:          req.IcebergPage,
		Engine:               managerEngine,
		EnginePlugin:         plug,
		Schema:               schema,
		Table:                table,
		Page:                 page,
		PageSize:             pageSize,
		TenantID:             req.TenantID,
		ItemFingerprint:      req.ItemFingerprint,
		ItemType:             req.ItemType,
		ItemRowCount:         req.ItemRowCount,
		ScannedDepth:         req.scannedDepth(),
		NodeType:             string(req.Locator.Type),
		ProviderPath:         providerPath,
		PhysicalPath:         req.PhysicalPath,
		ScopePath:            req.ScopePath,
		ChildName:            req.ChildName,
		RefPath:              req.RefPath,
		NestedChildPath:      req.NestedChildPath,
		GraphSample:          req.GraphSample.Clone(),
		DataScope:            req.DataScope,
		Attributes:           req.MetadataAttributes(),
	}, nil
}

func (req *PreviewResolverRequest) MetadataAttributes() map[string]interface{} {
	if req == nil || req.Metadata == nil || len(req.Metadata.Attributes) == 0 {
		return nil
	}
	return req.Metadata.Attributes
}

// TableFields returns the standard table structure already carried by the
// resolved Meta snapshot. It never refreshes Meta or reads source data.
func (req *PreviewResolverRequest) TableFields() []datatype.FieldInfo {
	if req == nil {
		return nil
	}
	info := tableInfoFromMetaAttributes(req.MetadataAttributes(), req.ItemName)
	if info == nil || len(info.Fields) == 0 {
		return nil
	}
	fields := make([]datatype.FieldInfo, len(info.Fields))
	copy(fields, info.Fields)
	for index := range fields {
		fields[index].Path = append([]string(nil), info.Fields[index].Path...)
	}
	return fields
}

func (r *PreviewResolver) resolveProviderByMeta(req *PreviewResolverRequest, providerReq *PreviewRequest) (PreviewProvider, error) {
	if r == nil || r.registry == nil {
		return nil, ErrNoPreviewProvider
	}
	for _, name := range providerNamesForMeta(req, providerReq) {
		provider, err := r.registry.GetByName(name)
		if err != nil {
			continue
		}
		return provider, nil
	}
	return nil, ErrNoPreviewProvider
}

func providerNamesForMeta(req *PreviewResolverRequest, providerReq *PreviewRequest) []string {
	attrs := req.MetadataAttributes()
	itemType := strings.ToLower(strings.TrimSpace(req.ItemType))
	if itemType == "" && req != nil && req.Metadata != nil {
		itemType = strings.ToLower(strings.TrimSpace(req.Metadata.NodeType))
	}
	dataType := itemDataTypeFromMetaAttributes(attrs)
	formatType := formatTypeFromMetaAttributes(attrs)
	layout := itemLayoutFromMetaAttributes(attrs)

	switch itemType {
	case "keyspace":
		return []string{"builtin:key-value"}
	case "collection", "index":
		return []string{"builtin:document-record-set"}
	case "graph":
		return []string{"builtin:graph"}
	case "topic":
		return []string{"builtin:event-stream-topic"}
	}

	if isNodePreview(req, providerReq) {
		if providerReq != nil {
			if isFileSystemType(providerReq.Engine.EngineType) {
				return []string{"builtin:file-catalog"}
			}
			if isObjectStorageType(providerReq.Engine.EngineType) {
				return []string{"builtin:object-catalog"}
			}
		}
		return []string{"builtin:schema-node"}
	}

	switch dataType {
	case "table":
		if commonJSON.String(attrs, "item.format_plugin", "id") != "" {
			if req.Engine != nil && externalObjectTable(req.Engine.EngineType, itemType, attrs) {
				return []string{"builtin:file-table"}
			}
			// A runtime-backed external format is still a file table from the
			// previewer's perspective. The binding below resolves the approved
			// release and opens the source through the source engine.
			if providerReq != nil && (itemType == "file" || (itemType == "object" && providerReq.Engine != nil && isFileSystemType(providerReq.Engine.EngineType))) &&
				itemLayoutFromMetaAttributes(attrs) == format.LayoutSingle &&
				formatType != format.FormatUnknown {
				return []string{"builtin:file-table"}
			}
			return nil
		}
		if layout == "whole" && hasScopeTablePreviewProvider(formatType) {
			return []string{"builtin:scope-table"}
		}
		if providerReq != nil && isFileTableFormat(formatType, attrs) && isContentFileItemType(itemType) {
			// RustFS admits synchronous reads of the primary object only.
			if req.Engine != nil && req.Engine.EngineType == "rustfs" && itemType == "object" {
				if _, err := format.GetRuntimeTableProviderFactory(formatType); err == nil {
					return []string{"builtin:object-catalog"}
				}
			}
			return []string{"builtin:file-table"}
		}
		if providerReq != nil && itemType == "file" {
			return []string{"builtin:file-catalog"}
		}
		return []string{"builtin:database-table"}
	case "graph":
		return []string{"builtin:graph"}
	case "container":
		if providerReq != nil && strings.TrimSpace(providerReq.ChildName) != "" && isContentFileItemType(itemType) {
			// Some physical single-file containers (for example PGeo .mdb)
			// expose table children through the runtime scope-table capability.
			// Layout describes the physical resource, not whether a selected
			// child can be read as a scope table, so it must not gate this route.
			if hasScopeTablePreviewProvider(formatType) {
				return []string{"builtin:scope-table"}
			}
			return []string{"builtin:container-child"}
		}
		if providerReq != nil && itemType == "file" {
			return []string{"builtin:file-catalog"}
		}
		return []string{"builtin:object-catalog"}
	case "media", "document":
		if providerReq != nil && itemType == "file" {
			return []string{"builtin:file-catalog"}
		}
		return []string{"builtin:object-catalog"}
	}

	switch itemType {
	case "table", "view", "materialized_view":
		return []string{"builtin:database-table"}
	case "object":
		return []string{"builtin:object-catalog"}
	case "file":
		return []string{"builtin:file-catalog"}
	}

	return nil
}

func isNodePreview(req *PreviewResolverRequest, providerReq *PreviewRequest) bool {
	if providerReq != nil && providerReq.Table == "" {
		return true
	}
	if req == nil || req.Metadata == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(req.Metadata.NodeType)) {
	case "root", "bucket", "prefix", "schema", "database", "dir", "directory":
		return true
	default:
		return false
	}
}

func isFileTableFormat(formatType format.FormatType, attrs map[string]interface{}) bool {
	if formatType == "" || formatType == format.FormatUnknown {
		return false
	}
	if _, err := format.GetRuntimeTableProviderFactory(formatType); err == nil {
		return itemLayoutFromMetaAttributes(attrs) == format.LayoutSingle
	}
	if _, err := format.GetTableSampleReader(formatType); err == nil {
		if _, infoErr := format.GetTableInfoProvider(formatType); infoErr == nil {
			return true
		}
		return tableInfoFromMetaAttributes(attrs, "table") != nil
	}
	if _, err := format.GetMultiTableSampleReader(formatType); err == nil {
		_, infoErr := format.GetMultiTableInfoProvider(formatType)
		return infoErr == nil
	}
	return false
}

func hasScopeTablePreviewProvider(formatType format.FormatType) bool {
	if formatType == "" || formatType == format.FormatUnknown {
		return false
	}
	if _, err := format.GetScopeTableSampleReader(formatType); err == nil {
		return true
	}
	_, err := format.GetRuntimeScopeTableReaderFactory(formatType)
	return err == nil
}

func (r *PreviewResolver) bindRuntimeScopeTableReader(ctx context.Context, req *PreviewResolverRequest, providerReq *PreviewRequest) error {
	if req == nil || providerReq == nil || providerReq.ScopeTableReaderProvider != nil || providerReq.RuntimeTableProvider != nil {
		return nil
	}
	formatType := resolveScopeTableFormat(providerReq)
	// MinIO external tables use the dedicated staged-object path below. It
	// validates the persisted content hash while staging and must not be
	// replaced by the generic file-source binding.
	if req != nil && req.Engine != nil && externalObjectTable(req.Engine.EngineType, req.ItemType, req.MetadataAttributes()) {
		return nil
	}
	if pluginID := commonJSON.String(providerReq.Attributes, "item.format_plugin", "id"); pluginID != "" {
		return r.bindExternalTableProvider(ctx, req, providerReq, formatType, pluginID)
	}
	factory, scopeErr := format.GetRuntimeScopeTableReaderFactory(formatType)
	singleFactory, singleErr := format.GetRuntimeTableProviderFactory(formatType)
	if scopeErr != nil && singleErr != nil {
		return nil
	}
	var required []string
	if singleErr == nil {
		if itemLayoutFromMetaAttributes(providerReq.Attributes) != format.LayoutSingle {
			return fmt.Errorf("runtime single-file table requires single layout")
		}
		required = singleFactory.RequiredTableReadOperators()
	} else {
		required = factory.RequiredScopeTableReadOperators()
	}
	if req.TenantID == nil || *req.TenantID == 0 {
		return ErrEngineAccessDenied
	}
	client := r.runtimeDescriptorListClientForTenant(req.TenantID)
	if client == nil {
		return fmt.Errorf("System runtime descriptor client is required to preview %s", formatType)
	}
	descriptors, err := client.ListEngineRuntimeDescriptors(ctx)
	if err != nil {
		return fmt.Errorf("list workflow runtime descriptors for %s preview: %w", formatType, err)
	}
	source, err := workflowaccess.ResolveSource(workflowaccess.ResourceSpec{
		Engine: req.Engine, Locator: req.Locator, Kind: runtimeScopeTableSourceKind(providerReq.Attributes), Format: string(formatType),
	})
	if err != nil {
		return fmt.Errorf("resolve %s preview source access: %w", formatType, err)
	}
	plan, err := workflowaccess.NewSourcePlan(source)
	if err != nil {
		return err
	}
	sort.SliceStable(descriptors, func(left, right int) bool {
		if descriptors[left].IsBuiltin != descriptors[right].IsBuiltin {
			return !descriptors[left].IsBuiltin
		}
		return descriptors[left].ID < descriptors[right].ID
	})
	failures := make([]string, 0)
	for index := range descriptors {
		runtimeEngine := descriptors[index].AsEngine()
		if runtimeEngine == nil || runtimeEngine.LifecycleState != commonModels.EngineLifecycleActive {
			continue
		}
		if err := dbbridge.RequireDirectWorkflowOperators(ctx, runtimeEngine, required...); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", runtimeEngine.Name, err))
			continue
		}
		runtimeProvider, err := dbbridge.WorkflowRuntimeProviderForEngine(runtimeEngine)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", runtimeEngine.Name, err))
			continue
		}
		if singleErr == nil {
			bound, err := singleFactory.BindTableProvider(runtimeProvider, plugin.ConnectionInfo(runtimeEngine.ConnectionInfo), plan)
			if err != nil {
				failures = append(failures, fmt.Sprintf("%s: %v", runtimeEngine.Name, err))
				continue
			}
			providerReq.RuntimeTableProvider = bound
		} else {
			bound, err := factory.BindScopeTableReader(runtimeProvider, plugin.ConnectionInfo(runtimeEngine.ConnectionInfo), plan)
			if err != nil {
				failures = append(failures, fmt.Sprintf("%s: %v", runtimeEngine.Name, err))
				continue
			}
			providerReq.ScopeTableReaderProvider = bound
		}
		return nil
	}
	message := fmt.Sprintf("no active workflow runtime provides %s preview operators %s", formatType, strings.Join(required, ", "))
	if len(failures) > 0 {
		message += "; discovery failures: " + strings.Join(failures, "; ")
	}
	return fmt.Errorf("%s", message)
}

func (r *PreviewResolver) bindExternalTableProvider(ctx context.Context, req *PreviewResolverRequest, providerReq *PreviewRequest, formatType format.FormatType, pluginID string) error {
	if req == nil || req.TenantID == nil || *req.TenantID == 0 {
		return ErrEngineAccessDenied
	}
	if providerReq == nil || providerReq.Engine == nil || providerReq.EnginePlugin == nil || providerReq.ItemType == "" ||
		itemLayoutFromMetaAttributes(providerReq.Attributes) != format.LayoutSingle || formatType == format.FormatUnknown {
		return fmt.Errorf("external format %s requires a single-file table source", formatType)
	}
	pluginVersion := commonJSON.String(providerReq.Attributes, "item.format_plugin", "version")
	if pluginVersion == "" {
		return fmt.Errorf("external format plugin %q is missing release version", pluginID)
	}
	version := runtimeTableSourceVersion(providerReq.Attributes, formatType)
	if version == "" {
		return fmt.Errorf("external format source %q requires scanned source version", formatType)
	}
	contentReader, ok := providerReq.EnginePlugin.(plugin.ContentReadableProvider)
	if !ok {
		return fmt.Errorf("external format source %q requires a content reader", formatType)
	}
	if r.formatSystem == nil {
		return fmt.Errorf("system client is required to resolve external format %q", formatType)
	}
	client, release, err := external.OpenTenantTable(ctx, r.formatSystem, *req.TenantID, formatType)
	if err != nil {
		return fmt.Errorf("resolve external format %q: %w", formatType, err)
	}
	if release.Descriptor.ID != pluginID || release.Descriptor.Version != pluginVersion || release.Descriptor.Format != formatType {
		return fmt.Errorf("external format release does not match scanned source plugin %q@%s", pluginID, pluginVersion)
	}
	bound, err := external.NewTableProvider(client, formatType, *req.TenantID, providerReq.Locator, version, func(openCtx context.Context) (io.ReadCloser, error) {
		if providerReq.CheckNativeTableRead != nil {
			if err := providerReq.CheckNativeTableRead(openCtx, providerReq.ProviderPath); err != nil {
				return nil, err
			}
		}
		return contentReader.OpenContent(openCtx, plugin.ConnectionInfo(providerReq.Engine.ConnectionInfo), providerReq.ProviderPath, plugin.ReadOptions{})
	})
	if err != nil {
		return fmt.Errorf("bind external format %q: %w", formatType, err)
	}
	providerReq.RuntimeTableProvider = bound
	return nil
}

func runtimeScopeTableSourceKind(attrs map[string]interface{}) string {
	if itemLayoutFromMetaAttributes(attrs) == format.LayoutWhole {
		return workflowaccess.KindDirectory
	}
	return workflowaccess.KindFile
}

// buildPreviewResult 将 provider 返回的预览内容包装为统一 PreviewResult。
func (r *PreviewResolver) buildPreviewResult(tablePreview *models.TablePreview, req *PreviewResolverRequest) *PreviewResult {
	// 直接使用完整的 TablePreview 作为 Data
	// 前端插件需要访问 object.content.kind、object.path 等字段来选择合适的预览组件
	result := &PreviewResult{
		PreviewType: tablePreview.Mode,
		Data:        tablePreview,
		Metadata:    r.buildMetadata(req),
	}
	appendPreviewAdvisory(tablePreview, refreshItemAdvisoryForRequest(req))

	return result
}

// buildMetadata 构建预览元数据
func (r *PreviewResolver) buildMetadata(req *PreviewResolverRequest) *PreviewMetadata {
	metadata := &PreviewMetadata{
		Locator:         req.Locator.ToURI(),
		EngineName:      req.Engine.Name,
		ResourceType:    req.Engine.EngineType,
		MetaScanned:     req.Metadata != nil,
		ScannedDepth:    req.scannedDepth(),
		ItemID:          req.MetaItemID,
		FullName:        req.ItemFullName,
		ItemFingerprint: strings.TrimSpace(req.ItemFingerprint),
		EngineType:      strings.ToLower(strings.TrimSpace(req.Engine.EngineType)),
		SchemaCoverage:  schemaCoverage(req),
		QueryReferences: queryReferences(req),
	}

	if req.Metadata != nil {
		if req.Metadata.ItemCount > 0 {
			count := int64(req.Metadata.ItemCount)
			metadata.ItemCount = &count
		}
		if req.Metadata.TotalSizeBytes > 0 {
			metadata.SizeBytes = &req.Metadata.TotalSizeBytes
		}
	}

	return metadata
}

func schemaCoverage(req *PreviewResolverRequest) string {
	if req == nil || req.MetaItemID == nil {
		return "unknown"
	}
	dataType := itemDataTypeFromMetaAttributes(req.MetadataAttributes())
	if dataType == "unknown" || dataType == "key_value" {
		return "unknown"
	}
	if registered, err := plugin.Get(req.Engine.EngineType); err == nil && registered.Capabilities().EngineFamily == "dynamic_schema" {
		if registered.Capabilities().Storage != nil && registered.Capabilities().Storage.Facts != nil && registered.Capabilities().Storage.Facts.Sampling {
			return "sampled"
		}
		return "unknown"
	}
	if strings.TrimSpace(req.scannedDepth()) == "" || strings.EqualFold(req.scannedDepth(), "none") {
		return "unknown"
	}
	return "complete"
}

func queryReferences(req *PreviewResolverRequest) map[string]commonquery.ResourceQueryReference {
	if req == nil || req.Engine == nil || req.Locator == nil || req.MetaItemID == nil || req.ItemFullName == "" || req.QueryCatalogPath == nil {
		return nil
	}
	registered, err := plugin.Get(req.Engine.EngineType)
	if err != nil {
		return nil
	}
	var parts []string
	for _, segment := range plugin.EngineCatalogPathWithoutRoot(*req.QueryCatalogPath).Segments {
		if segment.Name == "" {
			return nil
		}
		parts = append(parts, segment.Name)
	}
	if len(parts) == 0 {
		return nil
	}
	names := make(map[string]commonquery.ResourceQueryReference)
	reference := func(segments []string) commonquery.ResourceQueryReference {
		return commonquery.ResourceQueryReference{Parts: append([]string(nil), segments...)}
	}
	if queryProvider, ok := registered.(plugin.QueryRuntimeProvider); ok {
		for _, language := range queryProvider.QueryLanguages() {
			switch strings.ToLower(strings.TrimSpace(language)) {
			case "sql":
				names["sql"] = reference(parts)
			case "mql":
				names["mql"] = reference(parts[len(parts)-1:])
			case "cypher":
				names["cypher"] = reference(parts)
			default:
				names[strings.ToLower(strings.TrimSpace(language))] = reference(parts)
			}
		}
	}
	if supportsFederatedSource(req.Engine.EngineType) {
		federatedParts := append([]string(nil), parts...)
		if registered.Capabilities().EngineFamily == "object" {
			federatedParts = []string{federatedquery.SanitizeIdentifier(req.ItemName)}
		}
		names["federated_sql"] = reference(append([]string{federatedquery.SanitizeIdentifier(req.Engine.Name)}, federatedParts...))
	}
	if len(names) == 0 {
		return nil
	}
	return names
}

func supportsFederatedSource(engineType string) bool {
	for _, registered := range plugin.GetAll() {
		if _, ok := registered.(plugin.FederatedQueryRuntimeProvider); !ok {
			continue
		}
		caps := registered.Capabilities()
		if caps.Compute == nil || caps.Compute.Query == nil || caps.Compute.Query.Federation == nil {
			continue
		}
		for _, supported := range caps.Compute.Query.Federation.SourceEngineTypes {
			if supported == engineType {
				return true
			}
		}
	}
	return false
}

// attachItemMeta 将 Meta 元数据附加到预览响应
func (r *PreviewResolver) attachItemMeta(preview *models.TablePreview, req *PreviewResolverRequest) {
	if preview == nil || req == nil || req.Metadata == nil {
		return
	}

	itemType := req.ItemType
	if itemType == "" {
		itemType = req.Metadata.NodeType
	}

	attrs := req.Metadata.Attributes
	if req.Engine != nil && req.Engine.EngineType == "iceberg_rest" && itemType == "table" {
		attrs = iceberg.StructuralAttributes(attrs)
	}
	meta := &models.EngineCatalogFacts{
		Fingerprint:     strings.TrimSpace(req.ItemFingerprint),
		ItemType:        itemType,
		ItemTypeI18nKey: "engine.term." + itemType,
		FullName:        req.Metadata.FullName,
		RowCount:        req.ItemRowCount,
		Attributes:      mapToMetaAttributes(attrs),
		ScannedAt:       req.Metadata.LastScanAt,
		ScannedDepth:    req.scannedDepth(),
	}

	// FullName 兜底
	if meta.FullName == "" {
		meta.FullName = req.Metadata.Path
	}

	preview.ItemMeta = meta
}

func (req *PreviewResolverRequest) scannedDepth() string {
	if req == nil {
		return ""
	}
	if strings.TrimSpace(req.ItemScannedDepth) != "" {
		return strings.TrimSpace(req.ItemScannedDepth)
	}
	if req.Metadata != nil {
		return strings.TrimSpace(req.Metadata.ScannedDepth)
	}
	return ""
}

func refreshItemAdvisoryForRequest(req *PreviewResolverRequest) *models.PreviewAdvisory {
	if req == nil || req.Metadata == nil {
		return nil
	}
	if !isPreviewItemType(strings.ToLower(strings.TrimSpace(req.ItemType))) {
		return nil
	}
	if strings.EqualFold(req.scannedDepth(), "deep") {
		return nil
	}
	return &models.PreviewAdvisory{
		Code:     "item_refresh_recommended",
		Severity: "info",
		Action:   "item_refresh",
	}
}

func appendPreviewAdvisory(preview *models.TablePreview, advisory *models.PreviewAdvisory) {
	if preview == nil || advisory == nil || strings.TrimSpace(advisory.Code) == "" {
		return
	}
	for _, existing := range preview.Advisories {
		if existing.Code == advisory.Code && existing.Action == advisory.Action {
			return
		}
	}
	preview.Advisories = append(preview.Advisories, *advisory)
}

func mapToMetaAttributes(attrs map[string]interface{}) []models.MetaAttribute {
	if len(attrs) == 0 {
		return []models.MetaAttribute{}
	}

	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	result := make([]models.MetaAttribute, 0, len(attrs))
	for _, k := range keys {
		result = append(result, models.MetaAttribute{Key: k, Value: attrs[k]})
	}
	return result
}

// RequiresObjectPreviewVisibility uses the formal Meta identity, not the caller
// extension or locator kind. Other engine/format admission remains unchanged.
func (req *PreviewResolverRequest) RequiresObjectPreviewVisibility() bool {
	if req == nil || req.Engine == nil || req.MetaItem == nil {
		return false
	}
	if req.Engine.EngineType == "git" {
		return true
	}
	if req.Engine.EngineType == "nfs" && isContentFileItemType(req.ItemType) {
		switch formatNameFromMetaAttributes(req.MetadataAttributes()) {
		case "tiff", "kml", "kmz", "netcdf", "html", "gim":
			return true
		}
	}
	return (req.Engine.EngineType == "elasticsearch" && req.ItemType == "index") || ((req.Engine.EngineType == "hdfs" || req.Engine.EngineType == "ftp") && req.ItemType == "file") || (req.Engine.EngineType == "rustfs" && req.ItemType == "object") || req.requiresMinIOObjectCheck() ||
		externalObjectTable(req.Engine.EngineType, req.ItemType, req.MetadataAttributes())
}

// Keep preview and capability checks bound to the same physical object.
// Native Parquet delivery has a separate, format-specific read contract.
func (req *PreviewResolverRequest) requiresMinIOObjectCheck() bool {
	if req.Engine.EngineType != "minio" || req.ItemType != plugin.EngineCatalogTermObject {
		return false
	}
	attrs := req.MetadataAttributes()
	name := formatNameFromMetaAttributes(attrs)
	return req.IsMinIOSingleParquet() || name == string(format.FormatGeoJSON) || name == string(format.FormatGIM)
}

func (req *PreviewResolverRequest) IsMinIOSingleParquet() bool {
	attrs := req.MetadataAttributes()
	return req.MetaItem != nil && engineaccess.IsMinIOSingleParquet(req.Engine.EngineType, req.ItemType,
		itemLayoutFromMetaAttributes(attrs), formatNameFromMetaAttributes(attrs))
}

// MetadataOnlyObjectPreview constructs an allowlist from scratch. Do not strip
// fields from the full provider response: new provider fields must stay private.
func (r *PreviewResolver) MetadataOnlyObjectPreview(req *PreviewResolverRequest) *PreviewResult {
	attrs := req.MetadataAttributes()
	safe := map[string]interface{}{"item": map[string]interface{}{
		"data_type": itemDataTypeFromMetaAttributes(attrs), "format": formatNameFromMetaAttributes(attrs), "layout": itemLayoutFromMetaAttributes(attrs),
	}}
	// A schema version is a scalar declaration, never a raw attribute subtree.
	switch version := attrs["schema_version"].(type) {
	case float64:
		safe["schema_version"] = version
	case int:
		safe["schema_version"] = version
	}
	metadata := &PreviewMetadata{Locator: req.Locator.ToURI(), EngineName: req.Engine.Name, ResourceType: req.Engine.EngineType,
		MetaScanned: true, ScannedDepth: req.scannedDepth(), ItemID: req.MetaItemID, FullName: req.ItemFullName,
		ItemFingerprint: req.ItemFingerprint, EngineType: req.Engine.EngineType}
	data := &models.TablePreview{Mode: "metadata_only", Columns: []string{}, Rows: []map[string]interface{}{}, GeometryColumns: []string{},
		ItemMeta: &models.EngineCatalogFacts{Fingerprint: req.ItemFingerprint, ItemType: req.ItemType, ItemTypeI18nKey: "engine.term." + req.ItemType,
			FullName: req.ItemFullName, Attributes: mapToMetaAttributes(safe), ScannedAt: req.Metadata.LastScanAt, ScannedDepth: req.scannedDepth()}}
	return &PreviewResult{PreviewType: "metadata_only", Data: data, Metadata: metadata}
}
