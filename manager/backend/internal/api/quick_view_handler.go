package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	commonJSON "github.com/addp/common/jsonmap"
	commonauth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	commonSpatial "github.com/addp/common/spatial"
	manageri18n "github.com/addp/manager/i18n"
	"github.com/addp/manager/internal/engineaccess"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/preview"
	managerprotection "github.com/addp/manager/internal/protection"
	"github.com/addp/manager/internal/repository"
	"github.com/addp/manager/internal/service"
	"github.com/gin-gonic/gin"
	geomGeoJSON "github.com/twpayne/go-geom/encoding/geojson"
)

func quickViewError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrQuickViewRecordNotFound):
		managerError(c, http.StatusNotFound, manageri18n.MsgQuickViewRecordNotFound)
	case errors.Is(err, service.ErrQuickViewInvalidPreferredMode):
		managerError(c, http.StatusBadRequest, manageri18n.MsgQuickViewInvalidMode)
	case errors.Is(err, service.ErrQuickViewGeometryColumnNotFound):
		managerError(c, http.StatusBadRequest, manageri18n.MsgQuickViewGeometryMissing)
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}

func quickViewLocatorError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, engineaccess.ErrUnavailable):
		engineUnavailable(c)
	case errors.Is(err, preview.ErrEngineAccessDenied), errors.Is(err, service.ErrEngineAccessDenied):
		accessDeniedToEngine(c)
	case errors.Is(err, preview.ErrPreviewRequiresScannedMeta):
		managerError(c, http.StatusNotFound, manageri18n.MsgMetaScanRequired)
	case errors.Is(err, preview.ErrFlatGeobufGeometryColumnRequired):
		managerError(c, http.StatusBadRequest, manageri18n.MsgQuickViewGeometryMissing)
	default:
		quickViewError(c, err)
	}
}

func quickViewActionLocatorError(c *gin.Context, err error) {
	if errors.Is(err, preview.ErrEngineLifecycleConflict) {
		c.JSON(http.StatusConflict, gin.H{
			"error":      commoni18n.T(c, manageri18n.MsgEngineLifecycleConflict),
			"error_code": "engine_lifecycle_conflict",
		})
		return
	}
	quickViewLocatorError(c, err)
}

type QuickViewHandler struct {
	objectPreviewChecker       objectPreviewVisibilityChecker
	parquetContentChecker      engineaccess.ParquetContentChecker
	protectionStore            managerprotection.UnmanagedDataItemGate
	service                    *service.QuickViewService
	previewResolver            *preview.PreviewResolver
	mvtService                 *service.UnifiedMVTService
	tileCacheTaskSvc           *service.TileCacheTaskService
	vectorMaterializedTaskSvc  *service.VectorMaterializedViewTaskService
	rasterCOGTaskSvc           *service.RasterCOGTaskService
	model3DGLBTaskSvc          *service.Model3DGLBTaskService
	gaussianSplatKSplatTaskSvc *service.GaussianSplatKSplatTaskService
	pointCloudCOPCTaskSvc      *service.PointCloudCOPCTaskService
	model3DTilesTaskSvc        *service.Model3DTilesTaskService
	pptxPDFTaskSvc             *service.PPTXPDFTaskService
	taskDefinitionRepo         *repository.TaskDefinitionRepository
	notifyExecutionEnqueued    func()
}

func (h *QuickViewHandler) SetObjectPreviewChecker(checker objectPreviewVisibilityChecker) {
	h.objectPreviewChecker = checker
}

func NewQuickViewHandler(service *service.QuickViewService, previewResolver *preview.PreviewResolver, mvtService *service.UnifiedMVTService) *QuickViewHandler {
	return &QuickViewHandler{service: service, previewResolver: previewResolver, mvtService: mvtService}
}

func (h *QuickViewHandler) SetTileCacheTaskService(tileCacheTaskSvc *service.TileCacheTaskService) {
	h.tileCacheTaskSvc = tileCacheTaskSvc
}

func (h *QuickViewHandler) SetVectorMaterializedViewTaskService(taskSvc *service.VectorMaterializedViewTaskService) {
	h.vectorMaterializedTaskSvc = taskSvc
}

func (h *QuickViewHandler) SetArtifactTaskServices(rasterCOGTaskSvc *service.RasterCOGTaskService, model3DGLBTaskSvc *service.Model3DGLBTaskService, gaussianSplatKSplatTaskSvc *service.GaussianSplatKSplatTaskService, pointCloudCOPCTaskSvc *service.PointCloudCOPCTaskService, model3DTilesTaskSvc *service.Model3DTilesTaskService) {
	h.rasterCOGTaskSvc = rasterCOGTaskSvc
	h.model3DGLBTaskSvc = model3DGLBTaskSvc
	h.gaussianSplatKSplatTaskSvc = gaussianSplatKSplatTaskSvc
	h.pointCloudCOPCTaskSvc = pointCloudCOPCTaskSvc
	h.model3DTilesTaskSvc = model3DTilesTaskSvc
}

func (h *QuickViewHandler) SetPPTXPDFTaskService(taskSvc *service.PPTXPDFTaskService) {
	h.pptxPDFTaskSvc = taskSvc
}

func (h *QuickViewHandler) SetTaskDefinitionRepository(repo *repository.TaskDefinitionRepository) {
	h.taskDefinitionRepo = repo
}

func (h *QuickViewHandler) SetExecutionEnqueueNotifier(notify func()) {
	h.notifyExecutionEnqueued = notify
}

type UpdatePreferredModeRequest struct {
	Locator       string `json:"locator" binding:"required"`
	PreferredMode string `json:"preferred_mode" binding:"required,oneof=basic_preview map_quick_view"`
}

type UpdatePreviewStateRequest struct {
	Locator   string               `json:"locator" binding:"required"`
	ViewState commonModels.JSONMap `json:"view_state" binding:"required"`
}

func requirePreviewStateUser(c *gin.Context) uint {
	userID := userIDValue(c)
	if userID == 0 {
		commonapi.ForbiddenError(c, commoni18n.T(c, commoni18n.MsgForbidden))
	}
	return userID
}

// GetPreviewStateByLocator 获取 locator 的用户预览状态
// @Summary 获取 locator 预览状态 | Get locator preview state
// @Description 按 Resource Locator 返回当前租户内当前用户的预览模式和交互设置，包括地图视口、三维相机和表格可见字段。 | Return the current tenant user’s preview mode and interaction settings by Resource Locator, including map viewport, 3D camera and visible table columns.
// @Tags Manager
// @Produce json
// @Param locator query string true "资源定位符URI | Resource locator URI"
// @Success 200 {object} models.PreviewState "预览状态 | Preview state"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 403 {object} map[string]interface{} "当前身份不是租户用户 | Tenant user identity required"
// @Failure 404 {object} map[string]interface{} "资源不存在 | Resource not found"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["manager.data_item.read"]
// @Router /preview-state [get]
// @Security BearerAuth
func (h *QuickViewHandler) GetPreviewStateByLocator(c *gin.Context) {
	commonapi.NoStore(c)
	userID := requirePreviewStateUser(c)
	if userID == 0 {
		return
	}
	locator := strings.TrimSpace(c.Query("locator"))
	if locator == "" {
		missingLocator(c)
		return
	}
	source, err := h.quickViewSourceForLocator(c.Request.Context(), tenantIDFromContext(c), locator)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	state, err := h.service.GetPreference(c.Request.Context(), source.Identity, userID)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	c.JSON(http.StatusOK, state)
}

type ExecuteQuickViewActionRequest struct {
	RasterMessage        string            `json:"raster_message,omitempty"` // GRIB 消息编号 | GRIB message name
	Locator              string            `json:"locator" binding:"required"`
	Action               string            `json:"action" binding:"required"`
	ExistingResultAction string            `json:"existing_result_action,omitempty" enums:"overwrite"`
	SourceUnit           string            `json:"source_unit,omitempty" enums:"mm,cm,m,km,in,ft,mi"` // MAX 原始单位，缺省米 | MAX source unit, defaults to metres
	TextureFiles         map[string]string `json:"texture_files,omitempty"`                           // MAX bitmap 引用到模型目录内图片相对路径 | MAX bitmap references mapped to image paths relative to the model directory
}

type ExecuteQuickViewActionResponse struct {
	Action      string `json:"action"`
	TaskType    string `json:"task_type"`
	TaskID      uint   `json:"task_id"`
	ExecutionID string `json:"execution_id"`
	Status      string `json:"status"`
}

type RebindManagedQuickViewTaskRequest struct {
	Version uint   `json:"version" binding:"required"`
	Locator string `json:"locator" binding:"required"`
}

type RebindManagedQuickViewTaskResponse struct {
	TaskType       string `json:"task_type"`
	TaskID         uint   `json:"task_id"`
	ReplacedTaskID uint   `json:"replaced_task_id"`
}

// GetQuickViewCapabilityByLocator 获取 locator 快显能力
// @Description NFS TIFF按原用户当前System裁决返回：不可见404，仅元数据为metadata_only最小能力且不返回内容事实；完整结果交付前重核 | NFS TIFF checks current original-user System visibility: hidden targets return 404, metadata_only contains no content facts, full results recheck current access
// @Summary 获取 locator 快显能力 | Get locator quick view capability
// @Description 以 Resource Locator 返回快显能力状态及当前租户内当前用户的预览偏好。快显判断基于 ADDP engine、datatype、format 和 spatial capabilities，不以数据库 schema/table 为主身份。 | Return quick view capability and the current tenant user’s preview preferences by Resource Locator. Capability is based on ADDP engine, datatype, format, and spatial capabilities rather than database schema/table identity.
// @Description 源事实来自当前租户的扫描元数据，不通过数据预览补齐；缺失几何、坐标系或记录数时不猜测。 | Source facts come from scanned metadata of the current tenant, without preview sampling or guessing missing geometry, CRS or row counts.
// @Description TIFF 缺少空间范围、明确坐标系或完整文件版本时不返回 generate_raster_cog。需生成时分别提示 missing_spatial_extent、missing_crs、missing_tiff_content_versions。 | TIFF generation requires extent, declared CRS and complete file versions. When generation is needed, missing facts yield missing_spatial_extent, missing_crs or missing_tiff_content_versions.
// @Description FTP 的 GLB 生成动作适用于 IFC／3DS／DAE／OBJ；使用 System 实际引擎类型判断，不接受调用者自报类型，也不以 Grant 是否存在决定能力。 | FTP GLB generation actions apply to IFC/3DS/DAE/OBJ, using the actual System engine type rather than caller labels or Grant availability.
// @Tags Manager
// @Produce json
// @Param locator query string true "资源定位符URI | Resource locator URI"
// @Param raster_message query string false "GRIB 消息编号 | GRIB message name"
// @Success 200 {object} service.QuickViewCapability "快显能力状态 | Quick view capability state"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 401 {object} map[string]interface{} "身份凭据无效 | Invalid credentials"
// @Failure 403 {object} map[string]interface{} "无权访问 | Access denied"
// @Failure 404 {object} map[string]interface{} "资源不存在 | Resource not found"
// @Failure 503 {object} map[string]interface{} "授权检查暂不可用 | Authorization check unavailable"
// @Failure 500 {object} map[string]interface{} "服务器内部错误 | Internal server error"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["manager.data_item.read"]
// @Router /quick-view/capability [get]
// @Security BearerAuth
func (h *QuickViewHandler) GetQuickViewCapabilityByLocator(c *gin.Context) {
	commonapi.NoStore(c)
	locator := strings.TrimSpace(c.Query("locator"))
	if locator == "" {
		missingLocator(c)
		return
	}
	tenant := tenantIDFromContext(c)
	req, err := h.quickViewRequestForLocator(c.Request.Context(), tenant, locator)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	req.RasterMessage = c.Query("raster_message")
	if req.RasterMessage != "" && quickViewSourceFromMeta(req).Raster == nil {
		managerError(c, http.StatusBadRequest, manageri18n.MsgGridSliceInvalid)
		return
	}
	restricted := req.RequiresObjectPreviewVisibility() || req.RasterMessage != ""
	if restricted {
		readable, err := checkObjectPreviewVisibility(c, req, h.objectPreviewChecker)
		if err != nil {
			writeObjectPreviewVisibilityError(c, err)
			return
		}
		if !readable {
			c.JSON(http.StatusOK, metadataOnlyQuickViewCapability(req))
			return
		}
	}
	capability, err := h.quickViewCapabilityForRequest(c.Request.Context(), tenant, req, userIDValue(c))
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	if restricted {
		readable, err := checkObjectPreviewVisibility(c, req, h.objectPreviewChecker)
		if err != nil {
			writeObjectPreviewVisibilityError(c, err)
			return
		}
		if !readable {
			capability = metadataOnlyQuickViewCapability(req)
		}
	}
	c.JSON(http.StatusOK, capability)
}

// Construct the metadata projection without building source/derived content facts.
func metadataOnlyQuickViewCapability(req *preview.PreviewResolverRequest) *service.QuickViewCapability {
	capability := &service.QuickViewCapability{TenantID: *req.TenantID, Locator: req.Locator.ToURI(),
		ItemFingerprint: req.ItemFingerprint, SourceEngineID: req.Engine.ID,
		PreferredMode: "basic_preview", RecommendedMode: "basic_preview", ActiveMode: "basic_preview",
		AvailableActions: []string{}, Status: "metadata_only"}
	if quickViewSourceFromMeta(req).Raster != nil {
		capability.SourceKind = service.QuickViewSourceKindRaster
	}
	return capability
}

// ExecuteQuickViewAction 执行 locator 快显动作
// @Summary 执行 locator 快显动作 | Execute locator quick view action
// @Description 前端提交 Resource Locator、后端 capability 返回的 action，以及可选的 MAX 源单位 source_unit（缺省米）和外部贴图声明 texture_files。后端基于同一份快显能力事实创建并执行对应任务，支持生成矢量瓦片缓存、栅格 COG、三维模型 GLB、3D Tiles、S3M、3DGS KSplat、点云 COPC 和 PPTX 静态 PDF 快显。 | Execute a backend-declared quick view action by Resource Locator; optional MAX source_unit defaults to metres and texture_files declares external images. The backend creates and executes the corresponding task from capability facts, including PPTX static PDF generation.
// @Description FTP／NFS／MinIO 的 IFC／3DS／DAE／OBJ 生成还须由 System 按当前 User 核验 manager.data_item.read 和精确文件组成；失败不可领取，不借用机器或创建人来源。 | FTP/NFS/MinIO IFC/3DS/DAE/OBJ generation additionally requires System to verify current User manager.data_item.read and the exact file composition; failed authorization cannot be claimed or replaced with machine/creator identity.
// @Description TIFF／ENVI 的 COG 生成为当前人员发起的手工执行；TIFF 须具备 Meta 深扫的完整组件版本，并按 Meta 正式组成与当前读取权签发执行授权。 | TIFF/ENVI COG generation requires a manual execution initiated by the current Human. TIFF requires complete component versions from a Meta deep scan; execution authorization binds the formal Meta composition and current source read rights.
// @Description TIFF 缺少空间范围、明确坐标系或完整组件版本时不提供生成动作，提交返回 409 和 tiff_metadata_incomplete。 | TIFF generation is unavailable without an extent, a declared CRS or complete component versions. Submission returns 409 with tiff_metadata_incomplete.
// @Description GLB 来源组成不完整返回409与error_code=source_composition_incomplete，提示重新扫描目录；源读取授权未通过返回403与error_code=source_authorization_required。error为按请求语言翻译的安全提示，不返回内部授权或转换错误。 | Incomplete GLB source composition returns 409 with error_code=source_composition_incomplete and requires a directory rescan; failed source read authorization returns 403 with error_code=source_authorization_required. The error text is localized and excludes internal authorization or conversion details.
// @Tags Manager
// @Accept json
// @Produce json
// @Param body body ExecuteQuickViewActionRequest true "快显动作请求 | Quick view action request"
// @Success 202 {object} ExecuteQuickViewActionResponse "已提交执行 | Execution submitted"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 401 {object} map[string]interface{} "当前用户凭据失效 | Current User credential rejected"
// @Failure 403 {object} map[string]interface{} "功能权限不足或源数据读取授权未通过 | Functional permission or source data read authorization denied"
// @Failure 404 {object} map[string]interface{} "资源不存在 | Resource not found"
// @Failure 409 {object} map[string]interface{} "来源引擎生命周期冲突（engine_lifecycle_conflict）、成果清理未收口（manager_cleanup_unresolved）、源文件组成不完整、已有活动执行或缺少已有结果动作 | Source engine lifecycle conflict (engine_lifecycle_conflict), unresolved artifact cleanup (manager_cleanup_unresolved), incomplete source composition, active execution or existing result action required"
// @Failure 500 {object} map[string]interface{} "服务器内部错误 | Internal server error"
// @Failure 503 {object} map[string]interface{} "来源引擎不可用 | Source engine unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["manager.derived_artifact.create"]
// @x-addp-conditional-permissions ["manager.data_item.read"]
// @Router /quick-view/actions [post]
// @Security BearerAuth
func (h *QuickViewHandler) ExecuteQuickViewAction(c *gin.Context) {
	var req ExecuteQuickViewActionRequest
	if err := commonapi.BindOptionalJSONStrict(c, &req); err != nil {
		managerErrorWithDetail(c, http.StatusBadRequest, manageri18n.MsgInvalidRequestBody, err.Error())
		return
	}
	locator := strings.TrimSpace(req.Locator)
	if locator == "" {
		missingLocator(c)
		return
	}
	action := strings.TrimSpace(req.Action)
	if action == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "quick view action is required"})
		return
	}
	overwriteExistingResult, err := existingResultActionAllowsOverwrite(req.ExistingResultAction)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := service.ValidateMAXSourceUnit(req.SourceUnit); err != nil {
		managerErrorWithDetail(c, http.StatusBadRequest, manageri18n.MsgInvalidRequestBody, err.Error())
		return
	}
	model3DOptions := commonModels.JSONMap{}
	if req.SourceUnit != "" {
		model3DOptions["source_unit"] = req.SourceUnit
	}
	if len(req.TextureFiles) > 0 {
		textures := commonModels.JSONMap{}
		for reference, relativePath := range req.TextureFiles {
			textures[reference] = relativePath
		}
		if err := service.ValidateMAXTextureFiles(textures); err != nil {
			managerErrorWithDetail(c, http.StatusBadRequest, manageri18n.MsgInvalidRequestBody, err.Error())
			return
		}
		model3DOptions["texture_files"] = textures
	}

	ctx := c.Request.Context()
	if action == service.QuickViewActionGenerateModel3DGLB || action == service.QuickViewActionGenerateRasterCOG {
		facts, _ := commonauth.AuthContextFromGin(c)
		ctx = commonExecution.WithUserOrigin(ctx, facts)
		// Validate before creating or reusing a task definition. Execute freezes
		// the same origin again on the actual execution before persistence.
		if err := commonExecution.ApplyUserOrigin(ctx, &commonExecution.TaskExecution{TenantID: int(tenantIDValue(c))}); err != nil {
			commonapi.ForbiddenError(c, commoni18n.T(c, commoni18n.MsgForbidden))
			return
		}
	}
	tenantID := tenantIDFromContext(c)
	lookup, err := h.quickViewRequestForLocator(ctx, tenantID, locator)
	if err != nil {
		quickViewActionLocatorError(c, err)
		return
	}
	lookup.RasterMessage = req.RasterMessage
	source := quickViewSourceFromMeta(lookup)
	if req.RasterMessage != "" {
		if action != service.QuickViewActionGenerateRasterCOG || source.Raster == nil {
			managerError(c, http.StatusBadRequest, manageri18n.MsgGridSliceInvalid)
			return
		}
		if !commonauth.HasAllRolePermissions(c, "manager.content.read") {
			commonapi.ForbiddenError(c, commoni18n.T(c, commoni18n.MsgForbidden))
			return
		}
		readable, err := checkObjectPreviewVisibility(c, lookup, h.objectPreviewChecker)
		if err != nil {
			writeObjectPreviewVisibilityError(c, err)
			return
		}
		if !readable {
			accessDeniedToEngine(c)
			return
		}
	}
	capability, err := h.quickViewCapabilityForRequest(ctx, tenantID, lookup, 0)
	if err != nil {
		quickViewActionLocatorError(c, err)
		return
	}
	if action == service.QuickViewActionGenerateRasterCOG && source.Raster.TIFFCOGUnavailableReason() != "" {
		quickViewSourceError(c, service.ErrTIFFMetadataIncomplete)
		return
	}
	if !quickViewCapabilityHasAction(capability, action) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "quick view action is not available for this locator"})
		return
	}

	userID := userIDValue(c)
	if (req.SourceUnit != "" || len(req.TextureFiles) > 0) && (action != service.QuickViewActionGenerateModel3DGLB || source.Model3D == nil || source.Model3D.Format != "max") {
		managerErrorWithDetail(c, http.StatusBadRequest, manageri18n.MsgInvalidRequestBody, "source_unit and texture_files are only supported for MAX GLB generation")
		return
	}
	taskType, taskID, err := h.createQuickViewTask(ctx, userID, action, capability, source, model3DOptions)
	var executionID string
	if err == nil {
		executionID, err = h.executeQuickViewTask(ctx, taskType, taskID, capability.TenantID, overwriteExistingResult, commonauth.CanonicalBearerToken(c.GetHeader("Authorization")))
	}
	if err != nil {
		if errors.Is(err, commonClient.ErrManagerPreviewCredentialRejected) {
			managerError(c, http.StatusUnauthorized, commoni18n.MsgUnauthorized)
			return
		}
		if writePreviewAuthorizationError(c, err) || quickViewSourceError(c, err) {
			return
		}
		if errors.Is(err, commonapi.ErrForbidden) {
			commonapi.ForbiddenError(c, commoni18n.T(c, commoni18n.MsgForbidden))
			return
		}
		if errors.Is(err, engineaccess.ErrUnavailable) {
			engineUnavailable(c)
			return
		}
		if errors.Is(err, service.ErrExistingResultActionRequired) {
			c.JSON(http.StatusConflict, gin.H{
				"error": commoni18n.T(c, manageri18n.MsgExistingResultActionRequired),
				"code":  existingResultActionRequiredCode,
			})
			return
		}
		if errors.Is(err, service.ErrModel3DTilesTaskExecutionBusy) {
			c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, manageri18n.MsgModel3DTilesExecutionBusy)})
			return
		}
		if errors.Is(err, repository.ErrArtifactGenerationCleanupUnresolved) {
			c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, manageri18n.MsgCleanupUnresolved), "error_code": "manager_cleanup_unresolved"})
			return
		}
		if errors.Is(err, service.ErrTaskExecutionBusy) {
			c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, manageri18n.MsgTaskExecutionBusy)})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if h.notifyExecutionEnqueued != nil {
		h.notifyExecutionEnqueued()
	}
	c.JSON(http.StatusAccepted, ExecuteQuickViewActionResponse{
		Action:      action,
		TaskType:    taskType,
		TaskID:      taskID,
		ExecutionID: executionID,
		Status:      commonExecution.ExecutionStatusPending,
	})
}

// RebindManagedQuickViewTask 重新绑定失效受管快显任务的源资源
// @Summary 重新绑定受管快显任务源资源 | Rebind a managed quick view task source
// @Description 只接受失效任务的当前版本与新 Resource Locator。Manager 按原任务类型和产物变体重新校验快显能力、生成规范配置并恢复资源绑定；本操作不创建 execution。 | Accept the current version of a missing task and a new Resource Locator. Manager validates capability for the original task type and artifact variant, rebuilds canonical configuration and restores resource bindings without creating an execution.
// @Tags Manager
// @Accept json
// @Produce json
// @Param task_type path string true "任务类型 | Task type"
// @Param id path int true "失效任务 ID | Missing task ID"
// @Param body body RebindManagedQuickViewTaskRequest true "源资源重绑请求 | Source rebind request"
// @Success 200 {object} RebindManagedQuickViewTaskResponse "重绑后的规范任务 | Canonical rebound task"
// @Failure 400 {object} map[string]interface{} "参数或源能力不匹配 | Invalid request or unsupported source capability"
// @Failure 404 {object} map[string]interface{} "任务或资源不存在 | Task or resource not found"
// @Failure 409 {object} map[string]interface{} "版本冲突或任务绑定仍有效 | Version conflict or task binding is still active"
// @Failure 500 {object} map[string]interface{} "服务器内部错误 | Internal server error"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["manager.data_item.read","manager.derived_artifact.update"]
// @Router /tasks/{task_type}/{id}/rebind [post]
// @Security BearerAuth
func (h *QuickViewHandler) RebindManagedQuickViewTask(c *gin.Context) {
	if h.taskDefinitionRepo == nil {
		managerError(c, http.StatusServiceUnavailable, manageri18n.MsgTaskRebindUnavailable)
		return
	}
	taskType := strings.TrimSpace(c.Param("task_type"))
	if repository.ManagerDerivedTaskCategory(taskType) != models.TaskCategoryManagedQuickView {
		managerError(c, http.StatusBadRequest, manageri18n.MsgTaskRebindUnsupportedType)
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		managerError(c, http.StatusBadRequest, manageri18n.MsgInvalidTaskID)
		return
	}
	var req RebindManagedQuickViewTaskRequest
	if err := commonapi.BindOptionalJSONStrict(c, &req); err != nil {
		managerErrorWithDetail(c, http.StatusBadRequest, manageri18n.MsgInvalidRequestBody, err.Error())
		return
	}
	req.Locator = strings.TrimSpace(req.Locator)
	if req.Version == 0 || req.Locator == "" {
		managerError(c, http.StatusBadRequest, manageri18n.MsgTaskRebindInvalidRequest)
		return
	}

	tenantID := tenantIDValue(c)
	task, err := h.taskDefinitionRepo.Get(c.Request.Context(), tenantID, taskType, uint(id))
	if err != nil {
		managerErrorWithDetail(c, http.StatusInternalServerError, manageri18n.MsgTaskRebindFailed, err.Error())
		return
	}
	if task == nil {
		managerError(c, http.StatusNotFound, manageri18n.MsgTaskNotFound)
		return
	}
	if task.Version != req.Version {
		c.JSON(http.StatusConflict, gin.H{
			"error":           commoni18n.T(c, manageri18n.MsgTaskVersionConflict),
			"code":            "version_conflict",
			"current_version": task.Version,
		})
		return
	}
	if task.BindingStatus != models.TaskBindingStatusMissing {
		managerError(c, http.StatusConflict, manageri18n.MsgTaskBindingStillActive)
		return
	}
	action, err := managedQuickViewActionForTask(task)
	if err != nil {
		managerErrorWithDetail(c, http.StatusBadRequest, manageri18n.MsgTaskRebindUnsupportedType, err.Error())
		return
	}
	capability, err := h.quickViewCapabilityForLocator(c.Request.Context(), &tenantID, req.Locator)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	source, err := h.quickViewSourceForLocator(c.Request.Context(), &tenantID, req.Locator)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	createdTaskType, replacementID, err := h.createQuickViewTask(c.Request.Context(), userIDValue(c), action, capability, source, nil)
	if err != nil {
		managerErrorWithDetail(c, http.StatusBadRequest, manageri18n.MsgTaskRebindFailed, err.Error())
		return
	}
	if createdTaskType != taskType {
		managerError(c, http.StatusBadRequest, manageri18n.MsgTaskRebindCapabilityMismatch)
		return
	}
	if err := h.taskDefinitionRepo.RetireMissingTask(c.Request.Context(), tenantID, taskType, task.ID, req.Version, replacementID); err != nil {
		switch {
		case errors.Is(err, repository.ErrTaskDefinitionVersionConflict):
			managerError(c, http.StatusConflict, manageri18n.MsgTaskVersionConflict)
		case errors.Is(err, repository.ErrTaskBindingNotMissing):
			managerError(c, http.StatusConflict, manageri18n.MsgTaskBindingStillActive)
		case errors.Is(err, repository.ErrTaskDefinitionNotFound):
			managerError(c, http.StatusNotFound, manageri18n.MsgTaskNotFound)
		default:
			managerErrorWithDetail(c, http.StatusInternalServerError, manageri18n.MsgTaskRebindFailed, err.Error())
		}
		return
	}
	c.JSON(http.StatusOK, RebindManagedQuickViewTaskResponse{
		TaskType: taskType, TaskID: replacementID, ReplacedTaskID: task.ID,
	})
}

func managedQuickViewActionForTask(task *models.TaskDefinition) (string, error) {
	if task == nil {
		return "", errors.New("task is required")
	}
	switch task.TaskType {
	case commonExecution.TaskTypeVectorTileCacheGeneration:
		return service.QuickViewActionGenerateTileCache, nil
	case commonExecution.TaskTypeVectorMaterializedViewGeneration:
		return service.QuickViewActionGenerateVectorMaterialized, nil
	case commonExecution.TaskTypeRasterCOGGeneration:
		return service.QuickViewActionGenerateRasterCOG, nil
	case commonExecution.TaskTypeModel3DGLBGeneration:
		return service.QuickViewActionGenerateModel3DGLB, nil
	case commonExecution.TaskTypeGaussianSplatKSplatGeneration:
		return service.QuickViewActionGenerateGaussianSplatKSplat, nil
	case commonExecution.TaskTypePointCloudCOPCGeneration:
		return service.QuickViewActionGeneratePointCloudCOPC, nil
	case commonExecution.TaskTypePPTXPDFGeneration:
		return service.QuickViewActionGeneratePPTXPDF, nil
	case commonExecution.TaskTypeModel3DTilesGeneration:
		switch stringFromConfig(task.Config["target_format"]) {
		case models.Model3DTilesTargetFormat3DTiles:
			return service.QuickViewActionGenerateModel3D3DTiles, nil
		case models.Model3DTilesTargetFormatS3M:
			return service.QuickViewActionGenerateModel3DS3M, nil
		default:
			return "", errors.New("model3d tiles task target_format is invalid")
		}
	default:
		return "", fmt.Errorf("unsupported managed quick view task type: %s", task.TaskType)
	}
}

// UpdatePreferredModeByLocator 更新 locator 预览模式偏好
// @Summary 更新 locator 预览模式偏好 | Update locator preferred preview mode
// @Description 按 Resource Locator 更新当前租户内当前用户的显示偏好：basic_preview 或 map_quick_view | Update the current tenant user’s preferred display mode by Resource Locator: basic_preview or map_quick_view
// @Tags Manager
// @Accept json
// @Produce json
// @Param body body UpdatePreferredModeRequest true "显示模式配置 | Display mode configuration"
// @Success 200 {object} map[string]interface{} "更新成功 | Updated successfully"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 403 {object} map[string]interface{} "当前身份不是租户用户 | Tenant user identity required"
// @Failure 404 {object} map[string]interface{} "资源不存在 | Resource not found"
// @x-addp-auth-mode "self"
// @Router /preview-state/preferred-mode [patch]
// @Security BearerAuth
func (h *QuickViewHandler) UpdatePreferredModeByLocator(c *gin.Context) {
	userID := requirePreviewStateUser(c)
	if userID == 0 {
		return
	}
	var req UpdatePreferredModeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		managerErrorWithDetail(c, http.StatusBadRequest, manageri18n.MsgInvalidRequestBody, err.Error())
		return
	}
	locator := strings.TrimSpace(req.Locator)
	if locator == "" {
		missingLocator(c)
		return
	}
	tenantID := tenantIDFromContext(c)
	capability, err := h.quickViewCapabilityForLocator(c.Request.Context(), tenantID, locator)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	identity := service.QuickViewIdentity{
		TenantID:        capability.TenantID,
		Locator:         capability.Locator,
		ItemFingerprint: capability.ItemFingerprint,
	}
	if err := h.service.UpdatePreferredModeByIdentity(c.Request.Context(), identity, userID, req.PreferredMode, func(ctx context.Context) (*service.QuickViewCapability, error) {
		return capability, nil
	}); err != nil {
		quickViewLocatorError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message":        "Preferred mode updated successfully",
		"preferred_mode": req.PreferredMode,
	})
}

// UpdateViewStateByLocator 更新 locator 预览交互状态
// @Summary 更新 locator 预览交互状态 | Update locator preview state
// @Description 按 Resource Locator 更新当前租户内当前用户的预览交互状态。首次保存沿用快显能力计算的默认模式；已有模式偏好不被交互状态覆盖。view_state 顶层按 basic_preview / quick_view 区分显示模式，模式内按 map / scene_3d / table 等区分渲染域，basic_preview.grid 为 NetCDF 切片设置。 | Update the current tenant user’s interaction state by Resource Locator. The initial mode follows Quick View Capability; existing mode preferences are preserved. view_state is grouped by display mode basic_preview / quick_view, then by render domain including map, scene_3d and table; basic_preview.grid holds NetCDF slice settings.
// @Tags Manager
// @Accept json
// @Produce json
// @Param body body UpdatePreviewStateRequest true "预览交互状态 | Preview state"
// @Success 200 {object} map[string]interface{} "更新成功 | Updated successfully"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 403 {object} map[string]interface{} "当前身份不是租户用户 | Tenant user identity required"
// @Failure 404 {object} map[string]interface{} "资源不存在 | Resource not found"
// @x-addp-auth-mode "self"
// @Router /preview-state/view-state [patch]
// @Security BearerAuth
func (h *QuickViewHandler) UpdateViewStateByLocator(c *gin.Context) {
	userID := requirePreviewStateUser(c)
	if userID == 0 {
		return
	}
	var req UpdatePreviewStateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		managerErrorWithDetail(c, http.StatusBadRequest, manageri18n.MsgInvalidRequestBody, err.Error())
		return
	}
	locator := strings.TrimSpace(req.Locator)
	if locator == "" {
		missingLocator(c)
		return
	}
	tenantID := tenantIDFromContext(c)
	source, err := h.quickViewSourceForLocator(c.Request.Context(), tenantID, locator)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	if err := h.service.UpdateViewStateByIdentity(c.Request.Context(), source.Identity, userID, req.ViewState, func(ctx context.Context) (*service.QuickViewCapability, error) {
		return h.service.BuildCapabilityFromSource(ctx, source, 0)
	}); err != nil {
		quickViewLocatorError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message":    "Preview state updated successfully",
		"view_state": req.ViewState,
	})
}

// GetQuickViewGeoJSONByLocator 获取统一 GeoJSON 快显数据
// @Summary 获取统一 GeoJSON 快显数据 | Get unified quick-view GeoJSON
// @Description 以 Resource Locator 为身份返回标准 GeoJSON FeatureCollection。内部按引擎和格式分派，但响应必须是 GeoJSON。 | Return a standard GeoJSON FeatureCollection by Resource Locator. The backend dispatches by engine and format internally, but the response is always GeoJSON.
// @Description MinIO 单文件 Parquet 与 FlatGeobuf 快显共用同一个 Meta DataItem 授权检查，读取前和交付前分别核验当前读权及保护状态。 | For single-file MinIO Parquet, GeoJSON and FlatGeobuf share the same Meta DataItem authorization check. Both check current read access and protection before reading and delivering content.
// @Tags Manager
// @Produce json
// @Param locator query string true "资源定位符URI | Resource locator URI"
// @Param page query int false "页码，默认1 | Page number, default 1"
// @Param page_size query int false "每页数量，默认1000，最大2000 | Page size, default 1000, max 2000"
// @Param geometry_column query string false "几何列名 | Geometry column"
// @Success 200 {object} map[string]interface{} "GeoJSON FeatureCollection"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 401 {object} map[string]interface{} "当前凭据失效 | Current credential no longer valid"
// @Failure 403 {object} map[string]interface{} "无权访问 | Access denied"
// @Failure 404 {object} map[string]interface{} "资源不存在 | Resource not found"
// @Failure 500 {object} map[string]interface{} "服务器内部错误 | Internal server error"
// @Failure 503 {object} map[string]interface{} "授权检查暂不可用 | Authorization check unavailable"
// @x-addp-auth-mode "resource_ticket"
// @x-addp-required-permissions ["manager.content.read"]
// @Router /quick-view/geojson [get]
// @Security BearerAuth
func (h *QuickViewHandler) GetQuickViewGeoJSONByLocator(c *gin.Context) {
	locator := strings.TrimSpace(c.Query("locator"))
	if locator == "" {
		missingLocator(c)
		return
	}
	page := positiveIntQuery(c, "page", 1, 1, 0)
	pageSize := positiveIntQuery(c, "page_size", 1000, 1, 2000)
	req, recheck := h.prepareQuickViewContent(c, locator, page, pageSize)
	if req == nil {
		return
	}
	result, err := h.previewResolver.Preview(c.Request.Context(), req)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	tablePreview, _ := result.Data.(*models.TablePreview)
	if tablePreview == nil {
		managerError(c, http.StatusBadRequest, manageri18n.MsgQuickViewGeometryMissing)
		return
	}
	geojson, err := quickViewFeatureCollection(result, tablePreview, strings.TrimSpace(c.Query("geometry_column")))
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	if recheck != nil && !recheck() {
		return
	}
	c.JSON(http.StatusOK, geojson)
}

// GetQuickViewFlatGeobufByLocator 获取统一 FlatGeobuf 快显数据
// @Summary 获取统一 FlatGeobuf 快显数据 | Get unified quick-view FlatGeobuf
// @Description 以 Resource Locator 为身份返回 FlatGeobuf 二进制快显材料。该出口服务 direct_flatgeobuf 渲染源，不是通用导出 API。 | Return FlatGeobuf binary quick-view material by Resource Locator. This endpoint serves direct_flatgeobuf render source and is not a general export API.
// @Description MinIO 单文件 Parquet 以 Meta 的同一 DataItem 为边界，核验当前内容读取权及保护状态后交付。 | For single-file MinIO Parquet, releases content after checking current read access and protection for the same Meta DataItem.
// @Tags Manager
// @Produce application/vnd.fgb
// @Param locator query string true "资源定位符URI | Resource locator URI"
// @Param page_size query int false "读取数量，默认1000，最大2000 | Read size, default 1000, max 2000"
// @Param geometry_column query string false "几何列名 | Geometry column"
// @Success 200 "FlatGeobuf 二进制数据 | FlatGeobuf binary data"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 401 {object} map[string]interface{} "当前凭据失效 | Current credential no longer valid"
// @Failure 403 {object} map[string]interface{} "无权访问 | Access denied"
// @Failure 404 {object} map[string]interface{} "资源不存在 | Resource not found"
// @Failure 500 {object} map[string]interface{} "服务器内部错误 | Internal server error"
// @Failure 503 {object} map[string]interface{} "授权检查暂不可用 | Authorization check unavailable"
// @x-addp-auth-mode "resource_ticket"
// @x-addp-required-permissions ["manager.content.read"]
// @Router /quick-view/flatgeobuf [get]
// @Security BearerAuth
func (h *QuickViewHandler) GetQuickViewFlatGeobufByLocator(c *gin.Context) {
	locator := strings.TrimSpace(c.Query("locator"))
	if locator == "" {
		missingLocator(c)
		return
	}
	pageSize := positiveIntQuery(c, "page_size", 1000, 1, 2000)
	req, recheck := h.prepareQuickViewContent(c, locator, 1, pageSize)
	if req == nil {
		return
	}
	ctx := c.Request.Context()
	result, err := h.previewResolver.OpenFlatGeobufFeatureReader(ctx, req, strings.TrimSpace(c.Query("geometry_column")), pageSize)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	defer result.Close(ctx)
	var output bytes.Buffer
	err = commonSpatial.WriteFlatGeobuf(ctx, &output, result.Reader, result.Options)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	if recheck != nil && !recheck() {
		return
	}
	c.Header("Content-Disposition", `inline; filename="quick-view.fgb"`)
	c.Header("X-ADDP-Render-Source", service.QuickViewRenderSourceDirectFlatGeobuf)
	c.Data(http.StatusOK, "application/vnd.fgb", output.Bytes())
}

// Resolve the source once and authorize that same snapshot before reading it.
// The optional check repeats policy evaluation just before content delivery.
func (h *QuickViewHandler) prepareQuickViewContent(c *gin.Context, locator string, page, pageSize int) (*preview.PreviewResolverRequest, func() bool) {
	ctx, tenant := c.Request.Context(), tenantIDFromContext(c)
	req, err := h.previewResolver.ResolveRequestFromURIWithSelection(ctx, locator, page, pageSize, "", "", "", plugin.GraphSampleFilter{}, tenant)
	if err != nil {
		quickViewLocatorError(c, err)
		return nil, nil
	}
	if !req.IsMinIOSingleParquet() {
		return req, nil
	}
	commonapi.NoStore(c)
	target, err := plugin.ObjectItemPathFromRefPath(req.Engine.ID, req.ItemFullName)
	if err != nil {
		accessDeniedToEngine(c)
		return nil, nil
	}
	if h.parquetContentChecker == nil {
		writePreviewAuthorizationError(c, commonClient.ErrManagerPreviewReadUnavailable)
		return nil, nil
	}
	credential := nativeResourceCredential(c)
	check := func() bool {
		err := h.parquetContentChecker.CheckManagerParquetRead(ctx, *tenant, credential, target, req.Engine.Version)
		if err == nil {
			err = managerprotection.RequireUnmanagedDataItem(ctx, h.protectionStore, *tenant, req.ItemFingerprint, time.Now().UTC())
		}
		if err == nil {
			return true
		}
		if !writePreviewAuthorizationError(c, err) {
			writePreviewAuthorizationError(c, commonClient.ErrManagerPreviewReadUnavailable)
		}
		return false
	}
	if !check() {
		return nil, nil
	}
	return req, check
}

// GetQuickViewTileByLocator 获取统一 MVT 快显瓦片
// @Summary 获取统一 MVT 快显瓦片 | Get unified quick-view MVT tile
// @Description 以 Resource Locator 为身份返回 MVT 瓦片。Business PMTiles 对象通过源引擎 range-read 读取，PostGIS 空间表支持实时 MVT，其他空间 item 使用 Manager 瓦片缓存。 | Return an MVT tile by Resource Locator. Business PMTiles objects are read through the source engine range provider, PostGIS spatial items support realtime MVT, and other spatial items use Manager tile-cache results.
// @Tags Manager
// @Produce application/vnd.mapbox-vector-tile
// @Param locator query string true "资源定位符URI | Resource locator URI"
// @Param z path int true "缩放级别 | Zoom"
// @Param x path int true "瓦片X坐标 | Tile X"
// @Param y path int true "瓦片Y坐标 | Tile Y"
// @Param geometry_column query string false "几何列名 | Geometry column"
// @Param cols query string false "返回列，逗号分隔 | Return columns, comma-separated"
// @Success 200 "MVT瓦片数据 | MVT tile data"
// @Header 200 {string} X-ADDP-Render-Source "渲染来源：business_pmtiles、cached_tile 或 realtime_tile | Render source: business_pmtiles, cached_tile or realtime_tile"
// @Header 200 {string} Access-Control-Expose-Headers "向跨域浏览器暴露 MVT 渲染来源、缓存及瓦片状态头 | Expose MVT render source, cache and tile status headers to cross-origin browsers"
// @Header 200 {string} X-ADDP-Tile-Cache "运行时缓存状态：HIT 或 MISS | Runtime cache status: HIT or MISS"
// @Header 200 {string} X-ADDP-Tile-Cache-ID "命中的瓦片缓存结果 ID | Matched tile cache result ID"
// @Header 200 {string} X-ADDP-Tile-Status "瓦片语义状态：ok、empty、timeout 或 degraded | Tile semantic status: ok, empty, timeout, or degraded"
// @Header 200 {string} X-ADDP-Tile-Performance-Mode "动态瓦片性能模式：ready_3857_target、source_3857_indexed、source_3857_unindexed 或 source_transform_path | Realtime tile performance mode"
// @Header 200 {string} X-ADDP-Tile-Timeout-Budget-MS "动态 MVT 单瓦片超时预算，单位毫秒 | Realtime MVT per-tile timeout budget in milliseconds"
// @Header 200 {string} X-ADDP-Tile-Recommendation "超时或降级时的推荐动作：vector_materialized_view_generation 或 vector_tile_cache_generation | Recommended action when timeout or degraded"
// @Header 200 {string} X-ADDP-Tile-Retry-Policy "超时或降级后的重试策略：suppress_tile 或 ttl | Retry policy after timeout or degraded"
// @Header 200 {string} X-Generation-Time "动态生成耗时 | Dynamic generation duration"
// @Header 200 {string} Cache-Control "Business PMTiles 使用 no-store，替换后读取当前瓦片 | Business PMTiles uses no-store to read current tiles after replacement"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 401 {object} map[string]interface{} "未授权 | Unauthorized"
// @Failure 500 {object} map[string]interface{} "服务器内部错误 | Internal server error"
// @x-addp-auth-mode "resource_ticket"
// @x-addp-required-permissions ["manager.derived_artifact.read"]
// @Router /quick-view/tiles/{z}/{x}/{y}.mvt [get]
// @Security BearerAuth
func (h *QuickViewHandler) GetQuickViewTileByLocator(c *gin.Context) {
	if h.mvtService == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "MVT service is not initialized"})
		return
	}
	locator := strings.TrimSpace(c.Query("locator"))
	if locator == "" {
		missingLocator(c)
		return
	}
	source, err := h.quickViewSourceForLocator(c.Request.Context(), tenantIDFromContext(c), locator)
	if err != nil {
		quickViewLocatorError(c, err)
		return
	}
	z := positivePathInt(c, "z", 0, 22)
	x := positivePathInt(c, "x", 0, 0)
	y := positivePathInt(c, "y", 0, 0)
	if c.IsAborted() {
		return
	}
	tenantID := tenantIDFromContext(c)
	if tenantID == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "tenant_id is required for MVT tile access"})
		return
	}
	if h.previewResolver != nil {
		if data, handled, err := h.previewResolver.ReadPMTilesTileFromURI(c.Request.Context(), locator, z, x, y, tenantID); handled {
			if err != nil {
				quickViewLocatorError(c, err)
				return
			}
			exposeTileResponseHeaders(c)
			c.Header("X-ADDP-Render-Source", "business_pmtiles")
			if len(data) == 0 {
				c.Header("X-ADDP-Tile-Status", "empty")
			} else {
				c.Header("Content-Encoding", "gzip")
				c.Header("X-ADDP-Tile-Status", "ok")
			}
			c.Header("X-ADDP-Tile-Cache", "MISS")
			c.Header("Cache-Control", "no-store")
			c.Data(http.StatusOK, "application/vnd.mapbox-vector-tile", data)
			return
		}
	}
	readyTileCache, err := h.service.GetDefaultTileCacheByIdentity(c.Request.Context(), source.Identity)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if readyTileCache != nil {
		response, err := h.mvtService.GetCachedTileCacheTile(c.Request.Context(), *tenantID, readyTileCache, z, x, y)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		applyTileResponseHeaders(c, response)
		c.Data(http.StatusOK, "application/vnd.mapbox-vector-tile", response.Data)
		return
	}
	if !source.CanTile || source.EngineID == 0 || source.Schema == "" || source.Table == "" || source.SpatialMeta == nil {
		managerError(c, http.StatusBadRequest, manageri18n.MsgQuickViewGeometryMissing)
		return
	}
	geomCol := strings.TrimSpace(c.Query("geometry_column"))
	if geomCol == "" {
		geomCol = source.SpatialMeta.GeomColumn
	}
	tileSource := source
	spatialMeta := *source.SpatialMeta
	spatialMeta.GeomColumn = geomCol
	tileSource.SpatialMeta = &spatialMeta
	tileTarget, err := h.resolveRealtimeTileTarget(c.Request.Context(), tenantID, tileSource)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	cols := csvQuery(c.Query("cols"))
	response, err := h.mvtService.GetTile(
		c.Request.Context(),
		tenantID,
		source.EngineID,
		source.Schema,
		source.Table,
		geomCol,
		cols,
		z, x, y,
		source.SpatialMeta.SRID,
		tileTarget,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	applyTileResponseHeaders(c, response)
	c.Data(http.StatusOK, "application/vnd.mapbox-vector-tile", response.Data)
}

func applyTileResponseHeaders(c *gin.Context, response *service.TileResponse) {
	c.Header("Content-Type", "application/vnd.mapbox-vector-tile")
	exposeTileResponseHeaders(c)
	renderSource := strings.TrimSpace(response.RenderSource)
	if renderSource == "" {
		renderSource = service.QuickViewRenderSourceRealtimeTile
	}
	c.Header("X-ADDP-Render-Source", renderSource)
	tileStatus := strings.TrimSpace(response.Status)
	if tileStatus == "" {
		tileStatus = service.TileStatusOK
		if len(response.Data) == 0 {
			tileStatus = service.TileStatusEmpty
		}
	}
	c.Header("X-ADDP-Tile-Status", tileStatus)
	if response.PerformanceMode != "" {
		c.Header("X-ADDP-Tile-Performance-Mode", response.PerformanceMode)
	}
	if response.TimeoutBudget > 0 {
		c.Header("X-ADDP-Tile-Timeout-Budget-MS", strconv.FormatInt(response.TimeoutBudget.Milliseconds(), 10))
	}
	if isDegradedTileStatus(tileStatus) {
		if response.TimeoutRecommendation != "" {
			c.Header("X-ADDP-Tile-Recommendation", response.TimeoutRecommendation)
		}
		if response.TimeoutRetryPolicy != "" {
			c.Header("X-ADDP-Tile-Retry-Policy", response.TimeoutRetryPolicy)
			if response.TimeoutRetryPolicy == service.RealtimeTileTimeoutRetryTTL {
				retryAfter := int64(60)
				if response.TimeoutRetryAfter > 0 {
					retryAfter = int64(response.TimeoutRetryAfter.Seconds())
				}
				c.Header("Retry-After", strconv.FormatInt(retryAfter, 10))
			}
		}
	}
	if response.TileCacheID != nil {
		c.Header("X-ADDP-Tile-Cache-ID", strconv.FormatUint(uint64(*response.TileCacheID), 10))
	}
	if response.FromCache {
		c.Header("Content-Encoding", "gzip")
		c.Header("Cache-Control", "public, max-age=86400")
		c.Header("X-ADDP-Tile-Cache", "HIT")
	} else {
		c.Header("Cache-Control", "public, max-age=60")
		c.Header("X-ADDP-Tile-Cache", "MISS")
		c.Header("X-Generation-Time", response.Duration.String())
	}
}

func exposeTileResponseHeaders(c *gin.Context) {
	c.Header("Access-Control-Expose-Headers", "X-ADDP-Render-Source, X-ADDP-Tile-Cache, X-ADDP-Tile-Cache-ID, X-ADDP-Tile-Status, X-ADDP-Tile-Performance-Mode, X-ADDP-Tile-Timeout-Budget-MS, X-ADDP-Tile-Recommendation, X-ADDP-Tile-Retry-Policy, Retry-After, X-Generation-Time, Content-Length")
}

func isDegradedTileStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case service.TileStatusTimeout, service.TileStatusDegraded:
		return true
	default:
		return false
	}
}

func (h *QuickViewHandler) quickViewCapabilityForLocator(ctx context.Context, tenantID *uint, locator string) (*service.QuickViewCapability, error) {
	req, err := h.quickViewRequestForLocator(ctx, tenantID, locator)
	if err != nil {
		return nil, err
	}
	return h.quickViewCapabilityForRequest(ctx, tenantID, req, 0)
}

func (h *QuickViewHandler) quickViewCapabilityForRequest(ctx context.Context, tenantID *uint, req *preview.PreviewResolverRequest, userID uint) (*service.QuickViewCapability, error) {
	source := quickViewSourceFromMeta(req)
	h.attachRenderableExtent(ctx, tenantID, &source)
	h.attachRealtimeTileTarget(ctx, tenantID, &source)
	capability, err := h.service.BuildCapabilityFromSource(ctx, source, userID)
	if err != nil {
		return nil, err
	}
	applyLocatorQuickViewURLs(capability)
	return capability, nil
}

func (h *QuickViewHandler) attachRenderableExtent(ctx context.Context, tenantID *uint, source *service.QuickViewSource) {
	if h == nil || source == nil || source.SpatialMeta == nil {
		return
	}
	meta := source.SpatialMeta
	if len(meta.RenderExtent) == 4 && meta.RenderExtentSRID > 0 {
		return
	}
	if len(meta.Extent) != 4 {
		return
	}
	extentSRID := meta.ExtentSRID
	if extentSRID == 0 {
		extentSRID = meta.SRID
	}
	if extentSRID == commonSpatial.SRIDWGS84 {
		meta.RenderExtent = append([]float64(nil), meta.Extent...)
		meta.RenderExtentSRID = commonSpatial.SRIDWGS84
		meta.RenderExtentSource = "source_extent"
		return
	}
	if extentSRID <= 0 || source.EngineID == 0 || h.mvtService == nil {
		return
	}
	renderExtent, err := h.mvtService.TransformExtentWGS84(ctx, tenantID, source.EngineID, meta.Extent, extentSRID)
	if err != nil {
		return
	}
	meta.RenderExtent = renderExtent
	meta.RenderExtentSRID = commonSpatial.SRIDWGS84
	meta.RenderExtentSource = "source_extent_transformed"
}

func (h *QuickViewHandler) attachRealtimeTileTarget(ctx context.Context, tenantID *uint, source *service.QuickViewSource) {
	target, err := h.resolveRealtimeTileTarget(ctx, tenantID, *source)
	if errors.Is(err, service.ErrSuperMapSDXPostgreSQLMVTUnsupported) {
		source.CanTile = false
		source.RealtimeTileTarget = nil
		return
	}
	if err != nil || target == nil {
		return
	}
	source.RealtimeTileTarget = target
}

func (h *QuickViewHandler) resolveRealtimeTileTarget(ctx context.Context, tenantID *uint, source service.QuickViewSource) (*service.RealtimeTileTarget, error) {
	if h == nil || h.mvtService == nil || !source.CanTile || source.SpatialMeta == nil {
		return nil, nil
	}
	if source.EngineID == 0 || strings.TrimSpace(source.Schema) == "" || strings.TrimSpace(source.Table) == "" {
		return nil, nil
	}
	geomCol := strings.TrimSpace(source.SpatialMeta.GeomColumn)
	if geomCol == "" {
		return nil, nil
	}
	return h.mvtService.ResolveRealtimeTileTarget(ctx, tenantID, source.EngineID, source.Schema, source.Table, geomCol, source.SpatialMeta.SRID)
}

func (h *QuickViewHandler) quickViewSourceForLocator(ctx context.Context, tenantID *uint, locator string) (service.QuickViewSource, error) {
	req, err := h.quickViewRequestForLocator(ctx, tenantID, locator)
	if err != nil {
		return service.QuickViewSource{}, err
	}
	return quickViewSourceFromMeta(req), nil
}

func (h *QuickViewHandler) quickViewRequestForLocator(ctx context.Context, tenantID *uint, locator string) (*preview.PreviewResolverRequest, error) {
	if h.previewResolver == nil {
		return nil, errors.New("preview resolver not initialized")
	}
	req, err := h.previewResolver.ResolveRequestFromURIWithSelection(ctx, locator, 1, 1, "", "", "", plugin.GraphSampleFilter{}, tenantID)
	if err != nil {
		return nil, err
	}
	if req.MetaItemID == nil || *req.MetaItemID == 0 {
		return nil, preview.ErrPreviewRequiresScannedMeta
	}
	if req.Metadata == nil || req.Metadata.EngineID != req.Engine.ID ||
		(req.Metadata.TenantID != 0 && req.Metadata.TenantID != *tenantID) {
		return nil, preview.ErrEngineAccessDenied
	}
	// The resolver already bound Git to the scanned repository and typed ref.
	if req.Engine.EngineType == "git" {
		return req, nil
	}
	// Resolve both identity and facts from the same Meta item, not a caller-supplied path.
	req.Locator = resourcetree.LocatorFromFullName(req.Engine.ID, req.Engine.EngineType, req.ItemType, req.ItemFullName, req.MetaItemID)
	if req.Locator == nil {
		return nil, preview.ErrPreviewRequiresScannedMeta
	}
	return req, nil
}

func (h *QuickViewHandler) createQuickViewTask(
	ctx context.Context,
	userID uint,
	action string,
	capability *service.QuickViewCapability,
	source service.QuickViewSource,
	model3DOptions commonModels.JSONMap,
) (string, uint, error) {
	if capability == nil {
		return "", 0, errors.New("quick view capability is required")
	}
	task := &models.TaskDefinition{TenantID: capability.TenantID, Enabled: true, CreatedBy: &userID}
	var err error
	switch action {
	case service.QuickViewActionGenerateTileCache:
		if h.tileCacheTaskSvc == nil {
			return "", 0, errors.New("vector tile cache task service is not initialized")
		}
		task.TaskType = commonExecution.TaskTypeVectorTileCacheGeneration
		task.Name = quickViewActionTaskName("矢量瓦片缓存", capability)
		task.Config, err = vectorTileCacheTaskConfigFromQuickView(capability, source)
		if err == nil {
			err = h.tileCacheTaskSvc.Create(ctx, task)
		}
	case service.QuickViewActionGenerateVectorMaterialized:
		if h.vectorMaterializedTaskSvc == nil {
			return "", 0, errors.New("vector materialized view task service is not initialized")
		}
		task.TaskType = commonExecution.TaskTypeVectorMaterializedViewGeneration
		task.Name = quickViewActionTaskName("矢量物化视图", capability)
		task.Config, err = vectorMaterializedViewTaskConfigFromQuickView(capability, source)
		if err == nil {
			err = h.vectorMaterializedTaskSvc.Create(ctx, task)
		}
	case service.QuickViewActionGenerateRasterCOG:
		if h.rasterCOGTaskSvc == nil {
			return "", 0, errors.New("raster COG task service is not initialized")
		}
		task.TaskType = commonExecution.TaskTypeRasterCOGGeneration
		task.Name = quickViewActionTaskName("栅格 COG 快显", capability)
		task.Config, err = rasterCOGTaskConfigFromQuickView(capability, source)
		if err == nil {
			err = h.rasterCOGTaskSvc.Create(ctx, task)
		}
	case service.QuickViewActionGenerateModel3DGLB:
		if h.model3DGLBTaskSvc == nil {
			return "", 0, errors.New("model 3d GLB task service is not initialized")
		}
		task.TaskType = commonExecution.TaskTypeModel3DGLBGeneration
		task.Name = quickViewActionTaskName("三维模型 GLB 快显", capability)
		task.Config, err = model3DGLBTaskConfigFromQuickView(capability, source)
		if err == nil {
			if len(model3DOptions) > 0 {
				task.Config["options"] = model3DOptions.Clone()
			}
			err = h.model3DGLBTaskSvc.Create(ctx, task)
		}
	case service.QuickViewActionGenerateGaussianSplatKSplat:
		if h.gaussianSplatKSplatTaskSvc == nil {
			return "", 0, errors.New("gaussian splat KSplat task service is not initialized")
		}
		task.TaskType = commonExecution.TaskTypeGaussianSplatKSplatGeneration
		task.Name = quickViewActionTaskName("3DGS KSplat 快显", capability)
		task.Config, err = gaussianSplatKSplatTaskConfigFromQuickView(capability, source)
		if err == nil {
			err = h.gaussianSplatKSplatTaskSvc.Create(ctx, task)
		}
	case service.QuickViewActionGeneratePointCloudCOPC:
		if h.pointCloudCOPCTaskSvc == nil {
			return "", 0, errors.New("point cloud COPC task service is not initialized")
		}
		task.TaskType = commonExecution.TaskTypePointCloudCOPCGeneration
		task.Name = quickViewActionTaskName("点云 COPC 快显", capability)
		task.Config, err = pointCloudCOPCTaskConfigFromQuickView(capability, source)
		if err == nil {
			err = h.pointCloudCOPCTaskSvc.Create(ctx, task)
		}
	case service.QuickViewActionGenerateModel3D3DTiles, service.QuickViewActionGenerateModel3DS3M:
		if h.model3DTilesTaskSvc == nil {
			return "", 0, errors.New("model3d tiles task service is not initialized")
		}
		targetFormat := models.Model3DTilesTargetFormat3DTiles
		if action == service.QuickViewActionGenerateModel3DS3M {
			targetFormat = models.Model3DTilesTargetFormatS3M
		}
		task.TaskType = commonExecution.TaskTypeModel3DTilesGeneration
		task.Name = quickViewActionTaskName("分块三维模型瓦片", capability)
		task.Config, err = model3DTilesTaskConfigFromQuickView(capability, source, targetFormat)
		if err == nil {
			err = h.model3DTilesTaskSvc.Create(ctx, task)
		}
	case service.QuickViewActionGeneratePPTXPDF:
		if h.pptxPDFTaskSvc == nil {
			return "", 0, errors.New("PPTX PDF task service is not initialized")
		}
		if capability.SourceKind != service.QuickViewSourceKindDocument || source.PPTX == nil {
			return "", 0, errors.New("quick view source is not a PPTX PDF generation source")
		}
		task.TaskType = commonExecution.TaskTypePPTXPDFGeneration
		task.Name = quickViewActionTaskName("PPTX 静态 PDF 快显", capability)
		task.Config = commonModels.JSONMap{"source": commonModels.JSONMap{"item_locator": strings.TrimSpace(capability.Locator)}}
		err = h.pptxPDFTaskSvc.EnsureTask(ctx, task)
	default:
		return "", 0, fmt.Errorf("unsupported quick view action: %s", action)
	}
	if err != nil {
		return task.TaskType, task.ID, err
	}
	return task.TaskType, task.ID, nil
}

func (h *QuickViewHandler) executeQuickViewTask(
	ctx context.Context,
	taskType string,
	taskID uint,
	tenantID uint,
	overwriteExistingResult bool,
	credential string,
) (string, error) {
	switch taskType {
	case commonExecution.TaskTypeVectorTileCacheGeneration:
		return h.tileCacheTaskSvc.Execute(ctx, taskID, tenantID, commonExecution.TriggerTypeManual, commonExecution.ModuleManager, nil, overwriteExistingResult)
	case commonExecution.TaskTypeVectorMaterializedViewGeneration:
		return h.vectorMaterializedTaskSvc.Execute(ctx, taskID, tenantID, commonExecution.TriggerTypeManual, commonExecution.ModuleManager, nil, overwriteExistingResult)
	case commonExecution.TaskTypeRasterCOGGeneration:
		return h.rasterCOGTaskSvc.Execute(ctx, taskID, tenantID, commonExecution.TriggerTypeManual, commonExecution.ModuleManager, nil, overwriteExistingResult, credential)
	case commonExecution.TaskTypeModel3DGLBGeneration:
		return h.model3DGLBTaskSvc.Execute(ctx, taskID, tenantID, commonExecution.TriggerTypeManual, commonExecution.ModuleManager, nil, overwriteExistingResult, credential)
	case commonExecution.TaskTypeGaussianSplatKSplatGeneration:
		return h.gaussianSplatKSplatTaskSvc.Execute(ctx, taskID, tenantID, commonExecution.TriggerTypeManual, commonExecution.ModuleManager, nil, overwriteExistingResult)
	case commonExecution.TaskTypePointCloudCOPCGeneration:
		return h.pointCloudCOPCTaskSvc.Execute(ctx, taskID, tenantID, commonExecution.TriggerTypeManual, commonExecution.ModuleManager, nil, overwriteExistingResult)
	case commonExecution.TaskTypeModel3DTilesGeneration:
		return h.model3DTilesTaskSvc.Execute(ctx, taskID, tenantID, commonExecution.TriggerTypeManual, commonExecution.ModuleManager, nil, overwriteExistingResult)
	case commonExecution.TaskTypePPTXPDFGeneration:
		return h.pptxPDFTaskSvc.Execute(ctx, taskID, tenantID, commonExecution.TriggerTypeManual, commonExecution.ModuleManager, nil, overwriteExistingResult)
	default:
		return "", fmt.Errorf("unsupported managed quick view task type: %s", taskType)
	}
}

func (h *QuickViewHandler) createAndExecuteQuickViewTask(
	ctx context.Context,
	userID uint,
	action string,
	capability *service.QuickViewCapability,
	source service.QuickViewSource,
	overwriteExistingResult bool,
) (uint, string, error) {
	taskType, taskID, err := h.createQuickViewTask(ctx, userID, action, capability, source, nil)
	if err != nil {
		return taskID, "", err
	}
	executionID, err := h.executeQuickViewTask(ctx, taskType, taskID, capability.TenantID, overwriteExistingResult, "")
	return taskID, executionID, err
}

func (h *QuickViewHandler) createAndExecuteModel3DGLBTask(ctx context.Context, userID uint, capability *service.QuickViewCapability, source service.QuickViewSource, overwriteExistingResult bool) (uint, string, error) {
	return h.createAndExecuteQuickViewTask(ctx, userID, service.QuickViewActionGenerateModel3DGLB, capability, source, overwriteExistingResult)
}

func (h *QuickViewHandler) createAndExecutePPTXPDFTask(ctx context.Context, userID uint, capability *service.QuickViewCapability, source service.QuickViewSource, overwriteExistingResult bool) (uint, string, error) {
	return h.createAndExecuteQuickViewTask(ctx, userID, service.QuickViewActionGeneratePPTXPDF, capability, source, overwriteExistingResult)
}

func (h *QuickViewHandler) createAndExecuteTileCacheTask(ctx context.Context, userID uint, capability *service.QuickViewCapability, source service.QuickViewSource, overwriteExistingResult bool) (uint, string, error) {
	return h.createAndExecuteQuickViewTask(ctx, userID, service.QuickViewActionGenerateTileCache, capability, source, overwriteExistingResult)
}

func vectorMaterializedViewTaskConfigFromQuickView(capability *service.QuickViewCapability, source service.QuickViewSource) (commonModels.JSONMap, error) {
	if capability == nil || source.SpatialMeta == nil {
		return nil, errors.New("quick view source is not a vector materialized view generation source")
	}
	if source.EngineID == 0 || strings.TrimSpace(source.Schema) == "" || strings.TrimSpace(source.Table) == "" ||
		strings.TrimSpace(source.SpatialMeta.GeomColumn) == "" || source.SpatialMeta.SRID <= 0 || source.SpatialMeta.SRID == commonSpatial.SRIDWebMercator {
		return nil, errors.New("quick view capability missing vector materialized view source facts")
	}
	parsed, err := resourcetree.ParseURI(capability.Locator)
	if err != nil {
		return nil, fmt.Errorf("quick view locator is invalid: %w", err)
	}
	itemID := uint(0)
	if parsed.ItemID != nil {
		itemID = *parsed.ItemID
	}
	itemFingerprint := commonModels.GenerateItemFingerprint(source.EngineID, strings.TrimSpace(source.Schema)+"."+strings.TrimSpace(source.Table))
	target := commonModels.JSONMap{
		"source_engine_id": source.EngineID,
		"schema":           strings.TrimSpace(source.Schema),
		"table":            strings.TrimSpace(source.Table),
		"item_fingerprint": itemFingerprint,
		"locator":          strings.TrimSpace(capability.Locator),
	}
	if itemID > 0 {
		target["item_id"] = itemID
	}
	return commonModels.JSONMap{
		"target": target,
		"geometry": commonModels.JSONMap{
			"geometry_column": strings.TrimSpace(source.SpatialMeta.GeomColumn),
			"source_srid":     source.SpatialMeta.SRID,
			"target_srid":     commonSpatial.SRIDWebMercator,
		},
		"optimization": commonModels.JSONMap{
			"target_kind":         models.VectorMaterializedViewTargetKindSourceSchemaMaterializedView,
			"include_source_key":  true,
			"attributes":          []string{},
			"analyze_after_build": true,
		},
		"storage": commonModels.JSONMap{"target_schema": strings.TrimSpace(source.Schema)},
	}, nil
}

func vectorTileCacheTaskConfigFromQuickView(capability *service.QuickViewCapability, source service.QuickViewSource) (commonModels.JSONMap, error) {
	if capability == nil || !capability.CanGenerateTileCache || source.SpatialMeta == nil {
		return nil, errors.New("quick view source is not a vector tile cache generation source")
	}
	if source.EngineID == 0 || strings.TrimSpace(capability.Locator) == "" || strings.TrimSpace(capability.ItemFingerprint) == "" {
		return nil, errors.New("quick view capability missing vector tile cache source identity")
	}
	parsed, err := resourcetree.ParseURI(capability.Locator)
	if err != nil {
		return nil, fmt.Errorf("quick view locator is invalid: %w", err)
	}
	itemID := uint(0)
	if parsed.ItemID != nil {
		itemID = *parsed.ItemID
	}
	target := commonModels.JSONMap{
		"source_engine_id": source.EngineID,
		"locator":          capability.Locator,
		"item_fingerprint": capability.ItemFingerprint,
		"source_kind":      string(parsed.Type),
		"full_name":        parsed.FullName(),
	}
	if itemID > 0 {
		target["item_id"] = itemID
	}
	if strings.TrimSpace(source.Schema) != "" {
		target["schema"] = strings.TrimSpace(source.Schema)
	}
	if strings.TrimSpace(source.Table) != "" {
		target["table"] = strings.TrimSpace(source.Table)
	}

	minZoom, maxZoom, extent, extentSRID, err := automaticVectorTileCacheRecommendation(capability)
	if err != nil {
		return nil, err
	}
	tile := commonModels.JSONMap{
		"archive_format":  "pmtiles",
		"tile_type":       "mvt",
		"tile_matrix_set": "WebMercatorQuad",
		"min_zoom":        minZoom,
		"max_zoom":        maxZoom,
		"target_srid":     commonSpatial.SRIDWebMercator,
		"source_srid":     source.SpatialMeta.SRID,
		"extent":          extent,
		"extent_srid":     extentSRID,
	}
	options := commonModels.JSONMap{
		"geometry_column": strings.TrimSpace(source.SpatialMeta.GeomColumn),
		"attributes":      []string{},
	}
	if strings.TrimSpace(source.SpatialMeta.PrimaryKey) != "" {
		options["primary_key"] = strings.TrimSpace(source.SpatialMeta.PrimaryKey)
	}
	return commonModels.JSONMap{
		"target":  target,
		"tile":    tile,
		"storage": commonModels.JSONMap{},
		"options": options,
	}, nil
}

func automaticVectorTileCacheRecommendation(capability *service.QuickViewCapability) (int, int, []float64, int, error) {
	if capability == nil || capability.RenderFacts == nil || capability.RenderFacts.ZoomRecommendation == nil {
		return 0, 0, nil, 0, errors.New("quick view capability missing vector tile cache zoom recommendation")
	}
	facts := capability.RenderFacts
	recommendation := facts.ZoomRecommendation
	if recommendation.Status != "estimated" || recommendation.TileBudget <= 0 || recommendation.EstimatedTileCount <= 0 {
		return 0, 0, nil, 0, errors.New("quick view vector tile cache generation requires an estimated zoom recommendation")
	}
	if len(facts.RenderExtent) != 4 || facts.RenderExtentSRID <= 0 {
		return 0, 0, nil, 0, errors.New("quick view vector tile cache generation requires a reliable render extent")
	}
	extent := [4]float64{facts.RenderExtent[0], facts.RenderExtent[1], facts.RenderExtent[2], facts.RenderExtent[3]}
	estimatedTileCount, ok := commonSpatial.EstimateWebMercatorQuadTileRange(
		extent,
		facts.RenderExtentSRID,
		recommendation.MinZoom,
		recommendation.MaxZoom,
	)
	if !ok || estimatedTileCount != recommendation.EstimatedTileCount {
		return 0, 0, nil, 0, errors.New("quick view vector tile cache zoom recommendation does not match render extent")
	}
	if estimatedTileCount > recommendation.TileBudget {
		return 0, 0, nil, 0, errors.New("quick view vector tile cache recommendation exceeds candidate tile budget")
	}
	return recommendation.MinZoom, recommendation.MaxZoom, append([]float64(nil), facts.RenderExtent...), facts.RenderExtentSRID, nil
}

func rasterCOGTaskConfigFromQuickView(capability *service.QuickViewCapability, source service.QuickViewSource) (commonModels.JSONMap, error) {
	if capability == nil || capability.SourceKind != service.QuickViewSourceKindRaster || source.Raster == nil {
		return nil, errors.New("quick view source is not a raster COG generation source")
	}
	targetMap, err := quickViewRasterTargetConfig(capability, source.EngineID)
	if err != nil {
		return nil, err
	}
	raster := source.Raster
	rasterMap := commonModels.JSONMap{
		"source_format":     raster.Format,
		"source_profile":    firstNonEmptyString(raster.Profile, "unknown"),
		"source_size_bytes": raster.SizeBytes,
		"width":             raster.Width,
		"height":            raster.Height,
		"band_count":        raster.BandCount,
	}
	blockSize := 512
	if raster.Format == "grib" {
		blockSize = 256
		rasterMap["message"] = raster.Message
		rasterMap["source_version"] = raster.SourceVersion
	}
	if raster.Format == "envi" {
		rasterMap["header_sha256"] = raster.HeaderSHA256
		rasterMap["raster_sha256"] = raster.RasterSHA256
	}
	if raster.Format == "tiff" {
		rasterMap["content_versions"] = raster.ContentVersions
	}
	if raster.SourceSRID > 0 {
		rasterMap["source_srid"] = raster.SourceSRID
	}
	if strings.TrimSpace(raster.SourceCRS) != "" {
		rasterMap["source_crs"] = strings.TrimSpace(raster.SourceCRS)
	}
	if len(raster.Extent) == 4 {
		rasterMap["extent"] = append([]float64(nil), raster.Extent...)
	}
	if raster.ExtentSRID > 0 {
		rasterMap["extent_srid"] = raster.ExtentSRID
	}
	return commonModels.JSONMap{
		"target": targetMap,
		"raster": rasterMap,
		"cog": commonModels.JSONMap{
			"compression":         "DEFLATE",
			"blocksize":           blockSize,
			"overview_resampling": "NEAREST",
		},
	}, nil
}

func model3DGLBTaskConfigFromQuickView(capability *service.QuickViewCapability, source service.QuickViewSource) (commonModels.JSONMap, error) {
	if capability == nil || capability.SourceKind != service.QuickViewSourceKindModel3D || source.Model3D == nil {
		return nil, errors.New("quick view source is not a model_3d GLB generation source")
	}
	sourceMap, err := quickViewArtifactSourceConfig(capability, source.EngineID, source.Model3D.Format, source.Model3D.SourceSizeBytes)
	if err != nil {
		return nil, err
	}
	return commonModels.JSONMap{
		"source": sourceMap,
		"result": commonModels.JSONMap{},
	}, nil
}

func model3DTilesTaskConfigFromQuickView(capability *service.QuickViewCapability, source service.QuickViewSource, targetFormat string) (commonModels.JSONMap, error) {
	if capability == nil || source.Model3D == nil || source.Model3D.Format != "osgb_scene" {
		return nil, errors.New("quick view source is not an OSGB Scene")
	}
	sourceMap, err := quickViewArtifactSourceConfig(capability, source.EngineID, source.Model3D.Format, source.Model3D.SourceSizeBytes)
	if err != nil {
		return nil, err
	}
	return commonModels.JSONMap{
		"source":        sourceMap,
		"target_format": targetFormat,
		"result":        commonModels.JSONMap{},
	}, nil
}

func gaussianSplatKSplatTaskConfigFromQuickView(capability *service.QuickViewCapability, source service.QuickViewSource) (commonModels.JSONMap, error) {
	if capability == nil || capability.SourceKind != service.QuickViewSourceKindGaussianSplat || source.GaussianSplat == nil {
		return nil, errors.New("quick view source is not a gaussian_splat KSplat generation source")
	}
	sourceMap, err := quickViewArtifactSourceConfig(capability, source.EngineID, source.GaussianSplat.Format, source.GaussianSplat.SourceSizeBytes)
	if err != nil {
		return nil, err
	}
	return commonModels.JSONMap{
		"source": sourceMap,
		"result": commonModels.JSONMap{},
	}, nil
}

func pointCloudCOPCTaskConfigFromQuickView(capability *service.QuickViewCapability, source service.QuickViewSource) (commonModels.JSONMap, error) {
	if capability == nil || capability.SourceKind != service.QuickViewSourceKindPointCloud || source.PointCloud == nil {
		return nil, errors.New("quick view source is not a point_cloud COPC generation source")
	}
	sourceMap, err := quickViewArtifactSourceConfig(capability, source.EngineID, source.PointCloud.Format, source.PointCloud.SourceSizeBytes)
	if err != nil {
		return nil, err
	}
	return commonModels.JSONMap{
		"source": sourceMap,
		"result": commonModels.JSONMap{},
	}, nil
}

func quickViewRasterTargetConfig(capability *service.QuickViewCapability, sourceEngineID uint) (commonModels.JSONMap, error) {
	locator := strings.TrimSpace(capability.Locator)
	if locator == "" || sourceEngineID == 0 {
		return nil, errors.New("quick view capability missing raster source identity")
	}
	parsed, err := resourcetree.ParseURI(locator)
	if err != nil {
		return nil, fmt.Errorf("quick view locator is invalid: %w", err)
	}
	itemID := uint(0)
	if parsed.ItemID != nil {
		itemID = *parsed.ItemID
	}
	target := commonModels.JSONMap{
		"source_engine_id": sourceEngineID,
		"locator":          locator,
	}
	if itemID > 0 {
		target["item_id"] = itemID
	}
	if itemFingerprint := strings.TrimSpace(capability.ItemFingerprint); itemFingerprint != "" {
		target["item_fingerprint"] = itemFingerprint
	}
	return target, nil
}

func quickViewArtifactSourceConfig(capability *service.QuickViewCapability, sourceEngineID uint, sourceFormat string, sourceSizeBytes int64) (commonModels.JSONMap, error) {
	locator := strings.TrimSpace(capability.Locator)
	itemFingerprint := strings.TrimSpace(capability.ItemFingerprint)
	if locator == "" || itemFingerprint == "" || sourceEngineID == 0 {
		return nil, errors.New("quick view capability missing source identity")
	}
	parsed, err := resourcetree.ParseURI(locator)
	if err != nil {
		return nil, fmt.Errorf("quick view locator is invalid: %w", err)
	}
	itemID := uint(0)
	if parsed.ItemID != nil {
		itemID = *parsed.ItemID
	}
	return commonModels.JSONMap{
		"item_locator":      locator,
		"source_engine_id":  sourceEngineID,
		"item_fingerprint":  itemFingerprint,
		"item_id":           itemID,
		"format":            strings.ToLower(strings.TrimSpace(sourceFormat)),
		"source_size_bytes": sourceSizeBytes,
	}, nil
}

func quickViewCapabilityHasAction(capability *service.QuickViewCapability, action string) bool {
	if capability == nil {
		return false
	}
	for _, candidate := range capability.AvailableActions {
		if candidate == action {
			return true
		}
	}
	return false
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if text := strings.TrimSpace(value); text != "" {
			return text
		}
	}
	return ""
}

func quickViewActionTaskName(prefix string, capability *service.QuickViewCapability) string {
	locator := ""
	if capability != nil {
		locator = strings.TrimSpace(capability.Locator)
	}
	if locator == "" {
		return prefix
	}
	if parsed, err := resourcetree.ParseURI(locator); err == nil && len(parsed.Path) > 0 {
		return prefix + " - " + parsed.Path[len(parsed.Path)-1]
	}
	return prefix + " - " + locator
}

func quickViewSourceFromMeta(req *preview.PreviewResolverRequest) service.QuickViewSource {
	source := service.QuickViewSource{
		Identity: service.QuickViewIdentity{
			Locator: req.Locator.ToURI(), ItemFingerprint: req.ItemFingerprint,
		},
		EngineID:   req.Engine.ID,
		EngineType: req.Engine.EngineType,
	}
	if req.TenantID != nil {
		source.Identity.TenantID = *req.TenantID
	}
	attrs := req.MetadataAttributes()
	if req.RasterMessage != "" {
		if source.EngineType == "nfs" || source.EngineType == "minio" {
			source.Raster = service.GRIBRasterQuickViewSource(attrs, req.RasterMessage)
		}
		return source
	}
	if source.RasterMosaic = service.RasterMosaicQuickViewSourceFromAttributes(attrs); source.RasterMosaic != nil {
		return source
	}
	if source.PPTX = service.PPTXPDFQuickViewSourceFromAttributes(attrs); source.PPTX != nil {
		return source
	}
	streamURL := service.SourceStorageStreamURLFromLocator(source.Identity.Locator, source.EngineID)
	if source.PointCloud = service.PointCloudCOPCSourceFromAttributes(attrs); source.PointCloud != nil {
		source.PointCloud.PreviewURL = streamURL
		return source
	}
	if source.GaussianSplat = service.GaussianSplatKSplatSourceFromAttributes(attrs); source.GaussianSplat != nil {
		source.GaussianSplat.PreviewURL = streamURL
		return source
	}
	if source.Model3D = service.Model3DGLBSourceFromAttributes(attrs); source.Model3D != nil {
		source.Model3D.PreviewURL = streamURL
		return source
	}
	if source.Raster = service.RasterQuickViewSourceFromAttributes(attrs, source.Identity.Locator, source.EngineID); source.Raster != nil {
		return source
	}
	spatial := datatype.SpatialInfoFromPayload(commonJSON.Section(attrs, "capabilities.spatial"))
	if spatial == nil {
		return source
	}
	recordCount := int64(-1)
	if req.ItemRowCount != nil {
		recordCount = *req.ItemRowCount
	} else if table := datatype.TableInfoFromPayload(commonJSON.Section(attrs, "type_info.table"), req.ItemName); table != nil && table.RowCount != nil {
		recordCount = *table.RowCount
	}
	source.SpatialMeta = &service.SpatialMetadataResult{
		GeomColumn:          spatial.PrimaryGeometryName(),
		GeometryColumns:     spatial.GeometryColumnNames(),
		SRID:                spatial.PrimarySRIDValue(),
		SourceCRS:           spatial.PrimaryCRSRef(),
		SourceCRSDefinition: spatial.CRSDefinitionByID(spatial.PrimaryCRSRef()),
		RecordCount:         recordCount,
	}
	if spatial.SRID != nil {
		source.SpatialMeta.ExtentSRID = *spatial.SRID
	}
	if spatial.Extent != nil {
		source.SpatialMeta.Extent = append([]float64(nil), spatial.Extent[:]...)
	}
	source.DirectFlatGeobuf = source.SpatialMeta.GeomColumn != ""
	source.FlatGeobufURL = locatorQuickViewFlatGeobufURL(source.Identity.Locator, source.SpatialMeta)
	if strings.EqualFold(req.Engine.EngineType, "postgresql") && len(req.Locator.Path) == 2 && req.Locator.Type == resourcetree.TypeTable {
		source.Schema, source.Table = req.Locator.Path[0], req.Locator.Path[1]
		source.CanTile = source.SpatialMeta.GeomColumn != ""
	} else {
		source.CanTile = source.DirectFlatGeobuf && source.SpatialMeta.SRID > 0 && len(source.SpatialMeta.Extent) == 4
	}
	return source
}

func locatorQuickViewFlatGeobufURL(locator string, meta *service.SpatialMetadataResult) string {
	if meta == nil || meta.RecordCount <= 0 || strings.TrimSpace(meta.GeomColumn) == "" {
		return ""
	}
	values := url.Values{}
	values.Set("locator", strings.TrimSpace(locator))
	values.Set("page_size", strconv.FormatInt(meta.RecordCount, 10))
	values.Set("geometry_column", strings.TrimSpace(meta.GeomColumn))
	return "/api/v1/manager/quick-view/flatgeobuf?" + values.Encode()
}

func locatorQuickViewTileURL(locator string) string {
	values := url.Values{}
	values.Set("locator", strings.TrimSpace(locator))
	return "/api/v1/manager/quick-view/tiles/{z}/{x}/{y}.mvt?" + values.Encode()
}

func locatorRasterMosaicTileURL(locator string) string {
	values := url.Values{}
	values.Set("locator", strings.TrimSpace(locator))
	values.Set("gamma", strconv.FormatFloat(service.DefaultRasterMosaicGamma, 'f', -1, 64))
	return "/api/v1/manager/raster_mosaic/tiles/{z}/{x}/{y}.png?" + values.Encode()
}

func applyLocatorQuickViewURLs(capability *service.QuickViewCapability) {
	if capability == nil || strings.TrimSpace(capability.Locator) == "" {
		return
	}
	switch capability.RenderSource {
	case service.QuickViewRenderSourceDirectFlatGeobuf:
		if capability.QuickView.FlatGeobufURL == "" {
			capability.QuickView.FlatGeobufURL = locatorQuickViewFlatGeobufURL(capability.Locator, &service.SpatialMetadataResult{
				RecordCount: capability.QuickView.RecordCount, GeomColumn: capability.QuickView.GeometryColumn,
			})
		}
	case service.QuickViewRenderSourceRealtimeTile, service.QuickViewRenderSourceCachedTile:
		capability.QuickView.TileURLTemplate = locatorQuickViewTileURL(capability.Locator)
	case service.QuickViewRenderSourceRasterMosaic:
		capability.QuickView.TileURLTemplate = locatorRasterMosaicTileURL(capability.Locator)
	}
}

func quickViewFeatureCollection(result *preview.PreviewResult, tablePreview *models.TablePreview, requestedGeometryColumn string) (gin.H, error) {
	geometryColumn := quickViewGeometryColumn(tablePreview, requestedGeometryColumn)
	if geometryColumn == "" {
		return nil, service.ErrQuickViewGeometryColumnNotFound
	}

	features := make([]gin.H, 0, len(tablePreview.Rows))
	for _, row := range tablePreview.Rows {
		geometry, ok := quickViewGeoJSONGeometry(row[geometryColumn])
		if !ok {
			continue
		}
		properties := gin.H{}
		for key, value := range row {
			if strings.EqualFold(strings.TrimSpace(key), geometryColumn) {
				continue
			}
			properties[key] = value
		}
		features = append(features, gin.H{
			"type":       "Feature",
			"geometry":   geometry,
			"properties": properties,
		})
	}

	locator := ""
	itemFingerprint := ""
	if result != nil && result.Metadata != nil {
		locator = result.Metadata.Locator
		itemFingerprint = result.Metadata.ItemFingerprint
	}
	sourceSRID := tablePreview.SourceSRID
	if sourceSRID == 0 {
		sourceSRID = tablePreview.SRID
	}
	sourceCRS := strings.TrimSpace(tablePreview.SourceCRS)
	sourceCRSDefinition := tablePreview.SourceCRSDefinition
	metadata := spatialPreviewContract(geometryColumn, sourceSRID, sourceCRS, sourceCRSDefinition)
	metadata["locator"] = locator
	metadata["item_fingerprint"] = itemFingerprint

	return gin.H{
		"type":     "FeatureCollection",
		"features": features,
		"metadata": metadata,
		"pagination": gin.H{
			"page":      tablePreview.Page,
			"page_size": tablePreview.PageSize,
			"total":     tablePreview.Total,
			"has_more":  tablePreview.HasMore,
		},
	}, nil
}

func quickViewGeometryColumn(tablePreview *models.TablePreview, requestedGeometryColumn string) string {
	geometryColumn := strings.TrimSpace(requestedGeometryColumn)
	if geometryColumn == "" && tablePreview != nil {
		geometryColumn = strings.TrimSpace(tablePreview.GeometryColumn)
	}
	if geometryColumn == "" && tablePreview != nil && len(tablePreview.GeometryColumns) > 0 {
		geometryColumn = strings.TrimSpace(tablePreview.GeometryColumns[0])
	}
	return geometryColumn
}

func quickViewGeoJSONGeometry(value interface{}) (gin.H, bool) {
	switch typed := value.(type) {
	case nil:
		return nil, false
	case map[string]interface{}:
		if quickViewIsGeoJSONGeometry(typed) {
			return typed, true
		}
		if strings.EqualFold(strings.TrimSpace(stringValue(typed["type"])), "Feature") {
			if geometry, ok := typed["geometry"].(map[string]interface{}); ok && quickViewIsGeoJSONGeometry(geometry) {
				return geometry, true
			}
		}
	case string:
		text := strings.TrimSpace(typed)
		if text == "" {
			return nil, false
		}
		var parsed map[string]interface{}
		if strings.HasPrefix(text, "{") {
			if err := json.Unmarshal([]byte(text), &parsed); err == nil {
				return quickViewGeoJSONGeometry(parsed)
			}
		}
		geometry, err := commonSpatial.ParseGeometryText(text)
		if err != nil {
			return nil, false
		}
		encoded, err := geomGeoJSON.Encode(geometry)
		if err != nil || encoded == nil {
			return nil, false
		}
		data, err := json.Marshal(encoded)
		if err != nil {
			return nil, false
		}
		var out gin.H
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, false
		}
		return out, true
	case []byte:
		geometry, err := commonSpatial.ParseGeometryBytes(typed)
		if err != nil {
			return nil, false
		}
		encoded, err := geomGeoJSON.Encode(geometry)
		if err != nil || encoded == nil {
			return nil, false
		}
		data, err := json.Marshal(encoded)
		if err != nil {
			return nil, false
		}
		var out gin.H
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, false
		}
		return out, true
	}
	return nil, false
}

func quickViewIsGeoJSONGeometry(value map[string]interface{}) bool {
	typeName := strings.TrimSpace(stringValue(value["type"]))
	switch typeName {
	case "Point", "MultiPoint", "LineString", "MultiLineString", "Polygon", "MultiPolygon":
		_, ok := value["coordinates"]
		return ok
	case "GeometryCollection":
		_, ok := value["geometries"]
		return ok
	default:
		return false
	}
}

func positiveIntQuery(c *gin.Context, name string, defaultValue, minValue, maxValue int) int {
	value := defaultValue
	if raw := strings.TrimSpace(c.Query(name)); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			value = parsed
		}
	}
	if value < minValue {
		value = minValue
	}
	if maxValue > 0 && value > maxValue {
		value = maxValue
	}
	return value
}

func positivePathInt(c *gin.Context, name string, minValue, maxValue int) int {
	raw := strings.TrimSpace(c.Param(name))
	if name == "y" {
		if raw == "" {
			raw = strings.TrimSpace(c.Param("y.mvt"))
		}
		raw = strings.TrimSuffix(raw, ".mvt")
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < minValue || (maxValue > 0 && parsed > maxValue) {
		managerError(c, http.StatusBadRequest, "invalid "+name)
		c.Abort()
		return 0
	}
	return parsed
}

func csvQuery(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if item := strings.TrimSpace(part); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func stringValue(value interface{}) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}
