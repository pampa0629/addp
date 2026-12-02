package api

import (
	"errors"
	"net/http"
	"strconv"

	commonapi "github.com/addp/common/api"
	commoni18n "github.com/addp/common/middleware/i18n"
	servicei18n "github.com/addp/service/i18n"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
)

// ============================================================================
// TileServiceHandler 瓦片服务 HTTP 处理器
// ============================================================================

type TileServiceHandler struct {
	tileServiceService *service.TileServiceService
}

func NewTileServiceHandler(tileServiceService *service.TileServiceService) *TileServiceHandler {
	return &TileServiceHandler{
		tileServiceService: tileServiceService,
	}
}

// ============================================================================
// 瓦片服务 CRUD
// ============================================================================

// CreateTileService 创建瓦片服务
// @Summary 创建瓦片服务 | Create tile service
// @Tags TileService
// @Accept json
// @Produce json
// @Param body body models.CreateTileServiceRequest true "创建瓦片服务请求 | Create tile service request"
// @Success 201 {object} models.TileServiceDTO "已创建的瓦片服务 | Created tile service"
// @Failure 409 {object} map[string]string "瓦片服务名已被占用 | Tile service name already in use"
// @Failure 503 {object} map[string]string "绑定服务引擎不可用 | Bound serving engine unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.create"]
// @Router /tile [post]
func (h *TileServiceHandler) CreateTileService(c *gin.Context) {
	// 1. 解析请求体
	var req models.CreateTileServiceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body: " + err.Error()})
		return
	}

	// 2. 调用服务层创建瓦片服务
	tileServiceDTO, err := h.tileServiceService.CreateService(c.Request.Context(),
		&req,
		tenantIDValue(c),
		userIDValue(c),
	)
	if err != nil {
		// 根据错误类型返回不同状态码
		if errors.Is(err, service.ErrTileProtocol) {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgTileProtocolInvalid)})
			return
		}
		if errors.Is(err, commonapi.ErrConflict) {
			c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, servicei18n.MsgServiceNameExists)})
			return
		}
		if err.Error() == "first_layer is required" {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgLayerRequired)})
			return
		}
		if errors.Is(err, service.ErrServingUnavailable) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, servicei18n.MsgServingUnavailable)})
			return
		}
		// 其他错误返回 500
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 4. 返回创建结果
	c.JSON(http.StatusCreated, tileServiceDTO)
}

// GetTileService 获取瓦片服务详情
// @Summary 获取瓦片服务详情 | Get tile service details
// @Tags TileService
// @Produce json
// @Param id path int true "服务 ID | Service ID"
// @Success 200 {object} models.TileServiceDTO "瓦片服务详情 | Tile service details"
// @Failure 404 {object} map[string]string "当前租户中服务不存在 | Service not found in current tenant"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /tile/{id} [get]
func (h *TileServiceHandler) GetTileService(c *gin.Context) {
	// 1. 解析路径参数
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ID"})
		return
	}

	// 2. 调用服务层获取瓦片服务
	tileServiceDTO, err := h.tileServiceService.GetService(uint(id), tenantIDValue(c))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
		return
	}

	// 3. 返回服务详情
	c.JSON(http.StatusOK, tileServiceDTO)
}

// GetTileServiceByName 根据名称获取瓦片服务
// @Summary 根据名称获取瓦片服务 | Get tile service by name
// @Tags TileService
// @Produce json
// @Param serviceName path string true "服务名称 | Service name"
// @Success 200 {object} models.TileServiceDTO "瓦片服务详情 | Tile service details"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /tile/by-name/{serviceName} [get]
func (h *TileServiceHandler) GetTileServiceByName(c *gin.Context) {
	// 1. 解析路径参数
	serviceName := c.Param("serviceName")

	// 2. 调用服务层获取瓦片服务
	tileServiceDTO, err := h.tileServiceService.GetServiceByNameAndTenant(serviceName, tenantIDValue(c))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
		return
	}

	// 4. 返回服务详情
	c.JSON(http.StatusOK, tileServiceDTO)
}

// ListTileServices 列出租户下的所有瓦片服务
// @Summary 列出瓦片服务 | List tile services
// @Tags TileService
// @Produce json
// @Param offset query int false "偏移量 | Offset" default(0)
// @Param limit query int false "限制数量 | Limit" default(20)
// @Success 200 {object} map[string]interface{} "瓦片服务列表 | Tile service list"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /tile [get]
func (h *TileServiceHandler) ListTileServices(c *gin.Context) {
	// 1. 解析查询参数
	offsetStr := c.DefaultQuery("offset", "0")
	limitStr := c.DefaultQuery("limit", "20")

	offset, err := strconv.Atoi(offsetStr)
	if err != nil || offset < 0 {
		offset = 0
	}

	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit <= 0 {
		limit = 20
	}

	// 2. 调用服务层列出瓦片服务
	services, total, err := h.tileServiceService.ListServices(tenantIDValue(c), offset, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 4. 返回列表结果
	c.JSON(http.StatusOK, gin.H{
		"data":   services,
		"total":  total,
		"offset": offset,
		"limit":  limit,
	})
}

// SearchTileServices 搜索瓦片服务
// @Summary 搜索瓦片服务 | Search tile services
// @Tags TileService
// @Produce json
// @Param keyword query string true "搜索关键词 | Search keyword"
// @Param offset query int false "偏移量 | Offset" default(0)
// @Param limit query int false "限制数量 | Limit" default(20)
// @Success 200 {object} map[string]interface{} "搜索结果 | Search results"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /tile/search [get]
func (h *TileServiceHandler) SearchTileServices(c *gin.Context) {
	// 1. 解析查询参数
	keyword := c.Query("keyword")
	if keyword == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "keyword is required"})
		return
	}

	offsetStr := c.DefaultQuery("offset", "0")
	limitStr := c.DefaultQuery("limit", "20")

	offset, err := strconv.Atoi(offsetStr)
	if err != nil || offset < 0 {
		offset = 0
	}

	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit <= 0 {
		limit = 20
	}

	// 2. 调用服务层搜索瓦片服务
	services, total, err := h.tileServiceService.SearchServices(tenantIDValue(c), keyword, offset, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 4. 返回搜索结果
	c.JSON(http.StatusOK, gin.H{
		"data":    services,
		"total":   total,
		"offset":  offset,
		"limit":   limit,
		"keyword": keyword,
	})
}

// UpdateTileService 更新瓦片服务
// @Summary 更新瓦片服务 | Update tile service
// @Tags TileService
// @Accept json
// @Produce json
// @Param id path int true "服务 ID | Service ID"
// @Param body body models.UpdateTileServiceRequest true "更新瓦片服务请求 | Update tile service request"
// @Success 200 {object} models.TileServiceDTO "已更新的瓦片服务 | Updated tile service"
// @Failure 404 {object} map[string]string "当前租户中服务不存在 | Service not found in current tenant"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /tile/{id} [put]
func (h *TileServiceHandler) UpdateTileService(c *gin.Context) {
	// 1. 解析路径参数
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ID"})
		return
	}

	// 2. 解析请求体
	var req models.UpdateTileServiceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body: " + err.Error()})
		return
	}

	// 3. 调用服务层更新瓦片服务
	tileServiceDTO, err := h.tileServiceService.UpdateService(uint(id), tenantIDValue(c), &req)
	if err != nil {
		if errors.Is(err, service.ErrTileProtocol) {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgTileProtocolInvalid)})
			return
		}
		if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 4. 返回更新结果
	c.JSON(http.StatusOK, tileServiceDTO)
}

// DeleteTileService 删除瓦片服务
// @Summary 删除瓦片服务 | Delete tile service
// @Tags TileService
// @Produce json
// @Param id path int true "服务 ID | Service ID"
// @Success 204 "删除成功 | Deleted successfully"
// @Failure 404 {object} map[string]string "当前租户中服务不存在 | Service not found in current tenant"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.delete"]
// @Router /tile/{id} [delete]
func (h *TileServiceHandler) DeleteTileService(c *gin.Context) {
	// 1. 解析路径参数
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ID"})
		return
	}

	// 2. 调用服务层删除瓦片服务
	if err := h.tileServiceService.DeleteService(uint(id), tenantIDValue(c)); err != nil {
		if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 3. 返回成功
	c.Status(http.StatusNoContent)
}

// ============================================================================
// 图层管理
// ============================================================================

// AddLayer 为服务添加新图层
// @Summary 添加图层 | Add layer
// @Tags TileService
// @Accept json
// @Produce json
// @Param serviceId path int true "服务 ID | Service ID"
// @Param body body models.CreateTileLayerRequest true "创建图层请求 | Create layer request"
// @Success 201 {object} models.TileServiceLayerDTO "已创建的图层 | Created layer"
// @Failure 404 {object} map[string]string "当前租户中服务不存在 | Service not found in current tenant"
// @Failure 503 {object} map[string]string "绑定服务引擎不可用 | Bound serving engine unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /tile-layers/{serviceId} [post]
func (h *TileServiceHandler) AddLayer(c *gin.Context) {
	// 1. 解析路径参数
	serviceIDStr := c.Param("serviceId")
	serviceID, err := strconv.ParseUint(serviceIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ID"})
		return
	}

	// 2. 解析请求体
	var req models.CreateTileLayerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body: " + err.Error()})
		return
	}

	// 3. 调用服务层添加图层
	layerDTO, err := h.tileServiceService.AddLayer(c.Request.Context(), uint(serviceID), tenantIDValue(c), &req)
	if err != nil {
		if errors.Is(err, service.ErrServingUnavailable) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, servicei18n.MsgServingUnavailable)})
			return
		}
		if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 4. 返回创建结果
	c.JSON(http.StatusCreated, layerDTO)
}

// GetLayer 获取图层详情
// @Summary 获取图层详情 | Get layer details
// @Tags TileService
// @Produce json
// @Param serviceId path int true "服务 ID | Service ID"
// @Param layerId path int true "图层 ID | Layer ID"
// @Success 200 {object} models.TileServiceLayerDTO "图层详情 | Layer details"
// @Failure 404 {object} map[string]string "当前租户中图层不存在 | Layer not found in current tenant"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /tile-layers/{serviceId}/{layerId} [get]
func (h *TileServiceHandler) GetLayer(c *gin.Context) {
	serviceID, ok := tileServiceID(c)
	if !ok {
		return
	}
	// 1. 解析路径参数
	layerIDStr := c.Param("layerId")
	layerID, err := strconv.ParseUint(layerIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid layer ID"})
		return
	}

	// 2. 调用服务层获取图层
	layerDTO, err := h.tileServiceService.GetLayer(uint(layerID), serviceID, tenantIDValue(c))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Layer not found"})
		return
	}

	// 3. 返回图层详情
	c.JSON(http.StatusOK, layerDTO)
}

// ListLayers 列出服务下的所有图层
// @Summary 列出图层 | List layers
// @Tags TileService
// @Produce json
// @Param serviceId path int true "服务 ID | Service ID"
// @Success 200 {object} []models.TileServiceLayerDTO "图层列表 | Layer list"
// @Failure 404 {object} map[string]string "当前租户中服务不存在 | Service not found in current tenant"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /tile-layers/{serviceId} [get]
func (h *TileServiceHandler) ListLayers(c *gin.Context) {
	// 1. 解析路径参数
	serviceIDStr := c.Param("serviceId")
	serviceID, err := strconv.ParseUint(serviceIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ID"})
		return
	}

	// 2. 调用服务层列出图层
	layers, err := h.tileServiceService.ListLayers(uint(serviceID), tenantIDValue(c))
	if err != nil {
		if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 3. 返回图层列表
	c.JSON(http.StatusOK, layers)
}

// UpdateLayer 更新图层
// @Summary 更新图层 | Update layer
// @Tags TileService
// @Accept json
// @Produce json
// @Param serviceId path int true "服务 ID | Service ID"
// @Param layerId path int true "图层 ID | Layer ID"
// @Param body body models.UpdateTileLayerRequest true "更新图层请求 | Update layer request"
// @Success 200 {object} models.TileServiceLayerDTO "已更新的图层 | Updated layer"
// @Failure 404 {object} map[string]string "当前租户中图层不存在 | Layer not found in current tenant"
// @Failure 503 {object} map[string]string "绑定服务引擎不可用 | Bound serving engine unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /tile-layers/{serviceId}/{layerId} [put]
func (h *TileServiceHandler) UpdateLayer(c *gin.Context) {
	serviceID, ok := tileServiceID(c)
	if !ok {
		return
	}
	// 1. 解析路径参数
	layerIDStr := c.Param("layerId")
	layerID, err := strconv.ParseUint(layerIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid layer ID"})
		return
	}

	// 2. 解析请求体
	var req models.UpdateTileLayerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body: " + err.Error()})
		return
	}

	// 3. 调用服务层更新图层
	layerDTO, err := h.tileServiceService.UpdateLayer(c.Request.Context(), uint(layerID), serviceID, tenantIDValue(c), &req)
	if err != nil {
		if errors.Is(err, service.ErrServingUnavailable) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, servicei18n.MsgServingUnavailable)})
			return
		}
		if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Layer not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 4. 返回更新结果
	c.JSON(http.StatusOK, layerDTO)
}

// DeleteLayer 删除图层
// @Summary 删除图层 | Delete layer
// @Tags TileService
// @Produce json
// @Param serviceId path int true "服务 ID | Service ID"
// @Param layerId path int true "图层 ID | Layer ID"
// @Success 204 "删除成功 | Deleted successfully"
// @Failure 404 {object} map[string]string "当前租户中图层不存在 | Layer not found in current tenant"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /tile-layers/{serviceId}/{layerId} [delete]
func (h *TileServiceHandler) DeleteLayer(c *gin.Context) {
	serviceID, ok := tileServiceID(c)
	if !ok {
		return
	}
	// 1. 解析路径参数
	layerIDStr := c.Param("layerId")
	layerID, err := strconv.ParseUint(layerIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid layer ID"})
		return
	}

	// 2. 调用服务层删除图层
	if err := h.tileServiceService.DeleteLayer(uint(layerID), serviceID, tenantIDValue(c)); err != nil {
		if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Layer not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 3. 返回成功
	c.Status(http.StatusNoContent)
}

func tileServiceID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("serviceId"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ID"})
		return 0, false
	}
	return uint(id), true
}

// ListServingEngines lists tile publishing choices for the current tenant.
// @Summary 列出瓦片服务引擎 | List tile serving engines
// @Tags TileService
// @Produce json
// @Success 200 {object} object{data=[]service.TileServingEngineOption}
// @Failure 503 {object} map[string]string "服务引擎目录不可用 | Serving engine catalog unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.create"]
// @Router /tile/serving-engines [get]
func (h *TileServiceHandler) ListServingEngines(c *gin.Context) {
	options, err := h.tileServiceService.ListServingEngines(c.Request.Context(), tenantIDValue(c))
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, servicei18n.MsgServingUnavailable)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": options})
}
