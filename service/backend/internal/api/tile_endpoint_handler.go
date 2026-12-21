package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/addp/common/logger"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
)

// ============================================================================
// TileEndpointHandler 瓦片端点处理器
// ============================================================================

// TileEndpointHandler 处理瓦片服务的公开端点
type TileEndpointHandler struct {
	cacheWrites        sync.WaitGroup
	tileServiceService tileServiceLookup
	staticTileService  staticTileReader
	dynamicTileService *service.DynamicTileService
	tileCacheService   *service.TileCacheService
}

// WaitForCacheWrites runs after HTTP handlers have drained.
func (h *TileEndpointHandler) WaitForCacheWrites() { h.cacheWrites.Wait() }

type tileServiceLookup interface {
	CheckServingEngine(context.Context, *models.TileService, string) error
	GetServiceForConsumption(serviceName string) (*models.TileService, error)
}

type staticTileReader interface {
	GetStaticTile(
		ctx context.Context,
		tenantID uint,
		layer *models.TileServiceLayer,
		z, x, y int,
		requestedFormat string,
	) (*service.StaticTile, error)
}

// NewTileEndpointHandler 创建瓦片端点处理器
func NewTileEndpointHandler(
	tileServiceService tileServiceLookup,
	staticTileService staticTileReader,
	dynamicTileService *service.DynamicTileService,
	tileCacheService *service.TileCacheService,
) *TileEndpointHandler {
	return &TileEndpointHandler{
		tileServiceService: tileServiceService,
		staticTileService:  staticTileService,
		dynamicTileService: dynamicTileService,
		tileCacheService:   tileCacheService,
	}
}

// GetXYZTile 处理 XYZ Tiles 请求
// @Summary 获取 XYZ 瓦片 | Get XYZ tile
// @Tags Tiles
// @Produce application/vnd.mapbox-vector-tile,image/png,image/jpeg
// @Param serviceName path string true "服务名称 | Service name"
// @Param layerName path string true "图层名称 | Layer name"
// @Param z path int true "缩放级别 | Zoom level"
// @Param x path int true "瓦片 X 坐标 | Tile X coordinate"
// @Param y path int true "瓦片 Y 坐标 | Tile Y coordinate"
// @Param format path string true "瓦片格式 (mvt, png, jpg) | Tile format (mvt, png, jpg)"
// @Success 200 {file} binary "瓦片数据 | Tile data"
// @Failure 401 {object} map[string]string "需要认证 | Authentication required"
// @Failure 403 {object} map[string]string "无权访问 | Access denied"
// @Failure 404 {object} map[string]string "资源未发布或不存在 | Resource unpublished or missing"
// @Failure 500 {object} map[string]string "服务读取失败 | Service read failed"
// @Failure 503 {object} map[string]string "服务未启用 | Service inactive"
// @Description 仅供创建该服务的租户用户使用第一方会话测试 | Test access requires the publisher's first-party tenant session
// @x-addp-auth-mode "authenticated"
// @Router /tiles/{serviceName}/{layerName}/{z}/{x}/{y}.{format} [get]
func (h *TileEndpointHandler) GetXYZTile(c *gin.Context) {
	// 1. 解析路径参数
	layerName := c.Param("layerName")
	zStr := c.Param("z")
	xStr := c.Param("x")

	// yformat 是通配符参数，格式为 "/12.mvt"，需要解析出 y 和 format
	yformat := c.Param("yformat")
	yformat = strings.TrimPrefix(yformat, "/") // 移除前导斜杠

	// 分离 y 和 format（例如 "12.mvt" -> y=12, format=mvt）
	parts := strings.Split(yformat, ".")
	if len(parts) != 2 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid tile format"})
		return
	}
	yStr := parts[0]
	format := parts[1]

	// 解析坐标
	z, err := strconv.Atoi(zStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid zoom level"})
		return
	}

	x, err := strconv.Atoi(xStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid X coordinate"})
		return
	}

	y, err := strconv.Atoi(yStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid Y coordinate"})
		return
	}

	tileService, ok := publishedTileService(c, h.tileServiceService, tileXYZ)
	if ok {
		h.serveTile(c, tileService, layerName, z, x, y, format)
	}
}

func (h *TileEndpointHandler) serveTile(c *gin.Context, tileService *models.TileService, layerName string, z, x, y int, format string) {
	ctx := c.Request.Context()
	serviceName := tileService.ServiceName
	var err error
	// 4. 查找图层
	var layer *models.TileServiceLayer
	for i := range tileService.Layers {
		if tileService.Layers[i].LayerName == layerName {
			layer = &tileService.Layers[i]
			break
		}
	}

	if layer == nil {
		logger.L().Error("图层不存在",
			"service_name", serviceName,
			"layer_name", layerName)
		c.JSON(http.StatusNotFound, gin.H{"error": "Layer not found"})
		return
	}

	// 5. 根据图层类型处理
	var tileData []byte
	var fromCache bool
	var staticTile *service.StaticTile

	if layer.LayerType == "static" {
		// 静态瓦片：从 MinIO 读取
		staticTile, err = h.staticTileService.GetStaticTile(ctx, tileService.TenantID, layer, z, x, y, format)
		fromCache = true
		if err != nil {
			logger.L().Error("读取静态瓦片失败",
				"service_name", serviceName,
				"layer_name", layerName,
				"z", z, "x", x, "y", y,
				"error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get tile"})
			return
		}
		tileData = staticTile.Data
	} else if layer.LayerType == "dynamic" {
		// 动态瓦片：检查缓存 → 实时生成 → 保存缓存
		read, protectionErr := h.dynamicTileService.BeginProtectedRead(ctx, tileService.TenantID, layer)
		if protectionErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to protect tile source"})
			return
		}
		var cacheWrite func()
		defer func() {
			if cacheWrite != nil {
				h.cacheWrites.Add(1)
				go func() { defer h.cacheWrites.Done(); cacheWrite() }()
				return
			}
			read.End()
		}()

		// 5.1 检查缓存配置
		config := layer.LayerConfig

		cacheEnabled := false
		cacheTTL := 3600
		if cacheConfig, ok := config["cache"].(map[string]interface{}); ok {
			if enabled, ok := cacheConfig["enabled"].(bool); ok {
				cacheEnabled = enabled
			}
			if ttl, ok := cacheConfig["ttl"].(float64); ok {
				cacheTTL = int(ttl)
			}
		}

		// 5.2 尝试从缓存读取
		if cacheEnabled {
			tileData, err = h.tileCacheService.GetCachedTile(ctx, tileService.TenantID, tileService.ID, layer.ID, read.Revision(), z, x, y)
			if err == nil && len(tileData) > 0 {
				fromCache = true
				logger.L().Debug("✅ 缓存命中", "z", z, "x", x, "y", y, "size", len(tileData))
			}
		}

		// 5.3 缓存未命中，实时生成
		if tileData == nil || len(tileData) == 0 {
			startTime := time.Now()
			tileData, err = h.dynamicTileService.GetDynamicTile(ctx, read, z, x, y)
			duration := time.Since(startTime)

			if err != nil {
				logger.L().Error("动态瓦片生成失败",
					"service_name", serviceName,
					"layer_name", layerName,
					"z", z, "x", x, "y", y,
					"error", err)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate tile"})
				return
			}

			// 5.4 异步保存到缓存
			if cacheEnabled && len(tileData) > 0 {
				// The cache write is part of the old-cursor read. Keep that read
				// registered until the asynchronous write completes so the
				// acknowledgement barrier purges after, never before, this write.
				// Start the write only after c.Data returns. The peer must see
				// this read until both output and cache publication are done.
				cacheWrite = func() {
					defer read.End()
					bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if err := h.tileCacheService.PutCachedTile(
						bgCtx,
						tileService.TenantID,
						tileService.ID,
						layer.ID, read.Revision(),
						z, x, y,
						tileData,
						cacheTTL,
					); err != nil {
						logger.L().Error("缓存保存失败",
							"service_id", tileService.ID,
							"layer_id", layer.ID,
							"z", z, "x", x, "y", y,
							"error", err)
					}
				}

				logger.L().Info("瓦片已生成，待异步缓存",
					"z", z, "x", x, "y", y,
					"duration", duration,
					"size", len(tileData))
			}

			fromCache = false
		}
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unknown layer type"})
		return
	}

	// 6. 返回瓦片
	c.Header("X-Cache", map[bool]string{true: "HIT", false: "MISS"}[fromCache])
	contentType := getContentType(format)
	if staticTile != nil {
		contentType = staticTile.ContentType
		if staticTile.ContentEncoding != "" {
			c.Header("Content-Encoding", staticTile.ContentEncoding)
		}
	}
	c.Data(http.StatusOK, contentType, tileData)

	logger.L().Debug("瓦片请求成功",
		"service_name", serviceName,
		"layer_name", layerName,
		"z", z, "x", x, "y", y,
		"format", format,
		"size", len(tileData))
}

// getContentType 根据格式返回 Content-Type
func getContentType(format string) string {
	switch format {
	case "mvt":
		return "application/vnd.mapbox-vector-tile"
	case "png":
		return "image/png"
	case "jpeg", "jpg":
		return "image/jpeg"
	case "webp":
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}
