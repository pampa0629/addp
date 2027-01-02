package api

import (
	"context"
	"errors"
	"fmt"
	"github.com/addp/common/format"
	"github.com/addp/common/opaquetoken"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	commonAPI "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonjson "github.com/addp/common/jsonmap"
	"github.com/addp/common/logger"
	commonauth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	manageri18n "github.com/addp/manager/i18n"
	"github.com/addp/manager/internal/engineaccess"
	"github.com/addp/manager/internal/preview"
	managerprotection "github.com/addp/manager/internal/protection"
	"github.com/addp/manager/internal/service"
	"github.com/gin-gonic/gin"
)

// writeCatalogPreviewError returns stable localized errors without native key data.
func writeCatalogPreviewError(c *gin.Context, err error) bool {
	switch {
	case plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorNotFound):
		managerError(c, http.StatusNotFound, manageri18n.MsgPreviewResourceNotFound)
	case plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorInvalidPath):
		managerError(c, http.StatusBadRequest, manageri18n.MsgInvalidParam)
	case plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorUnsupported):
		managerError(c, http.StatusBadRequest, manageri18n.MsgPreviewUnsupported)
	case plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorUnavailable):
		engineUnavailable(c)
	default:
		return false
	}
	return true
}

// ExplorerHandler 数据探查 API Handler（新版本）
// 基于 ResourceLocator URI 系统
type ExplorerHandler struct {
	tableCursors      *opaquetoken.Codec
	navigationChecker interface {
		CheckManagerNavigation(context.Context, string, authorization.SourceNavigationCheckRequest) (*authorization.SourceMetadataCheck, error)
	}
	explorerService      *service.ExplorerService
	previewResolver      *preview.PreviewResolver
	metadataService      *service.MetadataService
	protectionStore      explorerProtectionStore
	previewSourceChecker managerprotection.PreviewSourceChecker
	tableReadSystem      *commonClient.SystemServiceClient
	objectPreviewChecker objectPreviewVisibilityChecker
}

type explorerProtectionStore interface {
	managerprotection.LocalProjectionGate
	managerprotection.UnmanagedDataItemGate
	managerprotection.PreviewQueryProtectionStore
}

// NewExplorerHandler 创建 Explorer Handler
func NewExplorerHandler(
	explorerService *service.ExplorerService,
	previewResolver *preview.PreviewResolver,
	metadataService *service.MetadataService,
	protectionStore explorerProtectionStore,
	previewSourceChecker managerprotection.PreviewSourceChecker,
) *ExplorerHandler {
	return &ExplorerHandler{
		explorerService:      explorerService,
		previewResolver:      previewResolver,
		metadataService:      metadataService,
		protectionStore:      protectionStore,
		previewSourceChecker: previewSourceChecker,
	}
}

func (h *ExplorerHandler) SetTableReadSystem(checker *commonClient.SystemServiceClient) {
	h.tableReadSystem = checker
}

func (h *ExplorerHandler) SetObjectPreviewChecker(checker objectPreviewVisibilityChecker) {
	h.objectPreviewChecker = checker
}

func bearerToken(c *gin.Context) string {
	authHeader := c.GetHeader("Authorization")
	parts := strings.SplitN(authHeader, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(strings.TrimSpace(parts[0]), "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

// Preview 数据预览
// GET /api/explorer/preview?locator=addp://engine/1/path/public/users?type=table&page=1&page_size=20
// @Summary 数据预览 | Data preview
// @Description 根据资源定位符预览数据内容，支持表格、消息主题、文件等多种资源 | Preview data content by resource locator, including tables, message topics, files, and more
// @Description Redis 键值数据集需先完成 Meta 扫描；key_cursor 浏览一个实时 SCAN 批次，key_name 选择原生键值，二者互斥且仅 page=1 | Redis keyspace requires scanned Meta identity; key_cursor browses a live SCAN batch, key_name selects one native value; mutually exclusive and page=1 only
// @Description 键列表含有界原生值样本：string 最多 256 字节，集合最多 3 个条目；truncated 表示样本不完整 | Key lists include bounded native value samples: up to 256 bytes for strings or 3 collection entries; truncated marks an incomplete sample
// @Description Git 文件按 Meta 记录的仓库、引用类型、引用名和路径核验当前用户的可见性与读取权，在返回内容前再次核验。 | Git previews check current visibility and read access against the repository, ref kind, ref name and file recorded by Meta and recheck before delivery.
// @Description NFS TIFF／KML／KMZ 预览按当前原用户分别检查元数据与读取权；仅元数据时以metadata_only返回白名单结构、不返回统计、摘要或内容地址；交付完整结果前重新核验 | NFS TIFF, KML and KMZ previews check current original-user metadata and read access separately. Metadata-only results use metadata_only and contain whitelisted structure, without statistics, digests or content addresses; full delivery rechecks current access
// @Description PostgreSQL 使用当前用户或委托工具凭据核验不可变分页计划的全部来源，并应用本地字段保护；未授权来源或依赖无法证明时拒绝读取 | PostgreSQL checks every source of an immutable page plan with the current user or delegated tool credential and applies local field protection; unauthorized or unprovable sources are rejected before reading
// @Param dataset_part query string false "网络主项预览分部，默认弧段，响应 data.dataset_part 回显所选分部 | Network dataset part, defaults to edges and is returned in data.dataset_part" Enums(edges,nodes)
// @Param key_cursor query string false "键空间浏览游标 | Keyspace browse cursor"
// @Param key_name query string false "规范内容键令牌 k:Base64URL | Canonical content key token k:Base64URL"
// @Param key_prefix query string false "UTF-8 字面键名前缀，最多 64 KiB；保留空格、不解释通配符，可与 key_cursor 同用，与非空 key_name 互斥 | Literal UTF-8 key prefix, up to 64 KiB; whitespace preserved, no wildcards, allowed with key_cursor, mutually exclusive with nonempty key_name"
// @Tags Manager
// @Produce json
// @Param locator query string true "资源定位符URI | Resource locator URI"
// @Description 表格 total 仅表示精确总行数（含 0）；未知为 null，此时 has_more 根据额外读取的一行控制下一页，探测行不返回 | Table total is an exact count including zero, or null when unknown; has_more then comes from one lookahead row excluded from the response
// @Description 文件表始终多读一行核对真实 has_more，防止扫描后增长的源被误认为完整；探测行不返回 | File tables always probe one extra row for real has_more, including when a scanned exact count exists; the probe row is excluded
// @Description CSV/TSV 表头为空或重名时返回 422/preview_delimited_header_invalid，column 为从 1 起算的列号，重名时 first_column 为首次出现的列号 | Empty or duplicate CSV/TSV headers return 422/preview_delimited_header_invalid with a one-based column and, for duplicates, first_column
// @Description CSV/TSV 已扫描稀疏索引在读前和读后核对源版本；变化或绑定不完整返回 409/preview_source_refresh_required，提示刷新元数据；源事实不可读返回 503/preview_source_unavailable，不返回部分数据 | CSV/TSV sparse indexes verify source versions before and after reading; changed or incomplete bindings return 409/preview_source_refresh_required; unavailable source facts return 503/preview_source_unavailable; no partial data is returned
// @Description 表格 rows 始终为数组，空结果为 []；空单元格为 null；空页仍执行字段保护并保留保护后的列结构 | Table rows is always an array, empty results use []; null cells remain null; empty pages still apply field protection and retain the protected column structure
// @Description bigint 单元格统一为十进制字符串，列类型仍为 bigint；decimal 保持精确字符串，null 不变，保护后的文本不重新转为数值 | Bigint cells use decimal strings while column types remain bigint; decimal strings and null remain exact, and protected text is not reinterpreted as numeric
// @Param page query int false "页码，默认1 | Page number, default 1"
// @Description 顺序分页返回 sequential=true，以 has_more 和 next_page_cursor 续页；已知总数也不允许无游标跳页 | Sequential pages return sequential=true and use has_more and next_page_cursor even when an exact total is known
// @Param page_cursor query string false "顺序翻页时使用前一页返回的游标 | Cursor from the preceding sequential table page"
// @Param page_size query int false "每页数量，默认20，最大2000 | Page size, default 20, max 2000"
// @Param trajectory_selection query string false "单文件轨迹范围 JSON：device_field,time_field,time_encoding,devices,start,end；page=1、page_size=2000；时间左闭右开；最多2000点、32MiB、250000行、15秒 | Single-file trajectory selection JSON; device_field,time_field,time_encoding,devices,start,end; page=1,page_size=2000; half-open time range; budgets 2000 points,32MiB,250000 rows,15 seconds"
// @Description 范围成功返回 data.trajectory_scope 的 selection/complete/scanned_rows；只有完整扫描才返回结果，不返回部分路线。设备/时间字段受保护时拒绝筛选 | A successful range response includes data.trajectory_scope selection/complete/scanned_rows; partial scans publish no rows; protected device/time predicates are rejected
// @Description ClickHouse 已声明的二进制列在保护后以 Base64 字符串返回，空字节为空串，SQL NULL 为 null，保护文本保持原样 | Declared ClickHouse binary cells use Base64 strings after protection, empty bytes use an empty string, SQL NULL remains null, and protected text is unchanged
// @Failure 422 {object} map[string]interface{} "轨迹预算超限、源数据无效、ClickHouse 可见文本编码无效（preview_text_encoding_invalid）、SDX 数据集暂不支持（preview_sdx_dataset_unsupported） | Trajectory budget exceeded, invalid source data, invalid visible ClickHouse text encoding (preview_text_encoding_invalid), or unsupported SDX dataset (preview_sdx_dataset_unsupported)"
// @Description MinIO 单文件 Parquet 按 Meta DataItem 核验当前读取授权；无可见授权返回 404，仅允许看元数据时返回 metadata_only，不返回数据行 | MinIO single-file Parquet checks current read access for the scanned DataItem; invisible items return 404 and metadata-only grants return metadata_only without rows
// @Description MinIO 整表 Parquet 每页读取和交付前均核验同一 Meta DataItem 的精确 read Grant；撤权返回 403，不交付数据行 | A whole MinIO Parquet dataset checks the scanned DataItem's exact read Grant before each page is read and delivered; revoked reads return 403 without rows
// @Description MinIO 整表 Parquet 的 total 为 null，has_more 按当前分片内容判断。 | For whole MinIO Parquet datasets, total is null and has_more reflects the current shards.
// @Param grid_slice query string false "数值容器网格切片JSON：variable/indices/x/y/width/height，NetCDF 可选 axes=[行维名,列维名]，地幔球面与经纬剖面可选 strides=[行步长,列步长]，或以 variable 和 curtain={depth_indices,columns} 读取地幔侧壁，columns 为纬度和经度索引对，单窗最多4096格，NetCDF 可用 batch 提交同变量2至4窗，仅地球恢复（概览、交点、完整深度曲线和可选双剖面）最多9窗，共至多12288格，按序返回 slices，JSON 最多4096字节，另需manager.content.read | Numeric container grid selection JSON with optional NetCDF axes and sampling strides. NetCDF mantle curtain accepts variable and curtain={depth_indices,columns}, with latitude/longitude index pairs. Up to 4096 cells per window. NetCDF batch accepts 2 to 4 windows of one variable (up to 9 only for globe restore with overview, cell, full column and optional paired sections) with up to 12288 cells total and returns ordered slices. JSON up to 4096 bytes. Requires manager.content.read"
// @Param child_name query string false "容器内部 child 名称，例如 Excel 工作表 | Container child name, e.g. Excel sheet"
// @Param ref_path query string false "multi child 内的 ref 路径 | Ref path inside a multi child"
// @Param nested_child_path query string false "嵌套容器内部 child 相对路径 | Relative child path inside a nested container"
// @Param graph_sample_kind query string false "图样本类型：node_shape 或 relationship_shape | Graph sample kind: node_shape or relationship_shape"
// @Param graph_node_labels query string false "节点 label set，逗号分隔 | Node label set, comma separated"
// @Param graph_relationship_type query string false "关系类型 | Relationship type"
// @Param graph_from_labels query string false "关系起点 label set，逗号分隔 | Relationship source label set, comma separated"
// @Param graph_to_labels query string false "关系终点 label set，逗号分隔 | Relationship target label set, comma separated"
// @Success 200 {object} map[string]interface{} "预览数据 | Preview data"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 401 {object} map[string]interface{} "凭据无效 | Invalid credential"
// @Failure 403 {object} map[string]interface{} "无权访问 | Access denied"
// @Failure 404 {object} map[string]interface{} "资源不存在 | Resource not found"
// @Failure 409 {object} map[string]interface{} "源版本变化或索引绑定不完整，需刷新元数据 | Source changed or index binding incomplete; refresh metadata"
// @Failure 503 {object} map[string]interface{} "引擎或授权服务不可用 | Engine or authorization service unavailable"
// @Failure 504 {object} map[string]interface{} "预览超时，错误码区分连接获取与 SQL 执行 | Preview timed out, with distinct connection acquisition and SQL execution codes"
// @Header all {string} Cache-Control "no-store；预览响应禁止缓存 | no-store; do not cache preview responses"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["manager.data_item.read"]
// @Router /preview [get]
// @Security BearerAuth
func (h *ExplorerHandler) Preview(c *gin.Context) {
	commonAPI.NoStore(c)
	tenantID := tenantIDFromContext(c)

	// 解析 locator
	locatorURI := c.Query("locator")
	if locatorURI == "" {
		missingLocator(c)
		return
	}

	gridSlice, gridErr := gridSliceFromQuery(c)
	if gridErr != nil {
		writeGridSliceError(c, gridErr)
		return
	}
	if gridSlice != nil && !commonauth.HasAllRolePermissions(c, "manager.content.read") {
		accessDeniedToEngine(c)
		return
	}
	selection, selectionErr := trajectorySelectionFromQuery(c)
	if selectionErr != nil {
		writeTrajectoryError(c, selectionErr)
		return
	}

	// 解析分页参数
	page := 1
	pageSize := 20

	if pageStr := c.Query("page"); pageStr != "" {
		if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
			page = p
		}
	}

	if pageSizeStr := c.Query("page_size"); pageSizeStr != "" {
		if ps, err := strconv.Atoi(pageSizeStr); err == nil && ps > 0 {
			if ps > 2000 {
				ps = 2000
			}
			pageSize = ps
		}
	}

	childName := c.Query("child_name")
	refPath := c.Query("ref_path")
	nestedChildPath := c.Query("nested_child_path")
	graphSample := graphSampleFilterFromQuery(c)
	logger.L().Info("数据预览", "locator", locatorURI, "page", page, "page_size", pageSize, "child_name", childName, "ref_path", refPath, "nested_child_path", nestedChildPath, "graph_sample", graphSample)

	// 先解析到 Meta DataItem 的稳定指纹，再查 Owner 本地保护索引。
	// 未纳管资源只是一次本地 map miss，不访问 Security。
	req, err := h.previewResolver.ResolveRequestFromURIWithSelection(c.Request.Context(), locatorURI, page, pageSize, childName, refPath, nestedChildPath, graphSample, tenantID)
	if err == nil {
		req.GridSlice = gridSlice
		req.KeyValueOptions = plugin.KeyValueReadOptions{Key: c.Query("key_name"), Cursor: c.Query("key_cursor"), Prefix: c.Query("key_prefix")}
		if (req.KeyValueOptions.Key != "" || req.KeyValueOptions.Cursor != "" || req.KeyValueOptions.Prefix != "") && (req.ItemType != "keyspace" || (req.KeyValueOptions.Key != "" && (req.KeyValueOptions.Cursor != "" || req.KeyValueOptions.Prefix != ""))) {
			err = plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("invalid keyspace content selection"))
		}
	}
	// Internal Meta access is not user-visible authorization. Object content
	// uses the current caller's exact DataItem visibility before and after I/O.
	objectVisibility := err == nil && req.RequiresObjectPreviewVisibility()
	parquetDataset := err == nil && req.IsMinIOParquetDataset()
	if objectVisibility {
		readable, checkErr := checkObjectPreviewVisibility(c, req, h.objectPreviewChecker)
		if checkErr != nil {
			writeObjectPreviewVisibilityError(c, checkErr)
			return
		}
		if !readable {
			writePreviewResult(c, h.previewResolver.MetadataOnlyObjectPreview(req), nil, dataprotection.SubjectReference{}, nil)
			return
		}
	}
	var result *preview.PreviewResult
	var protectionRules []dataprotection.Rule
	var protectionProjections []dataprotection.Projection
	var protectionSubject dataprotection.SubjectReference
	if principal, ok := commonauth.PrincipalFromGin(c); ok {
		protectionSubject = dataprotection.SubjectReference{Type: principal.Type, ID: principal.ID}
	}
	if err == nil && h.protectionStore != nil && tenantID != nil {
		now := time.Now().UTC()
		gate := managerprotection.DataItemGate(h.protectionStore, *tenantID, req.ItemFingerprint, now)
		protectionProjections = gate.Projections
		checkRules := func(fields []datatype.FieldInfo, at time.Time) ([]dataprotection.Rule, error) {
			if gate.Managed && req.Engine != nil && req.Engine.EngineType == "iceberg_rest" {
				if dataprotection.RequireIcebergTable(fields, commonjson.String(req.MetadataAttributes(), "type_info.table.native", "table_uuid")) != nil {
					return nil, managerprotection.ErrRequired
				}
			}
			return managerprotection.TableRules(req.ItemFingerprint, fields, gate, managerprotection.ActionPreview, at)
		}
		protectionRules, err = checkRules(req.TableFields(), now)
		if err != nil {
			protectionRequired(c)
			return
		}
		if gate.Managed {
			req.CheckTableSchema = func(fields []datatype.FieldInfo) error {
				_, err := checkRules(fields, time.Now().UTC())
				return err
			}
		}
	}
	if err == nil {
		var tenant uint
		if tenantID != nil {
			tenant = *tenantID
		}
		if selection != nil {
			req.TrajectorySelection = selection
			req.CheckTrajectoryRead = func() error {
				return checkTrajectoryProtection(selection, protectionRules, protectionSubject, protectionProjections)
			}
			if err := req.CheckTrajectoryRead(); err != nil {
				protectionRequired(c)
				return
			}
		}
		checkUnmanagedFileRead := func(ctx context.Context, target plugin.EngineCatalogPath) error {
			if tenant == 0 || req.Engine == nil || target.EngineID != req.Engine.ID || target.StringPath() != req.ItemFullName || !commonauth.HasAllRolePermissions(c, "manager.content.read") {
				return managerprotection.ErrRequired
			}
			if err := managerprotection.RequireUnmanagedDataItem(ctx, h.protectionStore, tenant, req.ItemFingerprint, time.Now().UTC()); err != nil {
				return err
			}
			return nil
		}

		req.CheckContainerSliceRead = checkUnmanagedFileRead
		req.CheckWholeContainerRead = func(ctx context.Context, root plugin.EngineCatalogPath) error {
			if h.previewSourceChecker == nil || h.protectionStore == nil || tenant == 0 {
				return managerprotection.ErrRequired
			}
			return h.previewSourceChecker.ObserveCurrentSourceRead(ctx, commonauth.CanonicalBearerToken(c.GetHeader("Authorization")), []plugin.EngineCatalogPath{root})
		}
		req.CheckNativeTableRead = req.CheckWholeContainerRead
		req.CheckModelInventoryRead = func(ctx context.Context, target plugin.EngineCatalogPath) error {
			if h.tableReadSystem == nil || req.Engine.Version <= 0 {
				return managerprotection.ErrRequired
			}
			if err := checkUnmanagedFileRead(ctx, target); err != nil {
				return err
			}
			composition, err := authorizationfacts.NewFileCompositionBoundary("gim", []authorizationfacts.FileCompositionRef{
				{Target: target, Role: "model", Primary: true, Required: true},
			})
			if err != nil || !execution.ManagerCurrentFileSourceComposition(req.Engine.EngineType, composition) {
				return managerprotection.ErrRequired
			}
			return h.tableReadSystem.CheckManagerFileRead(ctx, bearerToken(c), commonClient.ManagerFileExpectedSource{
				EngineVersion: strconv.FormatInt(req.Engine.Version, 10), FileComposition: *composition,
			})
		}
		cursor := c.Query("page_cursor")
		if req.Engine.EngineType == "postgresql" && req.ItemType == "table" && protectionSubject.ID != "" && tenant != 0 {
			req.TablePage = &preview.TablePageRequest{Codec: h.tableCursors, Cursor: cursor, Subject: protectionSubject, Rules: protectionRules}
		} else if req.Engine.EngineType == "iceberg_rest" && req.ItemType == "table" && tenant != 0 && protectionSubject.ID != "" {
			if h.protectionStore == nil {
				protectionRequired(c)
				return
			}
			req.IcebergPage = h.icebergPreview(tenant, protectionSubject.ID, bearerToken(c), cursor, protectionProjections)
		} else if cursor != "" {
			writeCatalogPreviewError(c, preview.ErrTablePageCursor)
			return
		}
		checker := h.previewSourceChecker
		if req.Engine.EngineType == "postgresql" {
			checker = managerprotection.PreviewSourceCheckFunc(func(ctx context.Context, credential string, paths []plugin.EngineCatalogPath) error {
				if h.tableReadSystem == nil {
					return managerprotection.ErrRequired
				}
				bindings, err := h.previewResolver.PGReadBindings(ctx, req, paths)
				if err != nil {
					return err
				}
				return h.tableReadSystem.CheckManagerPGPreviewRead(ctx, tenant, credential, bindings)
			})
		}
		if parquetDataset {
			err = req.BindParquetDatasetRead(req.CheckWholeContainerRead)
		}
		if err == nil && req.UsesSDXPreview() {
			if h.tableReadSystem == nil || h.protectionStore == nil || tenant == 0 {
				protectionRequired(c)
				return
			}
			result, err = h.previewResolver.PreviewSDX(c.Request.Context(), req, h.tableReadSystem.WithTenantID(tenant), c.Query("dataset_part"), func(ctx context.Context, bindings []authorizationfacts.Binding) error {
				return h.tableReadSystem.CheckManagerPGPreviewRead(ctx, tenant, bearerToken(c), bindings)
			})
		} else if err == nil && c.Query("dataset_part") != "" {
			err = plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, preview.ErrPreviewRequiresScannedMeta)
		} else if err == nil {
			execute := managerprotection.PreviewQueryExecutor(checker, h.protectionStore, tenant, req.Engine.ID, commonauth.CanonicalBearerToken(c.GetHeader("Authorization")), protectionSubject)
			result, err = h.previewResolver.PreviewWithQueryExecutor(c.Request.Context(), req, execute)
		}
	}
	if err != nil {
		if selection != nil && req != nil && req.CheckTrajectoryRead != nil {
			if checkErr := req.CheckTrajectoryRead(); checkErr != nil {
				protectionRequired(c)
				return
			}
		}
		if selection != nil && c.Request.Context().Err() != nil {
			return
		}
		if writeGridSliceError(c, err) {
			return
		}
		if writeTrajectoryError(c, err) {
			return
		}
		if writePreviewAuthorizationError(c, err) {
			return
		}
		if writePreviewSourceError(c, err) {
			return
		}
		if errors.Is(err, preview.ErrTablePageKeyUnavailable) {
			managerError(c, http.StatusServiceUnavailable, manageri18n.MsgPreviewFailed)
			return
		}
		if writePreviewTimeout(c, err) {
			return
		}
		if writeCatalogPreviewError(c, err) {
			return
		}
		if errors.Is(err, engineaccess.ErrUnavailable) {
			engineUnavailable(c)
			return
		}
		if errors.Is(err, service.ErrEngineAccessDenied) || errors.Is(err, preview.ErrEngineAccessDenied) {
			accessDeniedToEngine(c)
			return
		}
		if err == preview.ErrPreviewRequiresScannedMeta {
			managerError(c, http.StatusNotFound, manageri18n.MsgMetaScanRequired)
			return
		}
		// 检查是否为表不存在错误（使用 errors.As 处理包装后的错误）
		var tableNotFoundErr *preview.TableNotFoundError
		if errors.As(err, &tableNotFoundErr) {
			logger.L().Warn("表不存在", "error", tableNotFoundErr.Error())
			c.JSON(http.StatusNotFound, gin.H{
				"error": tableNotFoundErr.Error(),
			})
			return
		}
		logger.L().Error("数据预览失败", "error_type", fmt.Sprintf("%T", err))
		managerError(c, http.StatusInternalServerError, manageri18n.MsgPreviewFailed)
		return
	}

	if selection != nil {
		if err := bindTrajectoryOutputProtection(result, req.CheckTrajectoryRead, protectionRules, protectionSubject); err != nil {
			protectionRequired(c)
			return
		}
	}
	if objectVisibility {
		readable, checkErr := checkObjectPreviewVisibility(c, req, h.objectPreviewChecker)
		if checkErr != nil {
			writeObjectPreviewVisibilityError(c, checkErr)
			return
		}
		if !readable {
			writePreviewResult(c, h.previewResolver.MetadataOnlyObjectPreview(req), nil, dataprotection.SubjectReference{}, nil)
			return
		}
	}
	var confirm func() error
	if req.CheckDatasetRead != nil {
		confirm = func() error { return req.CheckDatasetRead(c.Request.Context()) }
	} else if parquetDataset {
		confirm = func() error { return req.CheckParquetDatasetRead(c.Request.Context()) }
	}
	writePreviewResult(c, result, protectionRules, protectionSubject, protectionProjections, confirm)
}

func writePreviewTimeout(c *gin.Context, err error) bool {
	code, key := "preview_timeout", manageri18n.MsgPreviewTimeout
	switch plugin.QueryErrorCodeOf(err) {
	case plugin.QueryErrorCodeConnectionAcquisitionTimeout:
		code, key = "preview_connection_acquisition_timeout", manageri18n.MsgPreviewConnectionTimeout
	case plugin.QueryErrorCodeSQLExecutionTimeout:
		code, key = "preview_sql_execution_timeout", manageri18n.MsgPreviewSQLTimeout
	default:
		if !errors.Is(err, context.DeadlineExceeded) {
			return false
		}
	}
	c.JSON(http.StatusGatewayTimeout, gin.H{"error": commoni18n.T(c, key), "error_code": code})
	return true
}

func writePreviewSourceError(c *gin.Context, err error) bool {
	var header *format.DelimitedHeaderError
	switch {
	case errors.As(err, &header):
		data := gin.H{"column": header.Column, "error_code": "preview_delimited_header_invalid"}
		key := manageri18n.MsgPreviewEmptyHeader
		if header.FirstColumn > 0 {
			key = manageri18n.MsgPreviewDuplicateHeader
			data["first_column"] = header.FirstColumn
		}
		data["error"] = commoni18n.TWithData(c, key, data)
		c.JSON(http.StatusUnprocessableEntity, data)
	case errors.Is(err, preview.ErrPreviewSourceRefreshRequired), errors.Is(err, commonClient.ErrIcebergReadChanged):
		c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, manageri18n.MsgPreviewSourceRefreshRequired), "error_code": "preview_source_refresh_required"})
	case errors.Is(err, preview.ErrPreviewSDXDatasetUnsupported):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": commoni18n.T(c, manageri18n.MsgPreviewSDXDatasetUnsupported), "error_code": "preview_sdx_dataset_unsupported"})
	case errors.Is(err, preview.ErrPreviewSourceUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, manageri18n.MsgPreviewSourceUnavailable), "error_code": "preview_source_unavailable"})
	default:
		return false
	}
	return true
}

func writePreviewAuthorizationError(c *gin.Context, err error) bool {
	switch {
	case errors.Is(err, commonClient.ErrManagerPreviewCredentialRejected), errors.Is(err, commonClient.ErrMetadataCredentialRejected):
		managerError(c, http.StatusUnauthorized, commoni18n.MsgUnauthorized)
	case errors.Is(err, commonClient.ErrMetadataQueryDenied), errors.Is(err, commonClient.ErrManagerPreviewReadDenied), errors.Is(err, preview.ErrSourceAuthorizationRequired):
		accessDeniedToEngine(c)
	case errors.Is(err, commonClient.ErrMetadataQueryUnavailable), errors.Is(err, commonClient.ErrManagerPreviewReadUnavailable), errors.Is(err, preview.ErrPreviewMetadataUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, commoni18n.MsgAuthorizationServiceUnavailable), "error_code": "authorization_service_unavailable"})
	case errors.Is(err, managerprotection.ErrRequired):
		protectionRequired(c)
	default:
		return false
	}
	return true
}

// ResourceFacts 返回不含原始数据行的资源事实。
// @Summary 获取数据项资源事实 | Get data item resource facts
// @Description 按 locator 返回 Source Engine、查询名称、Schema coverage、字段路径及空间事实，不读取原始数据行 | Return source engine, query names, schema coverage, field paths and spatial facts without reading source rows
// @Tags Manager
// @Produce json
// @Param locator query string true "ResourceLocator URI"
// @Success 200 {object} preview.ResourceFacts "资源事实 | Resource facts"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 403 {object} map[string]interface{} "无权访问 | Access denied"
// @Failure 404 {object} map[string]interface{} "缺少已扫描的数据项事实 | Scanned item facts not found"
// @Failure 503 {object} map[string]interface{} "引擎不可用 | Engine unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["manager.data_item.read"]
// @Router /resource-facts [get]
// @Security BearerAuth
func (h *ExplorerHandler) ResourceFacts(c *gin.Context) {
	locatorURI := c.Query("locator")
	if locatorURI == "" {
		missingLocator(c)
		return
	}
	facts, err := h.previewResolver.ResourceFactsFromURI(c.Request.Context(), locatorURI, tenantIDFromContext(c))
	if err != nil {
		if errors.Is(err, engineaccess.ErrUnavailable) {
			engineUnavailable(c)
			return
		}
		if err == service.ErrEngineAccessDenied || err == preview.ErrEngineAccessDenied {
			accessDeniedToEngine(c)
			return
		}
		if err == preview.ErrPreviewRequiresScannedMeta {
			managerError(c, http.StatusNotFound, manageri18n.MsgMetaScanRequired)
			return
		}
		commonAPI.InternalServerError(c, err.Error())
		return
	}
	c.JSON(http.StatusOK, facts)
}

func graphSampleFilterFromQuery(c *gin.Context) plugin.GraphSampleFilter {
	if c == nil {
		return plugin.GraphSampleFilter{}
	}
	kind := strings.TrimSpace(c.Query("graph_sample_kind"))
	if kind == "" {
		return plugin.GraphSampleFilter{}
	}
	return plugin.GraphSampleFilter{
		Kind:             kind,
		Labels:           queryCSV(c, "graph_node_labels"),
		RelationshipType: strings.TrimSpace(c.Query("graph_relationship_type")),
		FromLabels:       queryCSV(c, "graph_from_labels"),
		ToLabels:         queryCSV(c, "graph_to_labels"),
	}.Clone()
}

func queryCSV(c *gin.Context, key string) []string {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		if value := strings.TrimSpace(part); value != "" {
			values = append(values, value)
		}
	}
	return values
}

// ListEngines 获取存储引擎选择项
// GET /api/explorer/engines
// @Summary 获取引擎列表 | List engines
// @Description 获取当前租户中当前用户有有效元数据查看或读取来源的存储引擎；离线获权引擎可见且禁选 | List current Tenant storage engines with a current metadata-viewing or data-reading source for the User. Authorized offline engines remain visible and disabled
// @Tags Manager
// @Produce json
// @Success 200 {object} map[string]interface{} "引擎列表 | Engine list"
// @Failure 500 {object} map[string]interface{} "服务器内部错误 | Internal server error"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["manager.data_item.read"]
// @Router /engines [get]
// @Security BearerAuth
func (h *ExplorerHandler) ListEngines(c *gin.Context) {
	tenantID := tenantIDFromContext(c)

	logger.L().Info("获取引擎列表")

	// 调用 ExplorerService
	engines, err := h.explorerService.GetEngineList(tenantID)
	if err != nil {
		logger.L().Error("获取引擎列表失败", "error", err)
		commonAPI.InternalServerError(c, err.Error())
		return
	}

	engines, err = h.filterVisibleEngines(c, engines)
	if err != nil {
		writePreviewAuthorizationError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	logger.L().Info("获取引擎列表成功", "count", len(engines))

	c.JSON(http.StatusOK, gin.H{
		"data": engines,
	})
}

// StorageStream 存储叶子内容流式传输（支持 Range 请求）
// GET /api/v1/manager/storage-stream?locator=addp://engine/1/path/bucket/item?type=object&item_id=1&storage_ref=bucket/path/to/file
// @Summary 存储内容流式传输 | Storage content streaming
// @Description 支持 Range 请求的单存储叶子内容流式传输，用于图片、PDF、视频等在线预览；用户下载请使用 downloads/file。storage_ref 在对象存储中为 bucket/path，在文件系统中为文件路径 | Storage leaf content streaming with Range request support for online previews such as images, PDF, and video; use downloads/file for user downloads. storage_ref is bucket/path for object catalogs and file path for file catalogs
// @Description MinIO 单文件 Parquet 的完整与 Range 请求均核验同一 Meta DataItem 的当前读权及保护状态。浏览器资源票据关联本次用户会话；内容响应禁止缓存。 | Full and Range reads of single-file MinIO Parquet check current read access and protection for the same Meta DataItem. A browser resource ticket identifies the current user session; content responses are not cacheable.
// @Description 模型主文件及确认依赖须以当前普通用户 Bearer 核验完整组成和现行源许可，不接受 Resource Ticket 代替源授权。 | Model primaries and confirmed dependencies require the current User Bearer, complete composition and current source rules; resource tickets cannot replace source authorization.
// @Description Git 仅允许当前用户通过 Bearer 读取已扫描的单文件，读取属性和打开内容前分别核验同一引用的读取权。 | Git requires the current user Bearer for a scanned single file and checks the same ref before stat and open.
// @Description NFS FileGDB 内部成员须以当前普通用户 Bearer 在每次源读取前核验根 DataItem 的现行授权；不授予容器外路径读取权。 | NFS FileGDB members require the current User Bearer and a current root DataItem authorization check before each source read; paths outside the container are not authorized.
// @Description NFS TIFF／GeoTIFF／COG 的 single 主文件及 multi 成员流须提供 Range 与当前用户 Bearer；授权完整组成直接取 Meta 正式事实，仅允许读取其成员，读取源属性和打开字节流前分别核验整项读取权。 | NFS TIFF, GeoTIFF and COG single primaries and multi members require Range and the current User Bearer. The complete composition comes from formal Meta facts; only its members can be read, with whole-DataItem read authorization checked before stat and open.
// @Description NFS 格式尚未接入源读取授权时，在访问源存储前返回 403。 | NFS formats without source read authorization support return 403 before source storage access.
// @Tags Manager
// @Produce octet-stream
// @Param locator query string true "带 item_id 的存储数据项定位符 | Storage DataItem locator with item_id"
// @Param storage_ref query string true "存储内容引用 | Storage content reference"
// @Success 200 "存储内容流 | Storage content stream"
// @Success 206 "部分存储内容流 | Partial storage content stream"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 401 {object} map[string]interface{} "需要当前用户凭据 | Current User credential required"
// @Failure 403 {object} map[string]interface{} "无权访问 | Access denied"
// @Failure 416 {object} map[string]interface{} "Range 不可满足 | Range not satisfiable"
// @Failure 503 {object} map[string]interface{} "授权检查暂不可用 | Authorization check unavailable"
// @x-addp-auth-mode "resource_ticket"
// @x-addp-required-permissions ["manager.content.read"]
// @Router /storage-stream [get]
// @Security BearerAuth
func (h *ExplorerHandler) StorageStream(c *gin.Context) {
	tenantID := tenantIDFromContext(c)

	// locator 定位受保护的逻辑 DataItem，storage_ref 只选择其范围内的叶子。
	locatorURI := strings.TrimSpace(c.Query("locator"))
	storageRef := c.Query("storage_ref")

	if locatorURI == "" {
		missingLocator(c)
		return
	}
	if storageRef == "" {
		managerError(c, http.StatusBadRequest, manageri18n.MsgMissingParam)
		return
	}

	target, err := h.metadataService.ResolveStorageStreamTarget(c.Request.Context(), locatorURI, storageRef, tenantID)
	if err != nil {
		if err == service.ErrEngineAccessDenied || err == preview.ErrEngineAccessDenied {
			accessDeniedToEngine(c)
			return
		}
		if errors.Is(err, engineaccess.ErrUnavailable) {
			engineUnavailable(c)
			return
		}
		if errors.Is(err, service.ErrDownloadNotSupported) || strings.Contains(err.Error(), "locator") || strings.Contains(err.Error(), "storage_ref") {
			commonAPI.BadRequestError(c, err.Error())
			return
		}
		commonAPI.InternalServerError(c, err.Error())
		return
	}
	h.streamStorageTarget(c, target, tenantID)
}

func (h *ExplorerHandler) streamStorageTarget(c *gin.Context, target *service.StorageDataItem, tenantID *uint) {
	if target == nil {
		commonAPI.InternalServerError(c, "storage target is not available")
		return
	}
	credential := commonauth.CanonicalBearerToken(c.GetHeader("Authorization"))
	if target.EngineType == "git" || target.RequiresParquetContentRead() {
		commonAPI.NoStore(c)
	}
	if target.RequiresParquetContentRead() {
		credential = nativeResourceCredential(c)
	}
	if tenantID == nil {
		protectionRequired(c)
		return
	}
	now := time.Now().UTC()
	protectionErr := managerprotection.RequireUnmanagedDataItemDetailed(c.Request.Context(), h.protectionStore, *tenantID, target.ItemFingerprint, now)
	if protectionErr != nil && (!managerprotection.IsManagedReadUnsupported(protectionErr) ||
		!managerprotection.AllowOfflineModel3DPreview(h.protectionStore, *tenantID, target.ItemFingerprint, target.HasOfflineModel3DPreviewPolicy(), now)) {
		protectionRequired(c)
		return
	}

	// 获取 Range header
	rangeHeader := c.GetHeader("Range")

	logger.L().Info("存储内容流请求", "engine_id", target.EngineID, "storage_ref", target.StorageRef, "range", rangeHeader)

	principal, exists := commonauth.PrincipalFromGin(c)
	reader, contentLength, contentRange, contentType, err := h.metadataService.StreamStorageContent(
		c.Request.Context(),
		target,
		rangeHeader,
		tenantID,
		credential, exists && principal.Type == "user",
	)
	if err != nil {
		if writePreviewAuthorizationError(c, err) {
			return
		}
		if errors.Is(err, engineaccess.ErrUnavailable) {
			engineUnavailable(c)
			return
		}
		if err == service.ErrEngineAccessDenied || err == preview.ErrEngineAccessDenied {
			accessDeniedToEngine(c)
			return
		}
		if strings.Contains(err.Error(), "does not support storage streaming") {
			commonAPI.BadRequestError(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrInvalidRange) {
			commonAPI.ErrorResponse(c, http.StatusRequestedRangeNotSatisfiable, err.Error())
			return
		}
		logger.L().Error("存储内容流失败", "error", err)
		commonAPI.InternalServerError(c, err.Error())
		return
	}
	defer reader.Close()

	// 设置响应头
	c.Header("Content-Type", contentType)
	c.Header("Accept-Ranges", "bytes")
	c.Header("Content-Disposition", storageStreamContentDisposition(target.StorageRef, contentType))

	if contentRange != "" {
		// Range 请求返回 206 Partial Content
		c.Header("Content-Range", contentRange)
		c.Header("Content-Length", strconv.FormatInt(contentLength, 10))
		c.Status(http.StatusPartialContent)
	} else {
		// 完整请求返回 200 OK
		c.Header("Content-Length", strconv.FormatInt(contentLength, 10))
		c.Status(http.StatusOK)
	}

	// 流式传输
	_, err = io.Copy(c.Writer, reader)
	if err != nil {
		logger.L().Error("存储内容流传输失败", "error", err)
	}
}

// StorageAsset 传输多文件预览数据集中的单个受控资源，路径型 URL 用于解析 manifest 内的相对引用。
// GET /api/v1/manager/storage-assets/1/items/2/path/to/file
// @Summary 多文件预览资源传输 | Multi-file preview asset streaming
// @Description 以路径型 URL 传输 S3M 等多文件预览数据集中的单个资源，支持 manifest 相对路径解析与 Range 请求；资源仍通过存储引擎和租户权限校验。 | Stream one asset from a multi-file preview dataset with path-relative URL resolution and Range support; storage-engine and tenant authorization still apply.
// @Description 路径型请求读取 MinIO 单文件 Parquet 时，按存储流的同一 Meta DataItem 复核当前读取权。 | Path-style reads of single-file MinIO Parquet check current read access to the same Meta DataItem as the storage-stream route.
// @Description 模型资源仅限已批准完整组成中的精确成员，以当前普通用户 Bearer 每次重核；未准入的模型组成拒绝。 | Model assets must be exact members of the approved complete composition, rechecked for the current User Bearer on every request; unsupported model composition is denied.
// @Description NFS FileGDB 成员同样按当前普通用户的根 DataItem 授权检查，不能凭路径型 URL 绕过整项授权。 | NFS FileGDB members require the current User's root DataItem authorization; path-style URLs cannot bypass whole-item authorization.
// @Description NFS 格式尚未接入源读取授权时，在访问源存储前返回 403。 | NFS formats without source read authorization support return 403 before source storage access.
// @Tags Manager
// @Produce octet-stream
// @Param engine_id path int true "存储引擎ID | Engine ID"
// @Param item_id path int true "Meta DataItem ID"
// @Param storage_ref path string true "存储内容引用 | Storage content reference"
// @Success 200 "存储内容流 | Storage content stream"
// @Success 206 "部分存储内容流 | Partial storage content stream"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 401 {object} map[string]interface{} "需要当前用户凭据 | Current User credential required"
// @Failure 403 {object} map[string]interface{} "无权访问 | Access denied"
// @Failure 416 {object} map[string]interface{} "Range 不可满足 | Range not satisfiable"
// @Failure 503 {object} map[string]interface{} "授权检查暂不可用 | Authorization check unavailable"
// @x-addp-auth-mode "resource_ticket"
// @x-addp-required-permissions ["manager.content.read"]
// @Router /storage-assets/{engine_id}/items/{item_id}/{storage_ref} [get]
// @Security BearerAuth
func (h *ExplorerHandler) StorageAsset(c *gin.Context) {
	engineIDValue, err := strconv.ParseUint(c.Param("engine_id"), 10, 32)
	if err != nil || engineIDValue == 0 {
		invalidEngineID(c)
		return
	}
	itemIDValue, err := strconv.ParseUint(c.Param("item_id"), 10, 32)
	if err != nil || itemIDValue == 0 {
		managerError(c, http.StatusBadRequest, manageri18n.MsgInvalidParam)
		return
	}
	tenantID := tenantIDFromContext(c)
	target, err := h.metadataService.ResolveStorageAssetTarget(c.Request.Context(), uint(engineIDValue), uint(itemIDValue), strings.TrimPrefix(c.Param("storage_ref"), "/"), tenantID)
	if err != nil {
		if err == service.ErrEngineAccessDenied || err == preview.ErrEngineAccessDenied {
			accessDeniedToEngine(c)
			return
		}
		if errors.Is(err, engineaccess.ErrUnavailable) {
			engineUnavailable(c)
			return
		}
		if errors.Is(err, service.ErrDownloadNotSupported) {
			commonAPI.BadRequestError(c, err.Error())
			return
		}
		commonAPI.InternalServerError(c, err.Error())
		return
	}
	h.streamStorageTarget(c, target, tenantID)
}

func attachmentContentDisposition(fileName string) string {
	if fileName == "" || fileName == "." || fileName == "/" {
		fileName = "download"
	}
	return mime.FormatMediaType("attachment", map[string]string{"filename": fileName})
}

func storageStreamContentDisposition(storageRef, contentType string) string {
	filename := path.Base(storageRef)
	if filename == "." || filename == "/" || filename == "" {
		filename = "download"
	}
	disposition := "attachment"
	if streamContentTypeIsInline(contentType) {
		disposition = "inline"
	}
	return fmt.Sprintf("%s; filename=%q", disposition, filename)
}

func streamContentTypeIsInline(contentType string) bool {
	normalized := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch normalized {
	case "application/pdf":
		return true
	default:
		return strings.HasPrefix(normalized, "image/") ||
			strings.HasPrefix(normalized, "video/") ||
			strings.HasPrefix(normalized, "audio/") ||
			strings.HasPrefix(normalized, "text/")
	}
}

func writeObjectPreviewVisibilityError(c *gin.Context, err error) {
	if writePreviewAuthorizationError(c, err) || writeCatalogPreviewError(c, err) {
		return
	}
	// Never expose a dependency error or the prepared internal Meta record.
	writePreviewAuthorizationError(c, commonClient.ErrMetadataQueryUnavailable)
}
