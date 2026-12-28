package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	commonformat "github.com/addp/common/format"
	_ "github.com/addp/common/format/mappers/mysql"
	_ "github.com/addp/common/format/mappers/oracle"
	_ "github.com/addp/common/format/mappers/postgresql"
	_ "github.com/addp/common/format/mappers/spatialite"
	commonJSON "github.com/addp/common/jsonmap"
	commonAuth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/models"
	commonquery "github.com/addp/common/query"
	servicei18n "github.com/addp/service/i18n"
	serviceModels "github.com/addp/service/internal/models"
	serviceInternal "github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type graphNodeShapeOption struct {
	Name       string               `json:"name"`
	Kind       string               `json:"kind,omitempty"`
	Labels     []string             `json:"labels,omitempty"`
	Count      *int64               `json:"count,omitempty"`
	Properties []datatype.FieldInfo `json:"properties,omitempty"`
}

// ResourceCapabilityHandler 处理 Service 模块仍需自有计算的资源辅助能力。
// 资源选择、资源树和表级空间元数据统一走 Meta resource-tree / item API。
type ResourceCapabilityHandler struct {
	systemClient *commonClient.SystemClient
	metaClient   *commonClient.MetaClient
	querySamples *serviceInternal.QuerySampleService
}

func (h *ResourceCapabilityHandler) SetQuerySampleService(querySamples *serviceInternal.QuerySampleService) {
	if h != nil {
		h.querySamples = querySamples
	}
}

// GetQuerySample 获取经过真实执行验收的查询服务 SQL 样例。
// @Summary 获取查询服务 SQL 样例 | Get query service SQL sample
// @Tags 资源能力 | Resource Capabilities
// @Produce json
// @Param id path int true "查询引擎ID | Query engine ID"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 422 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.create","service.data_read.execute"]
// @Router /query-engines/{id}/sample-query [get]
// @Security BearerAuth
func (h *ResourceCapabilityHandler) GetQuerySample(c *gin.Context) {
	engineID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || engineID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid query engine ID", "error_code": "invalid_query_engine_id"})
		return
	}
	userAccessToken, err := serviceUserAccessToken(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": commoni18n.T(c, servicei18n.MsgAuthenticationRequired), "error_code": "authentication_required",
		})
		return
	}
	if h == nil || h.querySamples == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": commoni18n.T(c, servicei18n.MsgQuerySampleFailed), "error_code": "query_sample_unavailable",
		})
		return
	}
	query, language, err := h.querySamples.Generate(c.Request.Context(), tenantIDValue(c), userAccessToken, uint(engineID))
	if err != nil {
		if errors.Is(err, serviceInternal.ErrQuerySampleUnavailable) {
			c.JSON(http.StatusUnprocessableEntity, gin.H{
				"error": commoni18n.T(c, servicei18n.MsgQuerySampleUnavailable), "error_code": "query_sample_unavailable",
			})
			return
		}
		if status, ok := commonClient.SystemAPIStatusCode(err); ok {
			switch status {
			case http.StatusUnauthorized:
				c.JSON(status, gin.H{"error": commoni18n.T(c, servicei18n.MsgAuthenticationRequired), "error_code": "authentication_required"})
			case http.StatusForbidden:
				c.JSON(status, gin.H{"error": commoni18n.T(c, servicei18n.MsgQuerySampleForbidden), "error_code": "query_sample_permission_denied"})
			default:
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, servicei18n.MsgQuerySampleFailed), "error_code": "query_sample_failed"})
			}
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": commoni18n.T(c, servicei18n.MsgQuerySampleFailed), "error_code": "query_sample_failed",
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"query": query, "language": language})
}

func serviceUserAccessToken(c *gin.Context) (string, error) {
	values := c.Request.Header.Values("Authorization")
	if len(values) != 1 {
		return "", errors.New("Authorization header must be singular")
	}
	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") ||
		!strings.HasPrefix(parts[1], "addp_at_") || len(parts[1]) == len("addp_at_") {
		return "", errors.New("Authorization header must contain a canonical Bearer token")
	}
	return parts[1], nil
}

// NewResourceCapabilityHandler 创建新的资源能力处理器。
func NewResourceCapabilityHandler(systemClient *commonClient.SystemClient, metaClient *commonClient.MetaClient) *ResourceCapabilityHandler {
	return &ResourceCapabilityHandler{
		systemClient: systemClient,
		metaClient:   metaClient,
	}
}

// GetGraphNodeShapes 获取 graph item 的节点形状列表。
// @Summary 获取图节点形状 | Get graph node shapes
// @Tags 资源能力 | Resource Capabilities
// @Produce json
// @Param engine_id query int true "引擎ID | Engine ID"
// @Param database query string false "数据库名 | Database name"
// @Success 200 {array} graphNodeShapeOption
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /graphs/node-shapes [get]
// @Security BearerAuth
func (h *ResourceCapabilityHandler) GetGraphNodeShapes(c *gin.Context) {
	engineIDStr := c.Query("engine_id")
	if engineIDStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing engine_id parameter"})
		return
	}

	engineID, err := strconv.ParseUint(engineIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid engine_id"})
		return
	}

	database := c.Query("database")
	if database == "" {
		database = "neo4j"
	}

	if h.metaClient == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Meta integration is unavailable"})
		return
	}
	metaClient := h.metaClient.WithTenantID(commonAuth.GetTenantID(c))
	item, err := metaClient.GetItemByCatalogPath(c.Request.Context(), uint(engineID), fmt.Sprintf("%s.graph", database))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get graph item: " + err.Error()})
		return
	}

	graphInfo := graphInfoFromMetaAttributes(item.Attributes)
	if graphInfo == nil {
		c.JSON(http.StatusOK, []graphNodeShapeOption{})
		return
	}

	shapes := make([]graphNodeShapeOption, 0, len(graphInfo.NodeShapes))
	for _, shape := range graphInfo.NodeShapes {
		shapes = append(shapes, graphNodeShapeOption{
			Name:       shape.Name,
			Kind:       shape.Kind,
			Labels:     append([]string(nil), shape.Labels...),
			Count:      shape.Count,
			Properties: append([]datatype.FieldInfo(nil), shape.Properties...),
		})
	}

	c.JSON(http.StatusOK, shapes)
}

func graphInfoFromMetaAttributes(attrs map[string]interface{}) *datatype.GraphInfo {
	return datatype.GraphInfoFromPayload(commonJSON.Section(attrs, "type_info.graph"))
}

// GetSQLOutputContract 检测 SQL 查询结果的标准输出契约。
// @Summary 获取 SQL 输出契约 | Get SQL output contract
// @Description 普通 SQL 的驱动未报告可空性时，输出字段标为可空。 | For direct SQL, output fields are marked nullable when the driver does not report nullability.
// @Tags 资源能力 | Resource Capabilities
// @Accept json
// @Produce json
// @Param request body serviceModels.SQLQueryOutputContractRequest true "SQL 输出契约请求 | SQL output contract request"
// @Success 200 {object} serviceModels.QueryServiceOutputContract "输出契约 | Output contract"
// @Failure 400 {object} map[string]string "请求错误 | Bad request"
// @Failure 500 {object} map[string]string "检测失败 | Detection failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /sql/output-contract [post]
// @Security BearerAuth
func (h *ResourceCapabilityHandler) GetSQLOutputContract(c *gin.Context) {
	var req serviceModels.SQLQueryOutputContractRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.TWithDetail(c, commoni18n.MsgInvalidParams, err.Error())})
		return
	}
	if err := commonquery.RequireReadOnly(req.SQL); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.TWithDetail(c, commoni18n.MsgInvalidParams, err.Error())})
		return
	}

	// 1. 获取引擎信息
	engine, err := h.systemClient.GetEngineForTenant(c.Request.Context(), tenantIDValue(c), req.EngineID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgSQLOutputContractFailed, err.Error())})
		return
	}
	if enginePlugin, pluginErr := plugin.Get(engine.EngineType); pluginErr == nil {
		if _, federated := enginePlugin.(plugin.FederatedQueryRuntimeProvider); federated {
			userAccessToken, tokenErr := serviceUserAccessToken(c)
			if tokenErr != nil {
				c.JSON(http.StatusUnauthorized, gin.H{"error": commoni18n.T(c, servicei18n.MsgAuthenticationRequired)})
				return
			}
			if h.querySamples == nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, servicei18n.MsgSQLOutputContractFailed)})
				return
			}
			contract, describeErr := h.querySamples.DescribeFederatedSQL(
				c.Request.Context(), tenantIDValue(c), userAccessToken, req.EngineID, req.SQL, req.Parameters,
			)
			if describeErr != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgSQLOutputContractFailed, describeErr.Error())})
				return
			}
			c.JSON(http.StatusOK, contract)
			return
		}
	}

	// 2. 转换为 common models 并创建连接池
	commonEngine := &models.Engine{
		ID:             engine.ID,
		EngineType:     engine.EngineType,
		ConnectionInfo: models.ConnectionInfo(engine.ConnectionInfo),
	}

	db, err := dbbridge.GetOrCreatePool(commonEngine, dbbridge.DefaultPoolConfig())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgSQLOutputContractFailed, err.Error())})
		return
	}

	boundSQL, args, err := commonquery.BindSQL(req.SQL, req.Parameters, commonquery.SQLPlaceholderQuestion)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.TWithDetail(c, commoni18n.MsgInvalidParams, err.Error())})
		return
	}
	contract, err := h.detectSQLOutputContract(c.Request.Context(), db, engine.EngineType, boundSQL, args)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgSQLOutputContractFailed, err.Error())})
		return
	}
	c.JSON(http.StatusOK, contract)
}

func (h *ResourceCapabilityHandler) detectSQLOutputContract(
	ctx context.Context,
	db *gorm.DB,
	engineType string,
	query string,
	args []interface{},
) (*serviceModels.QueryServiceOutputContract, error) {
	query = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(query), ";"))
	if err := commonquery.RequireReadOnly(query); err != nil {
		return nil, fmt.Errorf("SQL 输出契约只允许只读查询: %w", err)
	}
	testSQL := fmt.Sprintf("SELECT * FROM (%s) AS subquery LIMIT 1", query)
	rows, err := db.WithContext(ctx).Raw(testSQL, args...).Rows()
	if err != nil {
		return nil, fmt.Errorf("failed to execute SQL: %w", err)
	}
	defer rows.Close()

	// 获取列类型
	columnTypes, err := rows.ColumnTypes()
	if err != nil {
		return nil, fmt.Errorf("failed to get column types: %w", err)
	}

	tableInfo := &datatype.TableInfo{Kind: "query", Fields: make([]datatype.FieldInfo, 0, len(columnTypes))}
	var geometryColumn string
	for index, colType := range columnTypes {
		nativeType := strings.ToLower(strings.TrimSpace(colType.DatabaseTypeName()))
		fieldType := queryOutputFieldType(engineType, nativeType)
		if nativeType == "geography" {
			fieldType = datatype.FieldTypeGeometry
		}
		nullable, nullabilityKnown := colType.Nullable()
		length, hasLength := colType.Length()
		precision, scale, _ := colType.DecimalSize()
		field := datatype.FieldInfo{
			Name:            colType.Name(),
			Type:            fieldType,
			NativeType:      nativeType,
			Nullable:        !nullabilityKnown || nullable,
			OrdinalPosition: index + 1,
			Size:            queryOutputFieldSize(length, hasLength),
			Precision:       int(precision),
			Scale:           int(scale),
		}
		tableInfo.Fields = append(tableInfo.Fields, field)
		if geometryColumn == "" && datatype.IsSpatialFieldType(fieldType) {
			geometryColumn = colType.Name()
		}
	}

	if geometryColumn == "" {
		return &serviceModels.QueryServiceOutputContract{Table: tableInfo}, nil
	}
	if engineType != "postgresql" {
		return &serviceModels.QueryServiceOutputContract{
			Table: tableInfo,
			Spatial: &datatype.SpatialInfo{
				GeometryColumns:       []datatype.GeometryColumnInfo{{Name: geometryColumn, GeometryType: "Geometry"}},
				PrimaryGeometryColumn: geometryColumn,
			},
		}, nil
	}

	quotedGeometryColumn := commonquery.ForDialect(commonquery.DialectPostgreSQL).QuoteIdentifier(geometryColumn)
	metaSQL := fmt.Sprintf(`
		SELECT
			ST_SRID(%s) AS srid,
			ST_GeometryType(%s) AS geom_type
		FROM (%s) AS subquery
		WHERE %s IS NOT NULL
		LIMIT 1
	`, quotedGeometryColumn, quotedGeometryColumn, query, quotedGeometryColumn)

	var sridValue sql.NullInt64
	var geometryTypeValue sql.NullString
	if err := db.WithContext(ctx).Raw(metaSQL, args...).Row().Scan(&sridValue, &geometryTypeValue); err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("detect geometry metadata failed: %w", err)
	}
	geometryType := "Geometry"
	if geometryTypeValue.Valid {
		geometryType = strings.TrimPrefix(geometryTypeValue.String, "ST_")
	}

	extentSQL := fmt.Sprintf(`
		SELECT
			ST_XMin(extent) AS min_x,
			ST_YMin(extent) AS min_y,
			ST_XMax(extent) AS max_x,
			ST_YMax(extent) AS max_y
		FROM (
			SELECT ST_Extent(%s) AS extent
			FROM (%s) AS subquery
		) AS extent_query
	`, quotedGeometryColumn, query)

	var minX, minY, maxX, maxY *float64
	err = db.WithContext(ctx).Raw(extentSQL, args...).Row().Scan(&minX, &minY, &maxX, &maxY)

	var extent *datatype.BoundingBox
	if err == nil && minX != nil && minY != nil && maxX != nil && maxY != nil {
		bbox := datatype.NewBoundingBox(*minX, *minY, *maxX, *maxY)
		extent = &bbox
	}

	column := datatype.GeometryColumnInfo{Name: geometryColumn, GeometryType: geometryType}
	spatialInfo := &datatype.SpatialInfo{
		GeometryColumns:       []datatype.GeometryColumnInfo{column},
		PrimaryGeometryColumn: geometryColumn,
		Extent:                extent,
	}
	if sridValue.Valid && sridValue.Int64 > 0 {
		srid := int(sridValue.Int64)
		crsRef := datatype.EPSGCRSRef(srid)
		spatialInfo.GeometryColumns[0].SRID = &srid
		spatialInfo.GeometryColumns[0].CRSRef = crsRef
		var wkt, proj4 sql.NullString
		if err := db.WithContext(ctx).Raw(`SELECT srtext, proj4text FROM spatial_ref_sys WHERE srid = ?`, srid).Row().Scan(&wkt, &proj4); err == nil {
			definition := strings.TrimSpace(wkt.String)
			encoding := datatype.CRSDefinitionEncodingWKT
			if definition == "" {
				definition = strings.TrimSpace(proj4.String)
				encoding = datatype.CRSDefinitionEncodingProj4
			}
			if definition != "" {
				spatialInfo.CRSDefinitions = []datatype.CRSDefinition{{
					ID:                 crsRef,
					DefinitionEncoding: encoding,
					Definition:         definition,
					Source:             datatype.CRSDefinitionSourcePostGISSpatialRefSys,
				}}
			}
		}
	}

	return &serviceModels.QueryServiceOutputContract{Table: tableInfo, Spatial: spatialInfo}, nil
}

const maxJSONSafeInteger = int64(1<<53 - 1)

func queryOutputFieldSize(length int64, available bool) int {
	maxInt := int64(^uint(0) >> 1)
	if !available || length <= 0 || length > maxJSONSafeInteger || length > maxInt {
		return 0
	}
	return int(length)
}

func queryOutputFieldType(engineType, nativeType string) datatype.FieldType {
	mapperName := strings.ToLower(strings.TrimSpace(engineType))
	if registered, err := plugin.Get(mapperName); err == nil {
		if provider, ok := registered.(plugin.SQLDialectProvider); ok {
			mapperName = provider.SQLDialect()
		}
	}
	if mapper := commonformat.GetTypeMapper(mapperName); mapper != nil {
		if fieldType := mapper.ToCommon(nativeType); fieldType != datatype.FieldTypeUnknown {
			return fieldType
		}
	}
	return serviceInternalFieldType(nativeType)
}

func serviceInternalFieldType(nativeType string) datatype.FieldType {
	typeName := strings.ToUpper(strings.TrimSpace(nativeType))
	switch {
	case strings.Contains(typeName, "GEOMETRY") || strings.Contains(typeName, "POINT") || strings.Contains(typeName, "POLYGON"):
		return datatype.FieldTypeGeometry
	case strings.Contains(typeName, "INT"):
		return datatype.FieldTypeBigInt
	case strings.Contains(typeName, "DECIMAL") || strings.Contains(typeName, "NUMERIC"):
		return datatype.FieldTypeDecimal
	case strings.Contains(typeName, "DOUBLE") || strings.Contains(typeName, "FLOAT") || strings.Contains(typeName, "REAL"):
		return datatype.FieldTypeDouble
	case strings.Contains(typeName, "BOOL"):
		return datatype.FieldTypeBool
	case strings.Contains(typeName, "TIMESTAMP") || strings.Contains(typeName, "DATETIME"):
		return datatype.FieldTypeTimestamp
	case typeName == "DATE":
		return datatype.FieldTypeDate
	case strings.Contains(typeName, "JSON") || strings.Contains(typeName, "STRUCT") || strings.Contains(typeName, "MAP"):
		return datatype.FieldTypeJSON
	case strings.Contains(typeName, "ARRAY") || strings.Contains(typeName, "LIST"):
		return datatype.FieldTypeArray
	case strings.Contains(typeName, "BLOB") || strings.Contains(typeName, "BINARY"):
		return datatype.FieldTypeBytes
	case strings.Contains(typeName, "UUID"):
		return datatype.FieldTypeUUID
	case strings.Contains(typeName, "CHAR") || strings.Contains(typeName, "TEXT") || strings.Contains(typeName, "STRING"):
		return datatype.FieldTypeString
	default:
		return datatype.FieldTypeUnknown
	}
}

// HealthCheck 健康检查
func (h *ResourceCapabilityHandler) HealthCheck(c *gin.Context) {
	// 检查 System 和 Meta 服务的连通性
	systemOK := h.systemClient != nil
	metaOK := h.metaClient != nil

	status := "healthy"
	if !systemOK || !metaOK {
		status = "degraded"
	}

	c.JSON(http.StatusOK, gin.H{
		"status": status,
		"checks": gin.H{
			"system": systemOK,
			"meta":   metaOK,
		},
		"message": fmt.Sprintf("Resource capability handler status: %s", status),
	})
}
