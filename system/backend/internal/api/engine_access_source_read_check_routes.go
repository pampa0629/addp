package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/common/middleware/logging"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/models"
	"github.com/gin-gonic/gin"
)

type sourceReadCheckService interface {
	AuthorizeTransferFieldConnection(context.Context, int64, client.TransferFieldConnectionRequest) (*models.Engine, error)
	CheckTransferTopicRead(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error)
	CheckTransferTableWrite(context.Context, engineaccess.Actor, client.TransferTableWriteRequest) (*client.TransferWriteDecision, error)
	CheckTransferTopicExecution(context.Context, engineaccess.Actor, client.TransferTopicReadRequest) (*engineaccess.SourceReadCheck, error)
	CheckTransferFieldRecommendationRead(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error)
	ObserveCurrentSourceRead(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error)
	CheckManagerPGRead(context.Context, int64, client.ManagerPGReadCheckRequest, bool) (*engineaccess.SourceReadCheck, error)
	CheckManagerParquetRead(context.Context, int64, client.ManagerParquetReadCheckRequest) (*engineaccess.SourceReadCheck, error)
	CheckServiceMapPublishRead(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error)
	CheckServiceSource(context.Context, int64, client.ServiceSource) (*engineaccess.SourceReadCheck, error)
	IssueServiceSource(context.Context, int64, client.ServiceSourcePublication) (*engineaccess.SourceReadCheck, error)
	CheckServiceMapRenderRead(context.Context, int64, client.ServiceMapRenderReadRequest) (*engineaccess.SourceReadCheck, error)
	CheckServiceMapRecipient(context.Context, int64, int64) error
	ServiceMembers(context.Context, int64, client.ServiceMemberLookup) ([]client.ServiceMember, error)
	CheckDevelopWorkflowResultRead(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error)
}

type EngineAccessSourceReadCheckHandler struct {
	service           sourceReadCheckService
	decryptConnection func(*models.Engine) (models.ConnectionInfo, error)
}

func RegisterEngineAccessSourceReadCheckRoutes(api *gin.RouterGroup, runtime *IAMRuntime, handler *EngineAccessSourceReadCheckHandler) error {
	if api == nil || runtime == nil || runtime.Authentication == nil || runtime.UserAccessCredential == nil || runtime.ServiceCredential == nil || handler == nil || handler.service == nil || handler.decryptConnection == nil {
		return errors.New("source read check dependencies required")
	}
	tenant, err := middleware.NewIAMContextGuard("tenant")
	if err != nil {
		return err
	}
	credential, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeFirstPartyAccess, middleware.IAMTokenTypeOAuthAccess, middleware.IAMTokenTypeDelegatedAccess)
	if err != nil {
		return err
	}
	delegated, err := sharedauth.NewDelegatedRouteGuard(sharedauth.DelegatedRouteGuardConfig{
		Audience: "manager", RequiredScopes: []string{"data.preview"}, RequiredPermissions: []string{engineaccess.ManagerPreviewReadPermission},
	})
	if err != nil {
		return err
	}
	permission, err := middleware.NewIAMPermissionGuard(engineaccess.ManagerPreviewReadPermission)
	if err != nil {
		return err
	}
	routes := api.Group("/engine-access/read-checks")
	api.POST("/engine-access/read-observations/current-source", observeManagerPreviewTimings, runtime.Authentication, credential, tenant, delegated, permission, handler.ObserveCurrentSource)
	service, err := middleware.NewIAMServiceContextGuard("tenant")
	if err != nil {
		return err
	}
	manager, err := middleware.NewIAMClientGuard("addp-manager")
	if err != nil {
		return err
	}
	machinePermission, err := middleware.NewIAMPermissionGuard("system.manager_pg_read_check.execute")
	if err != nil {
		return err
	}
	routes.POST("/manager-pg-preview", observeManagerPreviewTimings, runtime.Authentication, runtime.ServiceCredential, service, manager, machinePermission, handler.CheckManagerPGPreview)
	routes.POST("/manager-pg-profile-result", runtime.Authentication, runtime.ServiceCredential, service, manager, machinePermission, handler.CheckManagerPGProfileResult)
	parquetPermission, err := middleware.NewIAMPermissionGuard("system.manager_parquet_content.execute")
	if err != nil {
		return err
	}
	routes.POST("/manager-parquet-content", runtime.Authentication, runtime.ServiceCredential, service, manager, parquetPermission, handler.CheckManagerParquetContent)
	developPermission, err := middleware.NewIAMPermissionGuard("develop.task.read", "develop.data_read.execute")
	if err != nil {
		return err
	}
	transferPermission, err := middleware.NewIAMPermissionGuard("transfer.task.create")
	if err != nil {
		return err
	}
	transfer, err := middleware.NewIAMClientGuard("addp-transfer")
	if err != nil {
		return err
	}
	connectionPermission, err := middleware.NewIAMPermissionGuard("system.transfer_field_connection.read")
	if err != nil {
		return err
	}
	api.POST("/engine-access/connections/transfer-field-recommendation", runtime.Authentication, runtime.ServiceCredential, service, transfer, connectionPermission, handler.OpenTransferFieldConnection)
	execute, err := middleware.NewIAMPermissionGuard("transfer.task.execute")
	if err != nil {
		return err
	}
	runtimeExecute, err := middleware.NewIAMPermissionGuard("system.execution_authorization.execute")
	if err != nil {
		return err
	}
	routes.POST("/transfer-topic", runtime.Authentication, runtime.UserAccessCredential, tenant, execute, handler.CheckTransferTopic)
	api.POST("/engine-access/write-checks/transfer-table", runtime.Authentication, runtime.ServiceCredential, service, transfer, runtimeExecute, handler.CheckTransferTableWrite)
	routes.POST("/transfer-topic-execution", runtime.Authentication, runtime.ServiceCredential, service, transfer, runtimeExecute, handler.CheckTransferTopicExecution)
	routes.POST("/transfer-field-recommendation", runtime.Authentication, runtime.UserAccessCredential, tenant, transferPermission, handler.CheckTransferFieldRecommendation)
	api.POST("/engine-access/read-checks/develop-workflow-result", runtime.Authentication, runtime.UserAccessCredential, tenant, developPermission, handler.CheckDevelopWorkflowResult)
	firstParty, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeFirstPartyAccess)
	if err != nil {
		return err
	}
	mapClient, err := middleware.NewIAMClientGuard("addp-service")
	if err != nil {
		return err
	}
	mapPermission, err := middleware.NewIAMPermissionGuard("system.service_map_access.execute")
	if err != nil {
		return err
	}
	routes.POST("/service-map-render", runtime.Authentication, runtime.ServiceCredential, service, mapClient, mapPermission, handler.CheckServiceMapRender)
	routes.POST("/service-source-publication", runtime.Authentication, runtime.ServiceCredential, service, mapClient, mapPermission, handler.IssueServiceSource)
	routes.POST("/service-source", runtime.Authentication, runtime.ServiceCredential, service, mapClient, mapPermission, handler.CheckServiceSource)
	routes.POST("/service-members", runtime.Authentication, runtime.ServiceCredential, service, mapClient, mapPermission, handler.ServiceMembers)
	routes.GET("/service-map-recipient/:membership_id", runtime.Authentication, runtime.ServiceCredential, service, mapClient, mapPermission, handler.CheckServiceMapRecipient)
	mapPublishPermission, err := middleware.NewIAMPermissionGuard(engineaccess.ServiceMapPublishPermission)
	if err != nil {
		return err
	}
	routes.POST("/service-map-publish", runtime.Authentication, firstParty, tenant, mapPublishPermission, handler.CheckServiceMapPublish)

	return nil
}

func observeManagerPreviewTimings(c *gin.Context) {
	ctx, rule := engineaccess.ObserveHostedSourceRuleTiming(c.Request.Context())
	if rule == nil {
		c.Next()
		return
	}

	// Authentication and the final rule snapshot each
	// resolve once and synchronously. Extra or missing resolutions fail evidence.
	var resolutions [2]slog.Value
	count := 0
	ctx = iam.WithAuthContextTiming(ctx, func(timing slog.Value) {
		if count < len(resolutions) {
			resolutions[count] = timing
		}
		count++
	})
	c.Request = c.Request.WithContext(ctx)
	c.Next()
	var identity slog.Attr
	if count == len(resolutions) {
		identity = slog.Group("auth_context_ns",
			slog.Attr{Key: "route", Value: resolutions[0]},
			slog.Attr{Key: "rule_snapshot", Value: resolutions[1]})
	}
	logging.SetCompletionDiagnostics(c, rule.LogGroup(), identity)
}

// ObserveCurrentSource godoc
// @Description Git 历史读取须传入单一精确文件及 git_history_engine_version，限普通用户和有效历史授权。 | For Git history pass one exact file and git_history_engine_version. Requires an ordinary user and a current history grant.
// @Summary 观察当前用户的精确源读取授权 | Observe current precise source read authorization for a user
// @Description 当前 Tenant 第一方或 OAuth API User，以及精确 manager audience 和唯一 data.preview Scope 的真实委托凭据；固定检查 manager.data_item.read，身份与完整源规则共用只读快照。不开放 Service、Resource Ticket 或其它 System API，无 Grant 整体拒绝，不接收自报身份、execution 或 Permission | Current Tenant first-party or OAuth API User, or a real delegated credential with exact manager audience and sole data.preview scope. Fixed manager.data_item.read and complete source rules share one read-only snapshot. Service, Resource Ticket and other System APIs remain unavailable; missing Grants reject the entire set; caller identity, execution and Permission are not accepted
// @Description 成功仅为当次源规则观察，不是完整 Allow、访问令牌或可缓存凭据。此独立观察支持源离线时核查 Grant；PG 实际预览和剖析结果须使用 Manager 专用可信交接入口。本接口不访问源端或 Catalog | Success is a point-in-time source observation, not a complete Allow, access token or cacheable credential. It supports checking Grants while sources are offline; actual PG preview and profile-result reads require the dedicated Manager handoff. This endpoint accesses neither the source nor Catalog
// @Description MinIO 整表 Parquet 每次限普通用户和一个 Meta 整表根，必须持有该 DataItem 当前的精确 read Grant。 | Observing a whole MinIO Parquet dataset requires an ordinary user, one Meta-proven table root and a current exact read Grant on that DataItem.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body engineaccess.SourceReadCheckRequest true "1 至 200 个完整读取目标；受管 FTP/NFS 模型结果须提交同次 expected_source 且仅限普通 User，不支持 query 参数 | 1 to 200 complete read targets; managed FTP/NFS model results require same-decision expected_source and ordinary User; no query parameters"
// @Success 200 {object} engineaccess.SourceReadCheck "当次观察时刻，不授予访问权 | Observation time without granting access"
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse "身份、授权边界或依赖核验失败 | Identity, authorization boundary or dependency validation failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["manager.data_item.read"]
// @Router /engine-access/read-observations/current-source [post]
func (h *EngineAccessSourceReadCheckHandler) ObserveCurrentSource(c *gin.Context) {
	h.check(c, true, h.service.ObserveCurrentSourceRead)
}

func (h *EngineAccessSourceReadCheckHandler) check(c *gin.Context, managerPreview bool, check func(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error)) {
	var request engineaccess.SourceReadCheckRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10)
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil || len(request.Targets) == 0 || len(request.Targets) > 200 {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	if request.GitHistoryEngineVersion != nil && !managerPreview {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	if request.ExpectedSource != nil || request.GitHistoryEngineVersion != nil {
		current, ok := middleware.IAMAuthContextFromGin(c)
		if !ok || current.Principal.Type != "user" || (current.Token.Type != middleware.IAMTokenTypeFirstPartyAccess && current.Token.Type != middleware.IAMTokenTypeOAuthAccess) {
			respondIAMError(c, commonapi.ErrForbidden)
			return
		}
	}
	result, err := check(c.Request.Context(), sharedauth.CanonicalBearerToken(c.GetHeader("Authorization")), request)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	if result == nil || result.ObservedAt.IsZero() {
		respondIAMError(c, errors.New("incomplete source read observation"))
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, result)
}

// CheckDevelopWorkflowResult godoc
// @Summary 检查 Develop 本人工作流结果的当前来源读取权 | Check current source read access for own Develop workflow results
// @Description 仅当前普通 Tenant User，核验全部实际来源的当前 read Grant；不签发执行授权，不接受 Service、委托凭据或 expected_source。 | Current ordinary Tenant User only; recheck all actual source read grants without issuing execution authorization or accepting service/delegated credentials or expected_source.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Param request body engineaccess.SourceReadCheckRequest true "实际来源 ReadSet | Actual source ReadSet"
// @Success 200 {object} engineaccess.SourceReadCheck
// @Failure 400 {object} IAMErrorResponse
// @Failure 401 {object} IAMErrorResponse
// @Failure 403 {object} IAMErrorResponse
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read","develop.data_read.execute"]
// @Router /engine-access/read-checks/develop-workflow-result [post]
func (h *EngineAccessSourceReadCheckHandler) CheckDevelopWorkflowResult(c *gin.Context) {
	h.check(c, false, h.service.CheckDevelopWorkflowResultRead)
}

// CheckTransferTopic godoc
// @Summary 检查 Kafka 主题读取权 | Check Kafka topic read access
// @Description 持续消费或回放准备前检查当前用户读权。 | Check current user access before starting consumption or preparing replay.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body engineaccess.SourceReadCheckRequest true "单个主题 | One topic"
// @Success 200 {object} engineaccess.SourceReadCheck
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task.execute"]
// @Router /engine-access/read-checks/transfer-topic [post]
func (h *EngineAccessSourceReadCheckHandler) CheckTransferTopic(c *gin.Context) {
	h.check(c, false, h.service.CheckTransferTopicRead)
}

// CheckTransferTopicExecution godoc
// @Summary 复核消费或回放的主题读取权 | Verify topic read access during consumption or replay
// @Description 仅 Transfer 根据当前执行租约重核原用户的主题读取权。 | Only Transfer may check the original user's topic access for the current execution lease.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body client.TransferTopicReadRequest true "当前执行和主题 | Current execution and topic"
// @Success 200 {object} engineaccess.SourceReadCheck
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /engine-access/read-checks/transfer-topic-execution [post]
func (h *EngineAccessSourceReadCheckHandler) CheckTransferTopicExecution(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	actor, ok := sourceServiceActor(c, "addp-transfer")
	if !ok {
		return
	}
	var request client.TransferTopicReadRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	result, err := h.service.CheckTransferTopicExecution(c.Request.Context(), actor.Actor, request)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// CheckTransferFieldRecommendation godoc
// @Summary 核对字段推荐源表读取权 | Check source table read access for Transfer field recommendations
// @Description 当前普通租户用户对一张源表的当次 read Grant 检查，用于读表前及交付统计前，不签发访问凭据。 | Checks the current tenant user's read Grant for one table before scanning and before releasing statistics. Issues no credential.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body engineaccess.SourceReadCheckRequest true "一张表的精确目录路径 | Exactly one native table path"
// @Success 200 {object} engineaccess.SourceReadCheck
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task.create"]
// @Router /engine-access/read-checks/transfer-field-recommendation [post]
func (h *EngineAccessSourceReadCheckHandler) CheckTransferFieldRecommendation(c *gin.Context) {
	h.check(c, false, h.service.CheckTransferFieldRecommendationRead)
}

// OpenTransferFieldConnection godoc
// @Summary 获取字段推荐源表连接 | Obtain a source connection for field recommendation
// @Description 仅 Transfer 租户服务可请求；同租户原用户须有建任务权限和源表当前读权，源引擎修订号必须匹配。响应只供本次扫描使用。 | Transfer tenant service only. Requires the original tenant user, task creation permission, current table read Grant and matching engine revision. Use the connection only for this scan.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body client.TransferFieldConnectionRequest true "原用户凭据、表路径和引擎版本 | Original user credential, table path and engine revision"
// @Success 200 {object} client.TransferFieldConnection
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.transfer_field_connection.read"]
// @Router /engine-access/connections/transfer-field-recommendation [post]
func (h *EngineAccessSourceReadCheckHandler) OpenTransferFieldConnection(c *gin.Context) {
	var request client.TransferFieldConnectionRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10)
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil || request.UserCredential == "" {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	engine, err := h.service.AuthorizeTransferFieldConnection(c.Request.Context(), int64(tenant), request)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	conn, err := h.decryptConnection(engine)
	if err != nil {
		respondIAMError(c, errors.New("source connection unavailable"))
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, client.TransferFieldConnection{ConnectionInfo: conn})
}

// CheckServiceMapRender godoc
// @Summary 核验已发布地图的来源读取权 | Check source reads for a published map
// @Description 仅接受 addp-service 的租户服务身份。按发布记录复核原发布人对全部来源的当前权限。 | Only the addp-service tenant identity may check current source read grants using the stored publication.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body client.ServiceMapRenderReadRequest true "已发布定义的原发布人和来源 | Publisher and sources from the published definition"
// @Success 200 {object} engineaccess.SourceReadCheck
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.service_map_access.execute"]
// @Router /engine-access/read-checks/service-map-render [post]
func (h *EngineAccessSourceReadCheckHandler) CheckServiceMapRender(c *gin.Context) {
	var request client.ServiceMapRenderReadRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10)
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	check, err := h.service.CheckServiceMapRenderRead(c.Request.Context(), int64(tenant), request)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, check)
}

// CheckServiceMapRecipient godoc
// @Summary 核验地图调用授权接收方 | Check a map access grant recipient
// @Description 仅接受 addp-service 的租户服务身份，核对指定成员是本租户有效用户。 | Only the addp-service tenant identity may check whether the membership represents an active user in its tenant.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Security BearerAuth
// @Param membership_id path string true "租户成员 ID | Tenant membership ID"
// @Success 204
// @Failure 400,401,403,500 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.service_map_access.execute"]
// @Router /engine-access/read-checks/service-map-recipient/{membership_id} [get]
func (h *EngineAccessSourceReadCheckHandler) CheckServiceMapRecipient(c *gin.Context) {
	membership, err := commonapi.BindIDParam(c, "membership_id")
	if err != nil {
		return
	}
	_, tenant, _, err := iamTenantActor(c)
	if err == nil {
		err = h.service.CheckServiceMapRecipient(c.Request.Context(), int64(tenant), int64(membership))
	}
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusNoContent)
}

// CheckServiceMapPublish godoc
// @Summary 核验地图服务发布的来源读取权 | Check sources for map service publication
// @Description 复核第一方租户用户当前的功能权限和所有绑定来源的读权。 | Check the first-party tenant user's current function permission and read access to all bound sources.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body engineaccess.SourceReadCheckRequest true "SMWU 及其 UDB 目标，或一个 PostGIS 普通表 | An SMWU with its UDB targets, or one ordinary PostGIS table"
// @Success 200 {object} engineaccess.SourceReadCheck
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.publish"]
// @Router /engine-access/read-checks/service-map-publish [post]
func (h *EngineAccessSourceReadCheckHandler) CheckServiceMapPublish(c *gin.Context) {
	h.check(c, false, h.service.CheckServiceMapPublishRead)
}

// CheckManagerParquetContent godoc
// @Summary 核验 Manager 单对象 Parquet 快显与下载权限 | Check Manager single-object Parquet quick view and download access
// @Description 仅 addp-manager 租户服务可调用。使用同租户普通用户或 Manager 浏览器资源票据，按 Meta 的现行单对象 Parquet 边界和同一 MinIO 引擎版本核验当前读取权。仅返回当次观察时间。 | Only the addp-manager tenant service may call this operation. Check current read access for a same-tenant ordinary user or Manager browser resource ticket against the current Meta single-object Parquet boundary and matching MinIO engine revision. Returns only the observation time.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body client.ManagerParquetReadCheckRequest true "原请求凭据、精确对象路径和引擎版本 | Original request credential, exact object path and engine revision"
// @Success 200 {object} engineaccess.SourceReadCheck "当次观察时间 | Current observation time"
// @Failure 400,401,403,500,503 {object} IAMErrorResponse "身份、边界或依赖核验失败 | Identity, boundary or dependency check failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.manager_parquet_content.execute"]
// @Router /engine-access/read-checks/manager-parquet-content [post]
func (h *EngineAccessSourceReadCheckHandler) CheckManagerParquetContent(c *gin.Context) {
	var request client.ManagerParquetReadCheckRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil || request.UserCredential == "" {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	result, err := h.service.CheckManagerParquetRead(c.Request.Context(), int64(tenant), request)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	if result == nil || result.ObservedAt.IsZero() {
		respondIAMError(c, errors.New("incomplete source read observation"))
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, result)
}

// ServiceMembers godoc
// @Summary 检索服务授权的有效成员或批量解析已授权成员 | Find active service recipients or resolve existing grants
// @Description 仅供 addp-service 按当前租户查询。关键词最多返回 20 人，批量解析最多 100 个成员 ID。 | Only addp-service in its current tenant. Up to 20 matches or 100 membership IDs per lookup.
// @Tags 源数据读取检查 | Source Data Read Checks
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param request body client.ServiceMemberLookup true "姓名或账号关键词，或已有授权的成员 ID | Name or username term, or existing membership IDs"
// @Success 200 {array} client.ServiceMember
// @Failure 400,401,403,500 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.service_map_access.execute"]
// @Router /engine-access/read-checks/service-members [post]
func (h *EngineAccessSourceReadCheckHandler) ServiceMembers(c *gin.Context) {
	commonapi.NoStore(c)
	var request client.ServiceMemberLookup
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	rows, err := h.service.ServiceMembers(c.Request.Context(), int64(tenant), request)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.JSON(http.StatusOK, rows)
}

// CheckTransferTableWrite godoc
// @Summary 核验普通任务目标表写入权 | Check bounded table write access
// @Description 仅 Transfer 可预检待领取的普通原生表任务，或按当前租约复核原用户的目标表写权。预检仅返回有效时段。普通原生表任务同时核验全部源表读权。 | Only Transfer may preflight a pending standalone native table task for its admission window or recheck the original user's target write access under the current execution lease. Bounded native table transfers also require read access to every source table.
// @Tags 目标表写入检查 | Table Write Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body client.TransferTableWriteRequest true "当前执行和目标表 | Current execution and target table"
// @Success 200 {object} client.TransferWriteDecision
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /engine-access/write-checks/transfer-table [post]
func (h *EngineAccessSourceReadCheckHandler) CheckTransferTableWrite(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	actor, ok := sourceServiceActor(c, "addp-transfer")
	if !ok {
		return
	}
	var request client.TransferTableWriteRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	result, err := h.service.CheckTransferTableWrite(c.Request.Context(), actor.Actor, request)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// CheckServiceSource godoc
// @Summary 核验服务版本的来源读取权 | Check a service revision source grant
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body client.ServiceSource true "服务版本与受管来源 | Service revision and managed source"
// @Success 200 {object} engineaccess.SourceReadCheck
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.service_map_access.execute"]
// @Router /engine-access/read-checks/service-source [post]
func (h *EngineAccessSourceReadCheckHandler) CheckServiceSource(c *gin.Context) {
	var request client.ServiceSource
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10)
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	check, err := h.service.CheckServiceSource(c.Request.Context(), int64(tenant), request)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, check)
}

// IssueServiceSource godoc
// @Summary 按发布人当前资格办理来源读取授权 | Issue a source grant at publication
// @Tags 源数据读取检查 | Source Data Read Checks
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body client.ServiceSourcePublication true "服务版本与受管来源 | Service revision and managed source"
// @Success 200 {object} engineaccess.SourceReadCheck
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.service_map_access.execute"]
// @Router /engine-access/read-checks/service-source-publication [post]
func (h *EngineAccessSourceReadCheckHandler) IssueServiceSource(c *gin.Context) {
	var request client.ServiceSourcePublication
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10)
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	check, err := h.service.IssueServiceSource(c.Request.Context(), int64(tenant), request)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, check)
}
