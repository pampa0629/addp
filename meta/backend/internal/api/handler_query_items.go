package api

import (
	"errors"
	commoni18n "github.com/addp/common/middleware/i18n"
	metai18n "github.com/addp/meta/i18n"
	"gorm.io/gorm"
	"net/http"
	"strconv"

	commonAuth "github.com/addp/common/middleware/auth"
	"github.com/addp/meta/internal/models"
	"github.com/gin-gonic/gin"
)

var _ = models.MetaItemLite{}

// GetNodeItems 获取节点下的数据项
// @Summary 获取节点数据项 | Get node items
// @Description 获取指定节点下的数据项 | Get metadata items under a node
// @Description PG 用户查询按当前 metadata_read/read 权限过滤，仅返回身份与结构，不含样本、源数据统计或原始 attributes；不可见单项与不存在均返回 404；受控机器事实查询保留既有契约 | PG user queries enforce current metadata_read/read visibility and return identity and structure only, without samples, source statistics or raw attributes; hidden and absent single targets both return 404; guarded machine facts retain their contract
// @Tags Meta Query
// @Produce json
// @Param node_id path int true "节点ID | Node ID"
// @Success 200 {array} models.MetaItemLite "数据项列表 | Items"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 500 {object} map[string]interface{} "服务器内部错误 | Internal server error"
// @Failure 401 {object} map[string]interface{} "认证失效 | Invalid credential"
// @Failure 403 {object} map[string]interface{} "无查询权限 | Query forbidden"
// @Failure 503 {object} map[string]interface{} "授权核验不可用 | Authorization check unavailable"
// @Failure 404 {object} map[string]interface{} "目标不存在或不可见 | Target absent or hidden"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["meta.catalog.read"]
// @Router /nodes/{node_id}/items [get]
// @Security BearerAuth
func (h *Handler) GetNodeItems(c *gin.Context) {
	tenantID := commonAuth.GetTenantID(c)

	nodeIDStr := c.Param("node_id")
	nodeID, err := strconv.ParseUint(nodeIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid node_id"})
		return
	}

	parent, err := h.metadataQueryService.GetMetaNodeByID(tenantID, uint(nodeID))
	if err == nil {
		_, err = h.visibleMetadataNode(c, parent)
	}
	if err != nil {
		h.respondMetadataQueryError(c, err)
		return
	}

	items, err := h.metadataQueryService.GetNodeItems(tenantID, uint(nodeID))
	if err != nil {
		h.respondMetadataQueryError(c, err)
		return
	}

	items, err = h.resourceTreeService.FilterMetadataItems(h.metadataBrowsingContext(c), tenantID, items)
	if err != nil {
		h.respondMetadataQueryError(c, err)
		return
	}
	c.JSON(http.StatusOK, items)
}

// QueryItemByCatalogPath 按 catalog path 查询数据项
// @Summary 按 catalog path 查询数据项 | Query item by catalog path
// @Description 按引擎和 catalog path 查询数据项 | Query metadata item by engine and catalog path
// @Description PG 用户查询按当前 metadata_read/read 权限过滤，仅返回身份与结构，不含样本、源数据统计或原始 attributes；不可见单项与不存在均返回 404；受控机器事实查询保留既有契约 | PG user queries enforce current metadata_read/read visibility and return identity and structure only, without samples, source statistics or raw attributes; hidden and absent single targets both return 404; guarded machine facts retain their contract
// @Tags Meta Query
// @Produce json
// @Param engine_id query int true "存储引擎ID | Engine ID"
// @Param catalog_path query string true "Catalog path"
// @Success 200 {object} models.MetaItemLite "数据项详情 | Item detail"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 404 {object} map[string]interface{} "数据项不存在 | Item not found"
// @Failure 500 {object} map[string]interface{} "结构事实查询失败 | Structure facts query failed"
// @Failure 401 {object} map[string]interface{} "认证失效 | Invalid credential"
// @Failure 403 {object} map[string]interface{} "无查询权限 | Query forbidden"
// @Failure 503 {object} map[string]interface{} "授权核验不可用 | Authorization check unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["meta.catalog.read"]
// @Router /items/by-catalog-path [get]
// @Security BearerAuth
func (h *Handler) QueryItemByCatalogPath(c *gin.Context) {
	tenantID := commonAuth.GetTenantID(c)

	engineIDStr := c.Query("engine_id")
	engineID, err := strconv.ParseUint(engineIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid engine_id"})
		return
	}

	catalogPath := c.Query("catalog_path")
	if catalogPath == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing catalog_path parameter"})
		return
	}

	item, err := h.metadataQueryService.GetItemByCatalogPath(tenantID, uint(engineID), catalogPath)
	if err != nil {
		respondItemSnapshotReadError(c, err)
		return
	}

	item, err = h.visibleMetadataItem(c, item)
	if err != nil {
		h.respondMetadataQueryError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

// GetItemByID 按 ID 查询 MetaItem
// @Summary 获取数据项详情 | Get item detail
// @Description 按数据项 ID 获取元数据项详情 | Get metadata item detail by ID
// @Description PG 用户查询按当前 metadata_read/read 权限过滤，仅返回身份与结构，不含样本、源数据统计或原始 attributes；不可见单项与不存在均返回 404；受控机器事实查询保留既有契约 | PG user queries enforce current metadata_read/read visibility and return identity and structure only, without samples, source statistics or raw attributes; hidden and absent single targets both return 404; guarded machine facts retain their contract
// @Description 可见 SMWU 的结构投影通过 attributes.format_info.smwu.map_names 返回地图名称，来源绑定仅供受控机器查询 | The visible SMWU structure exposes map names at attributes.format_info.smwu.map_names; source bindings are available only to guarded machine queries
// @Description 用户读取可见数据项时附带同租户登记的引擎名称，名称不可用时省略 | User reads of visible items include the registered engine name in the current tenant when available
// @Tags Meta Query
// @Produce json
// @Param item_id path int true "数据项ID | Item ID"
// @Success 200 {object} models.MetaItemDetail "数据项详情 | Item detail"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 404 {object} map[string]interface{} "数据项不存在 | Item not found"
// @Failure 500 {object} map[string]interface{} "结构事实查询失败 | Structure facts query failed"
// @Failure 401 {object} map[string]interface{} "认证失效 | Invalid credential"
// @Failure 403 {object} map[string]interface{} "无查询权限 | Query forbidden"
// @Failure 503 {object} map[string]interface{} "授权核验不可用 | Authorization check unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["meta.catalog.read"]
// @Router /items/{item_id} [get]
// @Security BearerAuth
func (h *Handler) GetItemByID(c *gin.Context) {
	tenantID := commonAuth.GetTenantID(c)

	itemIDStr := c.Param("item_id")
	itemID, err := strconv.ParseUint(itemIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid item_id"})
		return
	}

	item, err := h.metadataQueryService.GetItemByID(tenantID, uint(itemID))
	if err != nil {
		respondItemSnapshotReadError(c, err)
		return
	}

	item, err = h.visibleMetadataItem(c, item)
	if err != nil {
		h.respondMetadataQueryError(c, err)
		return
	}
	detail := models.MetaItemDetail{MetaItemLite: *item}
	if auth, ok := commonAuth.AuthContextFromGin(c); ok && auth.Principal.Type == "user" {
		// Reuse the tenant engine lookup already used by the visibility check.
		if engine, err := h.engineService.GetResourceByIDWithContext(c.Request.Context(), item.EngineID, tenantID); err == nil {
			detail.EngineName = engine.Name
		}
	}
	c.JSON(http.StatusOK, detail)
}

// GetItemAncestors 获取数据项祖先链
// @Summary 获取数据项祖先链 | Get item ancestor chain
// @Description 按数据项 ID 获取数据项及 root 到其父节点的元数据节点链 | Get item and metadata node chain from root to its parent node by item ID
// @Description PG 用户查询按当前 metadata_read/read 权限过滤，仅返回身份与结构，不含样本、源数据统计或原始 attributes；不可见单项与不存在均返回 404；受控机器事实查询保留既有契约 | PG user queries enforce current metadata_read/read visibility and return identity and structure only, without samples, source statistics or raw attributes; hidden and absent single targets both return 404; guarded machine facts retain their contract
// @Tags Meta Query
// @Produce json
// @Param item_id path int true "数据项ID | Item ID"
// @Success 200 {object} models.MetaItemAncestorsResponse "数据项祖先链 | Item ancestor chain"
// @Failure 400 {object} map[string]interface{} "请求参数错误 | Bad request"
// @Failure 404 {object} map[string]interface{} "祖先链不存在 | Ancestor chain not found"
// @Failure 401 {object} map[string]interface{} "认证失效 | Invalid credential"
// @Failure 403 {object} map[string]interface{} "无查询权限 | Query forbidden"
// @Failure 503 {object} map[string]interface{} "授权核验不可用 | Authorization check unavailable"
// @Failure 500 {object} map[string]interface{} "服务器内部错误 | Internal server error"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["meta.catalog.read"]
// @Router /items/{item_id}/ancestors [get]
// @Security BearerAuth
func (h *Handler) GetItemAncestors(c *gin.Context) {
	tenantID := commonAuth.GetTenantID(c)

	itemIDStr := c.Param("item_id")
	itemID, err := strconv.ParseUint(itemIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid item_id"})
		return
	}

	result, err := h.metadataQueryService.GetItemAncestors(tenantID, uint(itemID))
	if err != nil {
		h.respondMetadataQueryError(c, err)
		return
	}

	item, err := h.visibleMetadataItem(c, &result.Item)
	if err != nil {
		h.respondMetadataQueryError(c, err)
		return
	}
	ancestors, err := h.resourceTreeService.FilterMetadataNodes(h.metadataBrowsingContext(c), tenantID, result.Ancestors)
	if err != nil {
		h.respondMetadataQueryError(c, err)
		return
	}
	if len(ancestors) != len(result.Ancestors) {
		h.respondMetadataQueryError(c, gorm.ErrRecordNotFound)
		return
	}
	c.JSON(http.StatusOK, &models.MetaItemAncestorsResponse{Item: *item, Ancestors: ancestors})
}

func respondItemSnapshotReadError(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, metai18n.MsgItemSnapshotNotFound)})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.T(c, metai18n.MsgItemSnapshotReadFailed)})
}
