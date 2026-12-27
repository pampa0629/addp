package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	auth "github.com/addp/common/middleware/auth"
	i18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/service/internal/geoserver"
	"github.com/addp/service/internal/iserver"
	"github.com/addp/service/internal/mapserver"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/postgis"
	"github.com/addp/service/internal/repository"
	"github.com/addp/service/internal/service"
	"github.com/addp/service/internal/wms"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type mapServiceHandler struct{ maps *service.MapService }

type mapServiceDTO struct {
	models.MapService
	URL          string                   `json:"wms_url,omitempty"`
	ServiceOwner bool                     `json:"service_owner"`
	Impact       models.MapConsumerImpact `json:"consumer_impact"`
}

// @Summary 列出地图定义 | List map definitions
// @Tags MapService
// @Success 200 {object} object{data=[]mapServiceDTO}
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /maps [get]
func (h mapServiceHandler) List(c *gin.Context) {
	commonapi.NoStore(c)
	items, err := h.maps.List(c.Request.Context(), tenantIDValue(c), hasTenantQueryExecutionPermission(c, tenantIDValue(c)))
	if err != nil {
		mapError(c, err)
		return
	}
	data := make([]mapServiceDTO, 0, len(items))
	for _, item := range items {
		if !item.CanManage {
			item.SourceRevision = ""
			item.SourceItemID = 0
			item.ServingEngineID = 0
		}
		data = append(data, h.dto(c, item))
	}
	c.JSON(http.StatusOK, gin.H{"data": data})
}

// @Summary 保存地图定义 | Save a map definition
// @Tags MapService
// @Param request body models.MapDefinition true "地图定义 | Map definition"
// @Success 201 {object} mapServiceDTO
// @Failure 400 {object} map[string]string
// @Failure 409 {object} map[string]string "服务名称已被使用 | Service name is already in use"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.create"]
// @Router /maps [post]
func (h mapServiceHandler) Create(c *gin.Context) {
	var input models.MapDefinition
	if c.ShouldBindJSON(&input) != nil {
		mapError(c, service.ErrMapDefinition)
		return
	}
	row, err := h.maps.Create(c.Request.Context(), tenantIDValue(c), input)
	if err != nil {
		mapError(c, err)
		return
	}
	row.CanManage = true
	c.JSON(http.StatusCreated, h.dto(c, *row))
}

type mapVersionRequest struct {
	Version int64 `json:"version" binding:"required,gt=0"`
}

type mapTitleRequest struct {
	Version int64  `json:"version" binding:"required,gt=0"`
	Title   string `json:"title" binding:"required,max=200"`
}

// @Summary 修改地图服务标题 | Update a map service title
// @Tags MapService
// @Param id path string true "定义 ID | Definition ID"
// @Param request body mapTitleRequest true "当前并发版本和标题 | Current version and title"
// @Success 200 {object} mapServiceDTO
// @Failure 400,403,404,409,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /maps/{id}/title [put]
func (h mapServiceHandler) UpdateTitle(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	var req mapTitleRequest
	if bindServiceDefinition(c, &req) != nil || strings.TrimSpace(req.Title) == "" {
		commonapi.RespondError(c, http.StatusBadRequest, i18n.T(c, "service.map.invalid_title"))
		return
	}
	row, err := h.maps.UpdateTitle(c.Request.Context(), tenantIDValue(c), userIDValue(c), id, req.Version, req.Title)
	if err != nil {
		mapError(c, err)
		return
	}
	row.CanManage = true
	c.JSON(http.StatusOK, h.dto(c, *row))
}

// @Summary 发布或恢复私有 WMS | Publish or resume a private WMS
// @Tags MapService
// @Param id path string true "定义 ID | Definition ID"
// @Param request body mapVersionRequest true "当前并发版本 | Current version"
// @Success 200 {object} mapServiceDTO
// @Failure 400,403,404,409 {object} map[string]string
// @Failure 503 {object} map[string]string "发布引擎或数据源暂不可用 | The serving engine or data source is temporarily unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.publish"]
// @Router /maps/{id}/publish [post]
func (h mapServiceHandler) Publish(c *gin.Context) {
	tenant, user, ok := firstPartyUser(c)
	if !ok {
		mapError(c, service.ErrMapDenied)
		return
	}
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	var req mapVersionRequest
	if bindServiceDefinition(c, &req) != nil {
		commonapi.RespondError(c, http.StatusBadRequest, i18n.T(c, "service.map.invalid_version"))
		return
	}
	row, err := h.maps.Publish(c.Request.Context(), tenant, user, id, req.Version, auth.CanonicalBearerToken(c.GetHeader("Authorization")))
	if err != nil {
		mapError(c, err)
		return
	}
	row.CanManage = true
	c.JSON(http.StatusOK, h.dto(c, *row))
}

// @Summary 停用已发布的私有 WMS | Take a published private WMS offline
// @Tags MapService
// @Param id path string true "定义 ID | Definition ID"
// @Param request body mapVersionRequest true "当前并发版本 | Current version"
// @Success 200 {object} mapServiceDTO
// @Failure 400,403,404,409,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.offline"]
// @Router /maps/{id}/offline [post]
func (h mapServiceHandler) Offline(c *gin.Context) {
	tenant, user, ok := firstPartyUser(c)
	if !ok {
		mapError(c, service.ErrMapDenied)
		return
	}
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	var req mapVersionRequest
	if bindServiceDefinition(c, &req) != nil {
		commonapi.RespondError(c, http.StatusBadRequest, i18n.T(c, "service.map.invalid_version"))
		return
	}
	row, err := h.maps.Offline(c.Request.Context(), tenant, user, id, req.Version)
	if err != nil {
		mapError(c, err)
		return
	}
	row.CanManage = true
	c.JSON(http.StatusOK, h.dto(c, *row))
}

func (h mapServiceHandler) dto(c *gin.Context, item models.MapService) mapServiceDTO {
	dto := mapServiceDTO{MapService: item, ServiceOwner: serviceActor(c).Owns(item.TenantID, item.OwnerMembershipID, item.InitialOwner()), Impact: mapConsumerImpact(item)}
	if item.Published {
		dto.URL = h.maps.URL(item.Name)
	}
	return dto
}

func mapConsumerImpact(item models.MapService) models.MapConsumerImpact {
	payload, _ := json.Marshal([]any{"wms/v1", item.ServingEngineID, item.SourceItemID, item.MapName})
	digest := sha256.Sum256(payload)
	return models.MapConsumerImpact{
		ContractFingerprint:           "sha256:" + hex.EncodeToString(digest[:]),
		AddressStable:                 true,
		TitleChangeAffectsConsumers:   false,
		OfflineTemporarilyUnavailable: true,
		SourceGrantRevocationStopsMap: true,
	}
}

// @Summary 调用私有地图 WMS 1.1.1 | Call a private map WMS 1.1.1
// @Description 使用第一方会话或具有该服务调用权的 X-API-Key。按该地图能力文档声明的 SRS 与 BoundingBox 请求地图，支持超图本地平面坐标。 | Use first-party Bearer or a granted X-API-Key. GetMap uses the SRS and BoundingBox advertised for the map, including the SuperMap local planar SRS.
// @Tags MapService
// @Param serviceName path string true "地图服务名 | Map service name"
// @Param X-API-Key header string false "API 消费凭据，与 Bearer 互斥 | API consumer key, exclusive with Bearer"
// @Param REQUEST query string true "WMS 操作 | WMS operation" Enums(GetCapabilities,GetMap)
// @Success 200 {string} string "WMS XML 或 PNG | WMS XML or PNG"
// @Failure 400,401,403,404,503 {object} map[string]string "停用的地图返回 HTTP 503 | An offline map returns HTTP 503"
// @x-addp-auth-mode "authenticated"
// @Router /wms/{serviceName} [get]
func (h mapServiceHandler) WMS(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	var tenant, user uint
	var memberID uint
	var consumer *client.APIConsumerCredentialValidationResponse
	var canSelfCheck bool
	if raw, exists := c.Get(apiConsumerContextKey); exists {
		info := raw.(*client.APIConsumerCredentialValidationResponse)
		tenant = info.TenantID
		consumer = info
		if id, resolveErr := h.maps.PublishedIDByName(c.Request.Context(), tenant, c.Param("serviceName")); resolveErr == nil {
			markExternalServiceID(c, id)
		}
	} else {
		if strings.TrimSpace(c.GetHeader("Authorization")) == "" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		var ok bool
		tenant, user, ok = firstPartyUser(c)
		current, _ := auth.AuthContextFromGin(c)
		if !ok || current.Context.TenantMembershipID == nil {
			mapError(c, service.ErrMapDenied)
			return
		}
		membership, err := strconv.ParseInt(*current.Context.TenantMembershipID, 10, 64)
		if err != nil || membership <= 0 {
			mapError(c, service.ErrMapDenied)
			return
		}
		memberID = uint(membership)
		canSelfCheck = hasTenantQueryExecutionPermission(c, tenant)
	}
	query, err := parseMapQuery(c.Request.URL.RawQuery)
	if err != nil {
		mapError(c, err)
		return
	}
	ctx := repository.WithActor(c.Request.Context(), serviceActor(c))
	row, publication, conn, release, err := h.maps.Access(ctx, tenant, user, memberID, consumer, c.Param("serviceName"), canSelfCheck)
	if err != nil {
		mapError(c, err)
		return
	}
	if consumer != nil {
		markExternalServiceID(c, row.ID)
	}
	defer release()
	if strings.EqualFold(query["REQUEST"], "GetCapabilities") {
		capabilities, err := publication.MapCapabilities(ctx, conn)
		if err != nil {
			mapError(c, err)
			return
		}
		if err := h.maps.CheckMapDelivery(ctx, row); err != nil {
			mapError(c, err)
			return
		}
		c.Data(http.StatusOK, "application/vnd.ogc.wms_xml", mapCapabilities(row.Title, h.maps.URL(row.Name), capabilities))
		return
	}
	view, err := parseMapView(query)
	if err != nil {
		mapError(c, err)
		return
	}
	image, err := publication.GetMap(ctx, conn, view)
	if err != nil {
		mapError(c, err)
		return
	}
	if err := h.maps.CheckMapDelivery(ctx, row); err != nil {
		mapError(c, err)
		return
	}
	c.Data(http.StatusOK, "image/png", image)
}

// markExternalServiceID binds the resolved service identity to the outer
// Gateway usage event. The Gateway removes this hop-local response header
// before returning the response to the caller.
func markExternalServiceID(c *gin.Context, id uint) {
	if _, exists := c.Get(apiConsumerContextKey); exists && id > 0 {
		c.Header("X-ADDP-Service-ID", strconv.FormatUint(uint64(id), 10))
	}
}

func parseMapQuery(raw string) (map[string]string, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, service.ErrMapDefinition
	}
	query := make(map[string]string, len(values))
	for key, val := range values {
		key = strings.ToUpper(key)
		if _, exists := query[key]; exists || len(val) != 1 {
			return nil, service.ErrMapDefinition
		}
		switch key {
		case "SERVICE", "REQUEST", "VERSION", "LAYERS", "STYLES", "SRS", "BBOX", "WIDTH", "HEIGHT", "FORMAT":
			query[key] = val[0]
		default:
			return nil, service.ErrMapDefinition
		}
	}
	if !strings.EqualFold(query["SERVICE"], "WMS") {
		return nil, service.ErrMapDefinition
	}
	switch strings.ToUpper(query["REQUEST"]) {
	case "GETCAPABILITIES":
		for key := range query {
			if key != "SERVICE" && key != "REQUEST" && key != "VERSION" {
				return nil, service.ErrMapDefinition
			}
		}
	case "GETMAP":
		if query["VERSION"] != "1.1.1" {
			return nil, service.ErrMapDefinition
		}
	default:
		return nil, service.ErrMapDefinition
	}
	return query, nil
}

func parseMapView(query map[string]string) (wms.MapView, error) {
	var view wms.MapView
	format, _, _ := mime.ParseMediaType(query["FORMAT"])
	bounds := strings.Split(query["BBOX"], ",")
	if query["LAYERS"] != "map" || query["STYLES"] != "" || format != "image/png" || len(bounds) != 4 {
		return view, service.ErrMapDefinition
	}
	for index, value := range bounds {
		number, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return view, service.ErrMapDefinition
		}
		view.Bounds[index] = number
	}
	width, werr := strconv.Atoi(query["WIDTH"])
	height, herr := strconv.Atoi(query["HEIGHT"])
	if werr != nil || herr != nil {
		return view, service.ErrMapDefinition
	}
	view.SRS, view.Width, view.Height = query["SRS"], width, height
	if !view.Valid() {
		return view, service.ErrMapDefinition
	}
	return view, nil
}

func mapCapabilities(title, address string, capabilities wms.Capabilities) []byte {
	escape := func(value string) string {
		var buffer bytes.Buffer
		_ = xml.EscapeText(&buffer, []byte(value))
		return buffer.String()
	}
	resource := `<OnlineResource xmlns:xlink="http://www.w3.org/1999/xlink" xlink:type="simple" xlink:href="` + escape(address) + `"/>`
	httpGet := `<DCPType><HTTP><Get>` + resource + `</Get></HTTP></DCPType>`
	var boxes strings.Builder
	for _, box := range capabilities.Bounds {
		fmt.Fprintf(&boxes, "<SRS>%s</SRS>", escape(box.SRS))
	}
	if extent := capabilities.Geographic; extent != nil {
		fmt.Fprintf(&boxes, `<LatLonBoundingBox minx="%g" miny="%g" maxx="%g" maxy="%g"/>`,
			extent.MinX, extent.MinY, extent.MaxX, extent.MaxY)
	}
	for _, box := range capabilities.Bounds {
		fmt.Fprintf(&boxes, `<BoundingBox SRS="%s" minx="%g" miny="%g" maxx="%g" maxy="%g"/>`,
			escape(box.SRS), box.MinX, box.MinY, box.MaxX, box.MaxY)
	}
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8"?>
<WMT_MS_Capabilities version="1.1.1">
<Service><Name>OGC:WMS</Name><Title>%s</Title>%s</Service>
<Capability><Request><GetCapabilities><Format>application/vnd.ogc.wms_xml</Format>%s</GetCapabilities><GetMap><Format>image/png</Format>%s</GetMap></Request>
<Exception><Format>application/vnd.ogc.se_xml</Format></Exception>
<Layer queryable="0"><Name>map</Name><Title>%s</Title>%s</Layer>
</Capability></WMT_MS_Capabilities>`,
		escape(title), resource, httpGet, httpGet, escape(title), boxes.String())
}

func mapError(c *gin.Context, err error) {
	if writeServiceVersionConflict(c, err) {
		return
	}
	status, key := http.StatusServiceUnavailable, "service.map.unavailable"
	switch {
	case errors.Is(err, postgis.ErrDelegation):
		key = "service.map.postgis_delegation"
	case errors.Is(err, geoserver.ErrProvisionLayer):
		key = "service.map.geoserver_provision"
	case errors.Is(err, service.ErrMapServiceName):
		status, key = http.StatusBadRequest, "service.map.invalid_name"
	case errors.Is(err, service.ErrMapDefinition), errors.Is(err, iserver.ErrConfiguration), errors.Is(err, mapserver.ErrSource), errors.Is(err, wms.ErrView):
		status, key = http.StatusBadRequest, "service.map.invalid_definition"
	case errors.Is(err, service.ErrMapOffline):
		status, key = http.StatusServiceUnavailable, "service.map.offline"
	case errors.Is(err, service.ErrMapDraft):
		status, key = http.StatusConflict, "service.map.draft"
	case errors.Is(err, service.ErrMapDenied), errors.Is(err, commonapi.ErrForbidden):
		status, key = http.StatusForbidden, i18n.MsgForbidden
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, key = http.StatusNotFound, "service.map.not_found"
	case errors.Is(err, service.ErrMapNameConflict):
		status, key = http.StatusConflict, "service.map.name_conflict"
	case errors.Is(err, service.ErrMapInProgress):
		status, key = http.StatusConflict, "service.map.conflict"
	case errors.Is(err, geoserver.ErrLayerRead):
		key = "service.map.geoserver_layer_read"
	}
	commonapi.RespondError(c, status, i18n.T(c, key))
}
