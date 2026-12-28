package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
)

var ErrInvalidConsumerContract = errors.New("invalid service consumer contract")

const ConsumerQueryIntentHeader = "X-ADDP-Query-Intent"

type consumerQueryServiceRepository interface {
	ListConsumerServices(filter models.ConsumerServiceListFilter) ([]models.QueryService, int64, error)
	GetConsumerServiceByID(tenantID, serviceID uint, actor models.ServiceActor) (*models.QueryService, error)
	MigrateInvalidQueryServiceConsumerContracts(validate func(*models.QueryService) error) (int64, error)
}

type consumerTileServiceRepository interface {
	ListConsumerTileServices(filter models.ConsumerServiceListFilter) ([]models.TileService, int64, error)
	GetConsumerTileServiceByID(tenantID, serviceID uint, actor models.ServiceActor) (*models.TileService, error)
}

type consumerEngineClient interface {
	GetEngineForTenant(context.Context, uint, uint) (*commonmodels.Engine, error)
}

type ConsumerCatalogService struct {
	publishedOrigin string
	systemClient    consumerEngineClient
	repo            consumerQueryServiceRepository
	tileRepo        consumerTileServiceRepository
}

func NewConsumerCatalogService(repo *repository.QueryServiceRepository, tileRepo *repository.TileServiceRepository, systemClient *client.SystemClient, publishedOrigin string) *ConsumerCatalogService {
	return &ConsumerCatalogService{repo: repo, tileRepo: tileRepo, systemClient: systemClient, publishedOrigin: publishedOrigin}
}

func (s *ConsumerCatalogService) ListQueryServices(ctx context.Context, filter models.ConsumerServiceListFilter) ([]models.ConsumerServiceSummary, int64, error) {
	services, total, err := s.repo.ListConsumerServices(filter)
	if err != nil {
		return nil, 0, fmt.Errorf("list consumer services: %w", err)
	}
	result := make([]models.ConsumerServiceSummary, len(services))
	engines := map[uint]bool{}
	for index := range services {
		supported, err := s.supportsContains(ctx, &services[index], engines)
		if err != nil {
			return nil, 0, err
		}
		descriptor, err := BuildQueryConsumerDescriptor(&services[index], supported)
		if err != nil {
			return nil, 0, err
		}
		result[index] = models.ConsumerServiceSummary{
			Ref: descriptor.Ref, Title: descriptor.Title, Description: descriptor.Description,
			AccessMode: descriptor.AccessMode, OutputKind: descriptor.OutputContract.Kind,
			ContractFingerprint: descriptor.ContractFingerprint,
		}
	}
	return result, total, nil
}

func (s *ConsumerCatalogService) GetQueryService(ctx context.Context, tenantID, serviceID uint, actor models.ServiceActor) (*models.ConsumerDescriptor, error) {
	service, err := s.repo.GetConsumerServiceByID(tenantID, serviceID, actor)
	if err != nil {
		return nil, err
	}
	supported, err := s.supportsContains(ctx, service, map[uint]bool{})
	if err != nil {
		return nil, err
	}
	descriptor, err := BuildQueryConsumerDescriptor(service, supported)
	if err != nil {
		return nil, err
	}
	descriptor.PublishedOrigin = s.publishedOrigin
	return descriptor, nil
}

func (s *ConsumerCatalogService) ListTileServices(ctx context.Context, filter models.ConsumerServiceListFilter) ([]models.ConsumerServiceSummary, int64, error) {
	if s.tileRepo == nil {
		return []models.ConsumerServiceSummary{}, 0, nil
	}
	services, total, err := s.tileRepo.ListConsumerTileServices(filter)
	if err != nil {
		return nil, 0, fmt.Errorf("list consumer tile services: %w", err)
	}
	result := make([]models.ConsumerServiceSummary, len(services))
	for index := range services {
		descriptor, err := BuildTileConsumerDescriptor(&services[index])
		if err != nil {
			return nil, 0, err
		}
		result[index] = models.ConsumerServiceSummary{
			Ref: descriptor.Ref, Title: descriptor.Title, Description: descriptor.Description,
			AccessMode: descriptor.AccessMode, OutputKind: models.ConsumerOutputKindTile,
			ContractFingerprint: descriptor.ContractFingerprint,
		}
	}
	return result, total, nil
}

func (s *ConsumerCatalogService) GetTileService(ctx context.Context, tenantID, serviceID uint, actor models.ServiceActor) (*models.ConsumerDescriptor, error) {
	if s.tileRepo == nil {
		return nil, commonapi.ErrNotFound
	}
	service, err := s.tileRepo.GetConsumerTileServiceByID(tenantID, serviceID, actor)
	if err != nil {
		return nil, err
	}
	return BuildTileConsumerDescriptor(service)
}

// BuildTileConsumerDescriptor projects only stable map consumption facts.
// Service names and layer identifiers are protocol route identifiers, while
// source configuration, engine IDs, physical paths and credentials remain
// private to Service.
func BuildTileConsumerDescriptor(service *models.TileService) (*models.ConsumerDescriptor, error) {
	if service == nil || service.ID == 0 || service.Status != "active" {
		return nil, fmt.Errorf("%w: tile service is not consumable", ErrInvalidConsumerContract)
	}
	protocols := tileConsumerProtocols(service)
	if len(protocols) == 0 {
		return nil, fmt.Errorf("%w: tile protocols are missing", ErrInvalidConsumerContract)
	}
	layers := make([]models.TileConsumerLayer, 0, len(service.Layers))
	for _, layer := range service.Layers {
		if !layer.Enabled || strings.TrimSpace(layer.LayerName) == "" {
			continue
		}
		layers = append(layers, models.TileConsumerLayer{
			Identifier: layer.LayerName, Title: layer.Title, Description: layer.Description,
		})
	}
	if len(layers) == 0 {
		return nil, fmt.Errorf("%w: enabled tile layers are missing", ErrInvalidConsumerContract)
	}
	if service.DefaultSRID <= 0 {
		return nil, fmt.Errorf("%w: tile CRS is missing", ErrInvalidConsumerContract)
	}
	extent, err := tileConsumerExtent(service.Extent)
	if err != nil {
		return nil, err
	}
	tile := &models.TileConsumerContract{
		Authorization: models.ConsumerAuthorizationAuthorized,
		CRS:           models.TileConsumerCRS{SRID: service.DefaultSRID, CRSRef: fmt.Sprintf("EPSG:%d", service.DefaultSRID)},
		Extent:        extent, RenderModes: []string{"2d"}, Protocols: protocols, Layers: layers,
	}
	fingerprint, err := tileContractFingerprint(tile)
	if err != nil {
		return nil, err
	}
	return &models.ConsumerDescriptor{
		SchemaVersion: models.ConsumerDescriptorSchemaVersion,
		Ref:           models.ConsumerServiceReference{ServiceType: models.ConsumerServiceTypeTile, ServiceID: service.ID},
		Title:         service.Title, Description: service.Description, Status: "active", AccessMode: "private",
		ContractFingerprint: fingerprint, Tile: tile,
	}, nil
}

func tileConsumerProtocols(service *models.TileService) []models.TileConsumerProtocol {
	result := make([]models.TileConsumerProtocol, 0, 2)
	if service.IsXYZEnabled() {
		result = append(result, models.TileConsumerProtocol{
			Name: "xyz", RenderMode: "2d", Format: "application/vnd.mapbox-vector-tile",
			PathTemplate: fmt.Sprintf("/tiles/%s/{layer_name}/{z}/{x}/{y}.mvt", service.ServiceName),
		})
	}
	if service.IsOGCTilesEnabled() {
		result = append(result, models.TileConsumerProtocol{
			Name: "ogc_tiles", RenderMode: "2d", Format: "application/vnd.mapbox-vector-tile", TileMatrixSet: "WebMercatorQuad",
			PathTemplate: fmt.Sprintf("/ogc/tiles/%s/tiles/{layer_name}/WebMercatorQuad/{z}/{y}/{x}", service.ServiceName),
		})
	}
	return result
}

func tileConsumerExtent(raw models.JSONB) ([]float64, error) {
	if raw == nil {
		return nil, nil
	}
	extentValue := raw["extent"]
	if extentValue == nil {
		if spatial, ok := raw["spatial"].(map[string]interface{}); ok {
			extentValue = spatial["extent"]
		}
	}
	if extentValue == nil {
		return nil, nil
	}
	values := make([]float64, 0, 4)
	switch rawArray := extentValue.(type) {
	case []interface{}:
		for _, item := range rawArray {
			number, ok := item.(float64)
			if !ok {
				return nil, fmt.Errorf("%w: tile extent contains a non-number", ErrInvalidConsumerContract)
			}
			values = append(values, number)
		}
	case []float64:
		values = append(values, rawArray...)
	default:
		return nil, fmt.Errorf("%w: tile extent must be an array", ErrInvalidConsumerContract)
	}
	if len(values) != 4 {
		return nil, fmt.Errorf("%w: tile extent must contain four values", ErrInvalidConsumerContract)
	}
	return values, nil
}

func tileContractFingerprint(tile *models.TileConsumerContract) (string, error) {
	payload, err := json.Marshal(tile)
	if err != nil {
		return "", fmt.Errorf("%w: encode tile fingerprint payload: %v", ErrInvalidConsumerContract, err)
	}
	digest := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

func BuildQueryConsumerDescriptor(service *models.QueryService, supportsContains bool) (*models.ConsumerDescriptor, error) {
	if service == nil || service.ID == 0 {
		return nil, fmt.Errorf("%w: query service is not consumable", ErrInvalidConsumerContract)
	}
	if !service.IsRESTAPIEnabled() && service.IsOGCFeaturesEnabled() {
		return BuildOGCConsumerDescriptor(service, supportsContains)
	}
	if err := ValidateQueryConsumerContract(service); err != nil {
		return nil, err
	}
	table := service.GetTableInfo()
	allowed := service.GetAllowedFields()
	visible := stringSet(allowed)
	stableKey := service.GetStableKey()
	// 复合键不完整时由执行层追加整个内部排序键，消费方不指定该排序。
	for _, key := range stableKey {
		if _, ok := visible[key]; !ok {
			stableKey = nil
			break
		}
	}

	outputKind := models.ConsumerOutputKindTabular
	spatialContract := consumerSpatialContract(service)
	geometryColumn := ""
	if spatialContract != nil {
		outputKind = models.ConsumerOutputKindSpatialTabular
		geometryColumn = spatialContract.PrimaryGeometryField
	}
	formats := consumerRESTFormats(service, spatialContract != nil)

	filterable := stringSet(service.GetFilterableFields())
	inputFields := make([]models.ConsumerQueryField, len(allowed))
	outputFields := make([]models.ConsumerOutputField, len(allowed))
	fields := make(map[string]datatype.FieldInfo, len(table.Fields))
	for _, field := range table.Fields {
		fields[field.Name] = field
	}
	for index, name := range allowed {
		field := fields[name]
		_, canFilter := filterable[field.Name]
		inputFields[index] = models.ConsumerQueryField{
			Name: field.Name, Type: field.Type, ElementType: field.ElementType, Nullable: field.Nullable,
			Selectable: true, Filterable: canFilter,
			Operators: consumerFieldOperators(field, canFilter, geometryColumn, supportsContains),
			Sortable:  !field.Nullable && isStableOrderFieldType(field.Type),
		}
		outputFields[index] = models.ConsumerOutputField{
			Name: field.Name, Type: field.Type, ElementType: field.ElementType,
			Nullable: field.Nullable, Comment: field.Comment,
		}
	}

	maxLimit := service.MaxFeatures
	if maxLimit <= 0 {
		maxLimit = 1000
	}
	if maxLimit > 10000 {
		maxLimit = 10000
	}
	defaultLimit := 50
	if maxLimit < defaultLimit {
		defaultLimit = maxLimit
	}
	defaultSelection := service.GetDefaultFields()
	if len(defaultSelection) == 0 {
		defaultSelection = allowed
	}
	operation := models.ConsumerOperation{
		Key: "query", Method: "POST", Path: "/api/query/" + service.ServiceName + "/query",
		InputKind: "structured_query", OutputKind: outputKind,
	}
	input := models.StructuredQueryInputContract{
		Kind: "structured_query", NamedParameters: consumerNamedParameters(service.GetNamedParameters()), Fields: inputFields, DefaultSelection: append([]string(nil), defaultSelection...),
		Filter:  models.ConsumerFilterContract{Combinators: []string{"and", "or", "not"}, MaxDepth: 16, MaxNodes: 256, MaxInValues: 1000},
		Order:   models.ConsumerOrderContract{Directions: []string{"asc", "desc"}, StableKey: append([]string{}, stableKey...)},
		Page:    models.ConsumerPageContract{Kind: "cursor", DefaultLimit: defaultLimit, MaxLimit: maxLimit},
		Formats: formats,
		Intent: models.ConsumerQueryIntent{
			Header: ConsumerQueryIntentHeader, AllowedValues: []string{"query", "export"}, DefaultValue: "query",
		},
	}
	output := models.TabularOutputContract{Kind: outputKind, Fields: outputFields, Spatial: spatialContract}
	fingerprint, err := consumerContractFingerprint([]models.ConsumerOperation{operation}, input, output)
	if err != nil {
		return nil, err
	}
	accessMode := "private"
	if service.PublicAccess {
		accessMode = "public"
	}
	descriptor := &models.ConsumerDescriptor{
		SchemaVersion: models.ConsumerDescriptorSchemaVersion,
		Ref:           models.ConsumerServiceReference{ServiceType: models.ConsumerServiceTypeQuery, ServiceID: service.ID},
		Title:         service.Title, Description: service.Description, Status: "active", AccessMode: accessMode,
		ContractFingerprint: fingerprint, ProtocolFingerprints: map[string]string{"rest_api": fingerprint}, Operations: []models.ConsumerOperation{operation},
		InputContract: input, OutputContract: output,
	}
	descriptor.ProtocolFingerprints = map[string]string{"rest_api": fingerprint}
	descriptor.ProtocolCapabilities = map[string]models.ConsumerProtocolCapability{
		"rest_api": {Version: "v1", Path: operation.Path, Fingerprint: fingerprint},
	}
	if service.IsOGCFeaturesEnabled() {
		ogc, err := BuildOGCConsumerDescriptor(service, supportsContains)
		if err != nil {
			return nil, err
		}
		descriptor.ProtocolFingerprints["ogc_features"] = ogc.ContractFingerprint
		descriptor.ProtocolCapabilities["ogc_features"] = ogc.ProtocolCapabilities["ogc_features"]
	}
	descriptor.ContractFingerprint, err = protocolContractFingerprint(descriptor.ProtocolFingerprints)
	if err != nil {
		return nil, err
	}
	return descriptor, nil
}

// BuildOGCConsumerDescriptor builds the public contract for an OGC-only
// service. OGC API Features is an independent protocol and must not require
// ADDP's native REST query endpoint to be enabled.
func BuildOGCConsumerDescriptor(service *models.QueryService, supportsContains bool) (*models.ConsumerDescriptor, error) {
	if service == nil || service.ID == 0 {
		return nil, fmt.Errorf("%w: query service identity is missing", ErrInvalidConsumerContract)
	}
	if err := ValidateOGCConsumerContract(service); err != nil {
		return nil, err
	}
	spatial := consumerSpatialContract(service)
	if spatial == nil {
		return nil, fmt.Errorf("%w: OGC Features requires a spatial output contract", ErrInvalidConsumerContract)
	}
	table := service.GetTableInfo()
	allowed := service.GetAllowedFields()
	filterable := stringSet(service.GetFilterableFields())
	fields := make(map[string]datatype.FieldInfo, len(table.Fields))
	for _, field := range table.Fields {
		fields[field.Name] = field
	}
	inputFields := make([]models.ConsumerQueryField, len(allowed))
	outputFields := make([]models.ConsumerOutputField, len(allowed))
	for i, name := range allowed {
		field, ok := fields[name]
		if !ok {
			return nil, fmt.Errorf("%w: invalid output scope", ErrInvalidConsumerContract)
		}
		_, canFilter := filterable[field.Name]
		inputFields[i] = models.ConsumerQueryField{Name: field.Name, Type: field.Type, ElementType: field.ElementType, Nullable: field.Nullable, Selectable: true, Filterable: canFilter, Operators: consumerFieldOperators(field, canFilter, spatial.PrimaryGeometryField, supportsContains), Sortable: !field.Nullable && isStableOrderFieldType(field.Type)}
		outputFields[i] = models.ConsumerOutputField{Name: field.Name, Type: field.Type, ElementType: field.ElementType, Nullable: field.Nullable, Comment: field.Comment}
	}
	maxLimit := service.MaxFeatures
	if maxLimit <= 0 {
		maxLimit = 1000
	}
	if maxLimit > 10000 {
		maxLimit = 10000
	}
	defaultLimit := 50
	if maxLimit < defaultLimit {
		defaultLimit = maxLimit
	}
	defaultSelection := service.GetDefaultFields()
	if len(defaultSelection) == 0 {
		defaultSelection = allowed
	}
	operation := models.ConsumerOperation{Key: "ogc_features", Method: "GET", Path: "/ogc/features/" + service.ServiceName + "/collections/" + service.ServiceName + "/items", InputKind: "ogc_features", OutputKind: models.ConsumerOutputKindSpatialTabular}
	input := models.StructuredQueryInputContract{Kind: "ogc_features", Fields: inputFields, DefaultSelection: append([]string(nil), defaultSelection...), Filter: models.ConsumerFilterContract{Combinators: []string{"and", "or", "not"}, MaxDepth: 16, MaxNodes: 256, MaxInValues: 1000}, Order: models.ConsumerOrderContract{Directions: []string{"asc", "desc"}, StableKey: append([]string{}, service.GetStableKey()...)}, Page: models.ConsumerPageContract{Kind: "offset", DefaultLimit: defaultLimit, MaxLimit: maxLimit}, Formats: []string{"geojson"}}
	output := models.TabularOutputContract{Kind: models.ConsumerOutputKindSpatialTabular, Fields: outputFields, Spatial: spatial}
	fingerprint, err := consumerContractFingerprint([]models.ConsumerOperation{operation}, input, output)
	if err != nil {
		return nil, err
	}
	accessMode := "private"
	if service.PublicAccess {
		accessMode = "public"
	}
	return &models.ConsumerDescriptor{SchemaVersion: models.ConsumerDescriptorSchemaVersion, Ref: models.ConsumerServiceReference{ServiceType: models.ConsumerServiceTypeQuery, ServiceID: service.ID}, Title: service.Title, Description: service.Description, Status: "active", AccessMode: accessMode, ContractFingerprint: fingerprint, ProtocolFingerprints: map[string]string{"ogc_features": fingerprint}, ProtocolCapabilities: map[string]models.ConsumerProtocolCapability{"ogc_features": {Version: "1.0", Path: operation.Path, Fingerprint: fingerprint}}, Operations: []models.ConsumerOperation{operation}, InputContract: input, OutputContract: output}, nil
}

// ValidateOGCConsumerContract validates OGC Features before persistence assigns
// the service ID needed by the public descriptor.
func ValidateOGCConsumerContract(service *models.QueryService) error {
	if service == nil || !service.IsOGCFeaturesEnabled() {
		return fmt.Errorf("%w: OGC Features is not enabled", ErrInvalidConsumerContract)
	}
	if err := ValidateQueryPublicationContract(service); err != nil {
		return err
	}
	if consumerSpatialContract(service) == nil {
		return fmt.Errorf("%w: OGC Features requires a spatial output contract", ErrInvalidConsumerContract)
	}
	return nil
}

// ValidateQueryConsumerContract is the single publication invariant shared by
// creation, updates, status restoration, data migration, and descriptor reads.
func ValidateQueryConsumerContract(service *models.QueryService) error {
	if err := ValidateQueryPublicationContract(service); err != nil {
		return err
	}
	if !service.IsRESTAPIEnabled() {
		return fmt.Errorf("%w: REST query protocol is not enabled", ErrInvalidConsumerContract)
	}
	if len(consumerRESTFormats(service, service.HasGeometry())) == 0 {
		return fmt.Errorf("%w: REST response formats are missing", ErrInvalidConsumerContract)
	}
	return nil
}

// ValidateQueryPublicationContract validates facts shared by every query
// protocol. It deliberately does not require the native REST protocol.
func ValidateQueryPublicationContract(service *models.QueryService) error {
	if service == nil || service.Status != "active" || (!service.IsRESTAPIEnabled() && !service.IsOGCFeaturesEnabled()) {
		return fmt.Errorf("%w: query service is not consumable", ErrInvalidConsumerContract)
	}
	if service.ConfigType == "analytical" {
		if err := validateAnalyticalPublication(service); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidConsumerContract, err)
		}
	} else if _, err := validateQueryServiceNamedParameters(service.ConfigType, service.SqlQuery, service.NamedParameters); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidConsumerContract, err)
	}

	table := service.GetTableInfo()
	if table == nil || len(table.Fields) == 0 {
		return fmt.Errorf("%w: output fields are missing", ErrInvalidConsumerContract)
	}
	stableKey := service.GetStableKey()
	if _, err := validateStableKey(stableKey, table); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidConsumerContract, err)
	}

	for _, field := range table.Fields {
		if strings.TrimSpace(field.Name) == "" || !datatype.IsKnownFieldType(field.Type) {
			return fmt.Errorf("%w: output field is invalid", ErrInvalidConsumerContract)
		}
	}
	config := service.DataConfig
	if config == nil {
		config = models.JSONB{}
	}
	configCopy := make(models.JSONB, len(config))
	for key, value := range config {
		configCopy[key] = value
	}
	if err := validateQueryFieldPolicy(configCopy, table); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidConsumerContract, err)
	}
	return nil
}

func consumerNamedParameters(parameters []models.QueryServiceNamedParameter) []models.ConsumerNamedParameter {
	result := make([]models.ConsumerNamedParameter, 0, len(parameters))
	for _, parameter := range parameters {
		result = append(result, models.ConsumerNamedParameter{
			Name: parameter.Name, Type: parameter.Type, Required: parameter.Required,
			Presentation: parameter.Presentation, Description: parameter.Description, Default: parameter.Default, Options: parameter.Options,
		})
	}
	return result
}

func consumerContractFingerprint(
	operations []models.ConsumerOperation,
	input models.StructuredQueryInputContract,
	output models.TabularOutputContract,
) (string, error) {
	payload := struct {
		Operations []models.ConsumerOperation          `json:"operations"`
		Input      models.StructuredQueryInputContract `json:"input_contract"`
		Output     models.TabularOutputContract        `json:"output_contract"`
	}{Operations: operations, Input: input, Output: output}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("%w: encode fingerprint payload: %v", ErrInvalidConsumerContract, err)
	}
	digest := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

func protocolContractFingerprint(protocols map[string]string) (string, error) {
	encoded, err := json.Marshal(protocols)
	if err != nil {
		return "", fmt.Errorf("%w: encode protocol fingerprint payload: %v", ErrInvalidConsumerContract, err)
	}
	digest := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

func consumerFieldOperators(field datatype.FieldInfo, filterable bool, geometryField string, supportsContains bool) []string {
	if !filterable {
		return []string{}
	}
	if datatype.IsSpatialFieldType(field.Type) {
		if field.Name == geometryField {
			return []string{"bbox_intersects", "is_null", "is_not_null"}
		}
		return []string{"is_null", "is_not_null"}
	}
	if !isStableOrderFieldType(field.Type) {
		return []string{"is_null", "is_not_null"}
	}
	operators := []string{"eq", "ne", "in", "is_null", "is_not_null"}
	if field.Type != datatype.FieldTypeBool {
		operators = append(operators, "lt", "lte", "gt", "gte")
	}
	if supportsContains && field.Type == datatype.FieldTypeString {
		operators = append(operators, "contains")
	}
	return operators
}

func consumerRESTFormats(service *models.QueryService, spatial bool) []string {
	config := service.GetProtocolConfig("rest_api")
	var raw []string
	switch values := config["formats"].(type) {
	case []string:
		raw = values
	case []interface{}:
		for _, value := range values {
			if format, ok := value.(string); ok {
				raw = append(raw, format)
			}
		}
	}
	if _, declared := config["formats"]; !declared {
		raw = []string{"json", "csv"}
		if spatial {
			raw = append(raw, "geojson")
		}
	}
	allowed := map[string]bool{"json": true, "csv": true, "geojson": spatial}
	seen := map[string]struct{}{}
	for _, value := range raw {
		format := strings.ToLower(strings.TrimSpace(value))
		if !allowed[format] {
			continue
		}
		if _, exists := seen[format]; exists {
			continue
		}
		seen[format] = struct{}{}
	}
	result := make([]string, 0, len(seen))
	for _, format := range []string{"json", "csv", "geojson"} {
		if _, exists := seen[format]; exists {
			result = append(result, format)
		}
	}
	return result
}

func QueryServiceSupportsRESTFormat(service *models.QueryService, format string) bool {
	if service == nil {
		return false
	}
	for _, supported := range consumerRESTFormats(service, service.HasGeometry()) {
		if supported == format {
			return true
		}
	}
	return false
}

func QueryServiceVersion(service *models.QueryService) string {
	return serviceDependencyVersion(service)
}

// BuildQueryConsumerImpact creates the public lifecycle summary shown on a
// query service detail page. It reuses the same descriptor builder as API
// consumers and deliberately omits source locators and execution details.
func BuildQueryConsumerImpact(service *models.QueryService) models.QueryConsumerImpact {
	impact := models.QueryConsumerImpact{
		AddressStable:                   true,
		OfflineTemporarilyUnavailable:   true,
		SourceGrantRevocationStopsQuery: true,
		RestEnabled:                     service != nil && service.IsRESTAPIEnabled(),
		OGCFeaturesEnabled:              service != nil && service.IsOGCFeaturesEnabled(),
	}
	if service == nil {
		return impact
	}
	// Descriptor validation requires an active service. The public impact still
	// describes the last published contract while a service is temporarily
	// offline, so build it from an in-memory active copy without changing the
	// persisted model.
	contractService := *service
	contractService.Status = "active"
	descriptor, err := BuildQueryConsumerDescriptor(&contractService, false)
	if err != nil {
		return impact
	}
	payload, err := json.Marshal(struct {
		ContractFingerprint string `json:"contract_fingerprint"`
		RestEnabled         bool   `json:"rest_enabled"`
		OGCFeaturesEnabled  bool   `json:"ogc_features_enabled"`
	}{
		ContractFingerprint: descriptor.ContractFingerprint,
		RestEnabled:         impact.RestEnabled,
		OGCFeaturesEnabled:  impact.OGCFeaturesEnabled,
	})
	if err != nil {
		return impact
	}
	digest := sha256.Sum256(payload)
	impact.ContractFingerprint = "sha256:" + hex.EncodeToString(digest[:])
	impact.ProtocolFingerprints = descriptor.ProtocolFingerprints
	impact.ProtocolCapabilities = descriptor.ProtocolCapabilities
	return impact
}

func consumerSpatialContract(service *models.QueryService) *models.ConsumerSpatialContract {
	spatial := service.GetSpatialInfo()
	if spatial == nil || spatial.PrimaryGeometryName() == "" {
		return nil
	}
	fields := make([]models.ConsumerGeometryField, 0, len(spatial.GeometryColumns))
	for _, field := range spatial.GeometryColumns {
		fields = append(fields, models.ConsumerGeometryField{
			Name: field.Name, GeometryType: field.GeometryType, SRID: cloneInt(field.SRID),
			CRSRef: field.CRSRef, Dimension: cloneInt(field.Dimension),
		})
	}
	return &models.ConsumerSpatialContract{
		PrimaryGeometryField: spatial.PrimaryGeometryName(), SRID: cloneInt(spatial.SRID),
		CRSRef: spatial.CRSRef, GeometryFields: fields,
	}
}

func stringSet(values []string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func (s *ConsumerCatalogService) supportsContains(ctx context.Context, service *models.QueryService, cache map[uint]bool) (bool, error) {
	engineID := service.GetEngineID()
	if service.UsesFederatedQueryRuntime() {
		engineID = *service.RuntimeEngineID
	}
	if supported, ok := cache[engineID]; ok {
		return supported, nil
	}
	engine, err := s.systemClient.GetEngineForTenant(ctx, service.TenantID, engineID)
	if err != nil {
		return false, fmt.Errorf("resolve consumer query engine: %w", err)
	}
	if engine == nil {
		return false, fmt.Errorf("missing consumer query engine")
	}
	supported := textPredicateDialect(engine.EngineType) != nil
	cache[engineID] = supported
	return supported, nil
}
