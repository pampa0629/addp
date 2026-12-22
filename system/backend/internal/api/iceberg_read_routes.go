package api

import (
	"net/http"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
)

type icebergReadHandler struct{ service *service.IcebergReadService }

func registerIcebergReads(api *gin.RouterGroup, runtime *IAMRuntime, h icebergReadHandler) error {
	tenant, err := middleware.NewIAMServiceContextGuard("tenant")
	if err != nil {
		return err
	}
	issue, err := middleware.NewIAMPermissionGuard("system.iceberg_read.create")
	if err != nil {
		return err
	}
	redeem, err := middleware.NewIAMPermissionGuard("system.iceberg_read.read")
	if err != nil {
		return err
	}
	group := api.Group("/engine-access/iceberg-reads")
	group.Use(runtime.Authentication, runtime.ServiceCredential, tenant)
	group.POST("/issue", issue, h.Issue)
	group.POST("/redeem", redeem, h.Redeem)
	return nil
}

func icebergReadCaller(c *gin.Context, body any) (uint, string, bool) {
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10)
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, body) != nil {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return 0, "", false
	}
	_, tenant, _, err := iamTenantActor(c)
	auth, ok := middleware.IAMAuthContextFromGin(c)
	if err != nil || !ok || auth.Principal.Type != "service_principal" || auth.Client.ClientID == nil {
		respondExecutionAuthorizationError(c, commonapi.ErrForbidden)
		return 0, "", false
	}
	return tenant, *auth.Client.ClientID, true
}

// Issue godoc
// @Summary 为指定运行时签发单表读取引用 | Issue an exact table read reference for one runtime
// @Description Manager 或 Develop 提交原操作证明、冻结的字段选择、Develop 的有序 AND 过滤组、分组键、组数上限或统计项及源结构和本地保护事实。System 核对当前 Grant、Meta 表 UUID 和有序字段身份。 | System verifies the original operation, current Grant, Meta table UUID and ordered source schema against the owner’s frozen selection, ordered Develop filter groups, grouping keys, group limit, aggregate measures and protection facts.
// @Tags Iceberg
// @Accept json
// @Produce json
// @Param request body client.IcebergReadIntent true "源表与操作证明 | Source table and operation proof"
// @Success 200 {object} client.IcebergReadReference
// @Failure 400,401,403,409,503 {object} IAMErrorResponse
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.iceberg_read.create"]
// @Router /engine-access/iceberg-reads/issue [post]
func (h icebergReadHandler) Issue(c *gin.Context) {
	var req client.IcebergReadIntent
	tenant, owner, ok := icebergReadCaller(c, &req)
	if !ok {
		return
	}
	if owner != "addp-manager" && owner != "addp-develop" {
		respondExecutionAuthorizationError(c, commonapi.ErrForbidden)
		return
	}
	result, err := h.service.Issue(c.Request.Context(), tenant, owner, req)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// Redeem godoc
// @Summary 计算运行时兑换单表凭据 | Redeem an exact table lease as the nominated runtime
// @Description 仅固定租户的 DuckDB 或 Spark 服务身份可用一次性引用，兑换时复核原权限、字段及保护事实，服务端核对 Catalog 当前结构。显式选列或聚合需要运行时声明对应能力，过滤组数和分组键数分别不得超过运行时声明的上限。 | Only the nominated runtime may redeem after a fresh authorization, protection and field check against Meta and the live Catalog. Require support for the requested projection or aggregation and independent capacity for all filter groups and grouping keys.
// @Tags Iceberg
// @Accept json
// @Produce json
// @Param request body client.IcebergReadRedemption true "本次执行的引用 | Execution-bound reference"
// @Success 200 {object} client.IcebergRuntimeRead
// @Failure 400,401,403,409,503 {object} IAMErrorResponse
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.iceberg_read.read"]
// @Router /engine-access/iceberg-reads/redeem [post]
func (h icebergReadHandler) Redeem(c *gin.Context) {
	var req client.IcebergReadRedemption
	tenant, runtime, ok := icebergReadCaller(c, &req)
	if !ok {
		return
	}
	result, err := h.service.Redeem(c.Request.Context(), tenant, runtime, req)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
