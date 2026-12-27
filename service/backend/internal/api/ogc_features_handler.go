package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	commonapi "github.com/addp/common/api"
	commoni18n "github.com/addp/common/middleware/i18n"
	servicei18n "github.com/addp/service/i18n"
	"github.com/addp/service/internal/models"
	svc "github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type ogcQueryExecutor interface {
	ExecuteOGCQuery(context.Context, *models.QueryService, *models.QueryExecutionRequest) (*models.QueryExecutionResult, error)
	FormatAsGeoJSON(*models.QueryExecutionResult, *models.QueryService) ([]byte, error)
	DecodeFeatureID(*models.QueryService, string) (*models.QueryFilter, error)
	FormatFirstAsGeoJSON(*models.QueryExecutionResult, *models.QueryService) ([]byte, error)
}

// OGCFeaturesHandler 处理 OGC API Features 标准端点
type OGCFeaturesHandler struct {
	svc         *svc.QueryServiceService
	executorSvc ogcQueryExecutor
	queryAccess *svc.QueryAccess
	baseURL     string
}

// NewOGCFeaturesHandler 创建新的 OGC Features 处理器
func NewOGCFeaturesHandler(s *svc.QueryServiceService, executorSvc *svc.QueryExecutorService, baseURL string) *OGCFeaturesHandler {
	return &OGCFeaturesHandler{
		svc:         s,
		executorSvc: executorSvc,
		baseURL:     baseURL,
	}
}

// SetQueryAccess supplies the service-scoped member grant checker used by all
// non-public query protocols.
func (h *OGCFeaturesHandler) SetQueryAccess(access *svc.QueryAccess) { h.queryAccess = access }

// GetLandingPage 获取 OGC API Features Landing Page
// @Summary OGC API Features Landing Page | OGC API Features Landing Page
// @Tags OGC Features
// @Produce json
// @Param serviceName path string true "服务名称 | Service name"
// @Success 200 {object} map[string]interface{} "Landing Page | Landing Page"
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 501 {object} map[string]string
// @x-addp-auth-mode "public"
// @Router /ogc/features/{serviceName} [get]
func (h *OGCFeaturesHandler) GetLandingPage(c *gin.Context) {
	serviceName := c.Param("serviceName")

	// 查找服务
	service, err := h.getAndValidateService(c, serviceName)
	if err != nil {
		return // 错误已在函数内处理
	}

	// 检查 OGC Features 是否启用
	if !service.IsOGCFeaturesEnabled() {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "OGC API Features is not enabled for this service"})
		return
	}

	// 构建 Landing Page 响应
	baseURL := fmt.Sprintf("%s/ogc/features/%s", h.baseURL, serviceName)
	landingPage := gin.H{
		"title":       service.Title,
		"description": service.Description,
		"links": []gin.H{
			{
				"href":  baseURL,
				"rel":   "self",
				"type":  "application/json",
				"title": "This document",
			},
			{
				"href":  fmt.Sprintf("%s/conformance", baseURL),
				"rel":   "conformance",
				"type":  "application/json",
				"title": "Conformance Declaration",
			},
			{
				"href":  fmt.Sprintf("%s/collections", baseURL),
				"rel":   "data",
				"type":  "application/json",
				"title": "Collections",
			},
			{
				"href":  "https://www.opengis.net/doc/IS/ogcapi-features-1/1.0",
				"rel":   "service-desc",
				"type":  "text/html",
				"title": "OGC API Features specification",
			},
		},
	}

	c.JSON(http.StatusOK, landingPage)
}

// GetConformance 获取 OGC API Features Conformance 声明
// @Summary OGC API Features Conformance | OGC API Features Conformance
// @Tags OGC Features
// @Produce json
// @Param serviceName path string true "服务名称 | Service name"
// @Success 200 {object} map[string]interface{} "Conformance declaration | Conformance declaration"
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 501 {object} map[string]string
// @x-addp-auth-mode "public"
// @Router /ogc/features/{serviceName}/conformance [get]
func (h *OGCFeaturesHandler) GetConformance(c *gin.Context) {
	serviceName := c.Param("serviceName")

	// 查找服务
	service, err := h.getAndValidateService(c, serviceName)
	if err != nil {
		return // 错误已在函数内处理
	}

	// 检查 OGC Features 是否启用
	if !service.IsOGCFeaturesEnabled() {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "OGC API Features is not enabled for this service"})
		return
	}

	// 符合的规范类别
	conformsTo := []string{
		"http://www.opengis.net/spec/ogcapi-features-1/1.0/conf/core",
		"http://www.opengis.net/spec/ogcapi-features-1/1.0/conf/oas30",
		"http://www.opengis.net/spec/ogcapi-features-1/1.0/conf/geojson",
	}

	c.JSON(http.StatusOK, gin.H{
		"conformsTo": conformsTo,
	})
}

// GetCollections 获取 Collections 列表
// @Summary OGC API Features Collections | OGC API Features Collections
// @Tags OGC Features
// @Produce json
// @Param serviceName path string true "服务名称 | Service name"
// @Success 200 {object} map[string]interface{} "Collections | Collections"
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 501 {object} map[string]string
// @x-addp-auth-mode "public"
// @Router /ogc/features/{serviceName}/collections [get]
func (h *OGCFeaturesHandler) GetCollections(c *gin.Context) {
	serviceName := c.Param("serviceName")

	// 查找服务
	service, err := h.getAndValidateService(c, serviceName)
	if err != nil {
		return // 错误已在函数内处理
	}

	// 检查 OGC Features 是否启用
	if !service.IsOGCFeaturesEnabled() {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "OGC API Features is not enabled for this service"})
		return
	}

	// 构建 collection 信息
	baseURL := fmt.Sprintf("%s/ogc/features/%s", h.baseURL, serviceName)
	collectionID := service.ServiceName

	collection := gin.H{
		"id":          collectionID,
		"title":       service.Title,
		"description": service.Description,
		"links": []gin.H{
			{
				"href":  fmt.Sprintf("%s/collections/%s/items", baseURL, collectionID),
				"rel":   "items",
				"type":  "application/geo+json",
				"title": "Items",
			},
		},
	}

	// collection extent 直接来自已发布 SpatialInfo，保持源 CRS 语义。
	if spatialInfo := service.GetSpatialInfo(); spatialInfo != nil && spatialInfo.Extent != nil {
		if crs := ogcCRSURI(spatialInfo.PrimaryCRSRef()); crs != "" {
			extent := *spatialInfo.Extent
			collection["extent"] = gin.H{"spatial": gin.H{
				"bbox": [][]float64{{extent[0], extent[1], extent[2], extent[3]}},
				"crs":  crs,
			}}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"links": []gin.H{
			{
				"href":  fmt.Sprintf("%s/collections", baseURL),
				"rel":   "self",
				"type":  "application/json",
				"title": "This document",
			},
		},
		"collections": []gin.H{collection},
	})
}

// GetItems 获取 Collection 中的 Items（即查询数据）
// @Summary OGC API Features Items | OGC API Features Items
// @Description 保护门禁拒绝返回 403 和 data_protection_required，并提供按类型细分的本地化原因及处理建议，不返回数据 | Protection refusals return 403 and data_protection_required with a typed localized reason and suggested action, without data
// @Tags OGC Features
// @Produce json
// @Param serviceName path string true "服务名称 | Service name"
// @Param collectionId path string true "集合ID | Collection ID"
// @Param limit query int false "返回数量 | Limit" default(10)
// @Param cursor query string false "查询游标 | Query cursor"
// @Param bbox query string false "空间范围 | Bounding box"
// @Success 200 {object} map[string]interface{} "GeoJSON FeatureCollection | GeoJSON FeatureCollection"
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 409 {object} map[string]string "脱敏选择已变更或不适用 | Masking selection changed or unavailable"
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Failure 501 {object} map[string]string
// @x-addp-auth-mode "public"
// @Router /ogc/features/{serviceName}/collections/{collectionId}/items [get]
func (h *OGCFeaturesHandler) GetItems(c *gin.Context) {
	serviceName := c.Param("serviceName")
	collectionID := c.Param("collectionId")

	// 查找服务
	service, err := h.getAndValidateService(c, serviceName)
	if err != nil {
		return // 错误已在函数内处理
	}

	// 验证 collectionId（目前一个服务对应一个 collection）
	if collectionID != service.ServiceName {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}

	// 检查 OGC Features 是否启用
	if !service.IsOGCFeaturesEnabled() {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "OGC API Features is not enabled for this service"})
		return
	}

	limit := 10
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		parsed, parseErr := strconv.Atoi(rawLimit)
		if parseErr != nil || parsed <= 0 || parsed > 10000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidStructuredQuery)})
			return
		}
		limit = parsed
	}
	allowed := service.GetAllowedFields()
	if len(allowed) == 0 {
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.T(c, servicei18n.MsgQueryExecutionFailed)})
		return
	}
	request := models.QueryExecutionRequest{
		Select: allowed, Format: "geojson",
		Page: models.QueryPageRequest{Limit: limit, Cursor: strings.TrimSpace(c.Query("cursor"))},
	}
	if rawBBox := strings.TrimSpace(c.Query("bbox")); rawBBox != "" {
		bbox, parseErr := parseOGCBBox(rawBBox)
		if parseErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgInvalidStructuredQuery, parseErr.Error())})
			return
		}
		request.Filter = &models.QueryFilter{Field: service.GetGeometryColumn(), Op: "bbox_intersects", Value: bbox}
	}

	result, err := h.executorSvc.ExecuteOGCQuery(queryProtectionContext(c), service, &request)
	if err != nil {
		log.Printf("[OGCFeatures] Query execution failed: %v", err)
		writeQueryExecutionError(c, err)
		return
	}

	geojsonData, err := h.executorSvc.FormatAsGeoJSON(result, service)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgQueryFormatFailed, err.Error())})
		return
	}

	baseURL := fmt.Sprintf("%s/ogc/features/%s/collections/%s/items", h.baseURL, serviceName, collectionID)
	var geojson map[string]interface{}
	if err := json.Unmarshal(geojsonData, &geojson); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to parse GeoJSON"})
		return
	}
	delete(geojson, "page")
	delete(geojson, "service_version")

	query := cloneURLValues(c.Request.URL.Query())
	links := []gin.H{
		{
			"href": queryURL(baseURL, query),
			"rel":  "self",
			"type": "application/geo+json",
		},
	}

	if result.Page.HasMore {
		query.Set("limit", strconv.Itoa(result.Page.Limit))
		query.Set("cursor", result.Page.NextCursor)
		links = append(links, gin.H{
			"href": queryURL(baseURL, query),
			"rel":  "next",
			"type": "application/geo+json",
		})
	}

	geojson["links"] = links
	geojson["numberReturned"] = len(result.Data)

	c.Header("Content-Type", "application/geo+json")
	c.JSON(http.StatusOK, geojson)
}

// GetItem 获取单个 Feature
// @Summary OGC API Features Item | OGC API Features Item
// @Description 保护门禁拒绝返回 403 和 data_protection_required，并提供按类型细分的本地化原因及处理建议，不返回数据 | Protection refusals return 403 and data_protection_required with a typed localized reason and suggested action, without data
// @Tags OGC Features
// @Produce json
// @Param serviceName path string true "服务名称 | Service name"
// @Param collectionId path string true "集合ID | Collection ID"
// @Param featureId path string true "要素ID | Feature ID"
// @Success 200 {object} map[string]interface{} "GeoJSON Feature | GeoJSON Feature"
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 409 {object} map[string]string "脱敏选择已变更或不适用 | Masking selection changed or unavailable"
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Failure 501 {object} map[string]string
// @x-addp-auth-mode "public"
// @Router /ogc/features/{serviceName}/collections/{collectionId}/items/{featureId} [get]
func (h *OGCFeaturesHandler) GetItem(c *gin.Context) {
	serviceName := c.Param("serviceName")
	collectionID := c.Param("collectionId")
	featureID := c.Param("featureId")

	// 查找服务
	service, err := h.getAndValidateService(c, serviceName)
	if err != nil {
		return // 错误已在函数内处理
	}

	// 验证 collectionId
	if collectionID != service.ServiceName {
		c.JSON(http.StatusNotFound, gin.H{"error": "Collection not found"})
		return
	}

	// 检查 OGC Features 是否启用
	if !service.IsOGCFeaturesEnabled() {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "OGC API Features is not enabled for this service"})
		return
	}

	filter, err := h.executorSvc.DecodeFeatureID(service, featureID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidFeatureID)})
		return
	}
	allowed := service.GetAllowedFields()
	if len(allowed) == 0 {
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.T(c, servicei18n.MsgQueryExecutionFailed)})
		return
	}
	request := models.QueryExecutionRequest{
		Select: allowed, Filter: filter, Format: "geojson",
		Page: models.QueryPageRequest{Limit: 1},
	}
	result, err := h.executorSvc.ExecuteOGCQuery(queryProtectionContext(c), service, &request)
	if err != nil {
		log.Printf("[OGCFeatures] Query execution failed: %v", err)
		writeQueryExecutionError(c, err)
		return
	}
	if len(result.Data) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Feature not found"})
		return
	}
	geojsonData, err := h.executorSvc.FormatFirstAsGeoJSON(result, service)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgQueryFormatFailed, err.Error())})
		return
	}

	c.Header("Content-Type", "application/geo+json")
	c.Data(http.StatusOK, "application/geo+json", geojsonData)
}

func parseOGCBBox(raw string) ([]interface{}, error) {
	parts := strings.Split(raw, ",")
	if len(parts) != 4 {
		return nil, errors.New("bbox must contain four coordinates")
	}
	values := make([]interface{}, 4)
	for index, part := range parts {
		value, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil {
			return nil, errors.New("bbox coordinates must be numeric")
		}
		values[index] = value
	}
	return values, nil
}

func cloneURLValues(values url.Values) url.Values {
	cloned := make(url.Values, len(values))
	for key, items := range values {
		cloned[key] = append([]string(nil), items...)
	}
	return cloned
}

func queryURL(baseURL string, query url.Values) string {
	if encoded := query.Encode(); encoded != "" {
		return baseURL + "?" + encoded
	}
	return baseURL
}

func ogcCRSURI(crsRef string) string {
	parts := strings.Split(strings.TrimSpace(crsRef), ":")
	if len(parts) == 2 && strings.EqualFold(parts[0], "EPSG") && parts[1] != "" {
		return fmt.Sprintf("http://www.opengis.net/def/crs/EPSG/0/%s", parts[1])
	}
	return ""
}

// getAndValidateService 通用服务查找和权限验证逻辑
func (h *OGCFeaturesHandler) getAndValidateService(c *gin.Context, serviceName string) (*models.QueryService, error) {
	commonapi.NoStore(c)
	// 先通过服务名称查找服务(不过滤租户)
	service, err := h.svc.GetServiceModelByNameOnly(serviceName)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get service: " + err.Error()})
		}
		return nil, err
	}

	// 检查服务状态
	if service.Status != "active" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Service is not active"})
		return nil, errors.New("service not active")
	}

	// API Consumer credentials use an exact service grant and take precedence
	// over the first-party member path, matching the native query endpoint.
	if status, apiConsumerRequest := apiConsumerServiceAccessStatus(c, service.TenantID, models.ConsumerServiceTypeQuery, service.ID); apiConsumerRequest {
		if status != 0 {
			c.JSON(status, gin.H{"error": commoni18n.T(c, commoni18n.MsgForbidden), "error_code": "api_consumer_service_denied"})
			return nil, errors.New("API consumer service access denied")
		}
		return service, nil
	}
	if !requireJSONServiceAccess(c, service.PublicAccess, service.TenantID) {
		return nil, errors.New("service access denied")
	}
	if !service.PublicAccess && !hasQueryExecutionAccess(c, service, h.queryAccess, "ogc") {
		c.JSON(http.StatusForbidden, gin.H{"error": commoni18n.T(c, commoni18n.MsgForbidden), "error_code": "permission_denied"})
		return nil, errors.New("query execution access denied")
	}

	return service, nil
}
