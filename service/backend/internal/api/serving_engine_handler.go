package api

import (
	"net/http"

	commoni18n "github.com/addp/common/middleware/i18n"
	servicei18n "github.com/addp/service/i18n"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
)

type servingEngineHandler struct{ catalog *service.ServingEngineCatalog }

// List returns the current tenant's registered choices for a service type.
// @Summary 按服务类型列出服务引擎 | List serving engines for a service type
// @Tags ServingEngine
// @Param service_type query string true "服务类型 | Service type" Enums(map,tile)
// @Failure 400 {object} map[string]string "服务类型无效 | Invalid service type"
// @Produce json
// @Success 200 {object} object{data=[]service.ServingEngineOption}
// @Failure 503 {object} map[string]string "服务引擎目录不可用 | Serving engine catalog unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.create"]
// @Router /serving-engines [get]
func (h servingEngineHandler) List(c *gin.Context) {
	kind := c.Query("service_type")
	if kind != "map" && kind != "tile" {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, commoni18n.MsgInvalidParams)})
		return
	}
	options, err := h.catalog.List(c.Request.Context(), tenantIDValue(c), kind)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, servicei18n.MsgServingUnavailable)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": options})
}
