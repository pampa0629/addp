package service

import (
	"context"
	"encoding/json"
	"errors"
	commonmodels "github.com/addp/common/models"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/service/internal/models"
)

func TestBuildQueryConsumerDescriptorProjectsOnlyPublicContract(t *testing.T) {
	service := consumerDescriptorTestService()
	service.NamedParameters = []models.QueryServiceNamedParameter{{
		Name: "threshold", Type: datatype.FieldTypeDouble, Required: false, Default: 0.5, Description: "Minimum score",
	}}
	service.SqlQuery = "SELECT * FROM secret_source WHERE value >= :threshold"
	descriptor, err := BuildQueryConsumerDescriptor(service, false)
	if err != nil {
		t.Fatal(err)
	}
	if descriptor.SchemaVersion != models.ConsumerDescriptorSchemaVersion ||
		descriptor.Ref.ServiceType != models.ConsumerServiceTypeQuery || descriptor.Ref.ServiceID != service.ID ||
		descriptor.OutputContract.Kind != models.ConsumerOutputKindSpatialTabular {
		t.Fatalf("unexpected descriptor identity: %#v", descriptor)
	}
	if descriptor.InputContract.Page.MaxLimit != 500 || descriptor.InputContract.Page.DefaultLimit != 50 {
		t.Fatalf("unexpected page contract: %#v", descriptor.InputContract.Page)
	}
	if len(descriptor.InputContract.DefaultSelection) != 3 || descriptor.InputContract.Filter.MaxInValues != 1000 {
		t.Fatalf("unexpected structured query defaults: %#v", descriptor.InputContract)
	}
	if len(descriptor.InputContract.NamedParameters) != 1 || descriptor.InputContract.NamedParameters[0].Name != "threshold" || descriptor.InputContract.NamedParameters[0].Default != 0.5 {
		t.Fatalf("unexpected named parameters: %#v", descriptor.InputContract.NamedParameters)
	}
	if got := descriptor.InputContract.Fields[1].Operators; !containsConsumerValue(got, "gte") {
		t.Fatalf("numeric filter operators = %#v", got)
	}
	if got := descriptor.InputContract.Fields[2].Operators; !containsConsumerValue(got, "bbox_intersects") {
		t.Fatalf("spatial filter operators = %#v", got)
	}
	encoded, err := json.Marshal(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	payload := string(encoded)
	for _, forbidden := range []string{
		"sql_query", "engine_id", "runtime_engine_id", "schema_name", "table_name",
		"secret-source-table", "SELECT * FROM secret_source", "dependency-secret",
	} {
		if strings.Contains(payload, forbidden) {
			t.Fatalf("consumer descriptor leaked %q: %s", forbidden, payload)
		}
	}
}

func TestBuildTileConsumerDescriptorProjectsPublicContract(t *testing.T) {
	service := &models.TileService{
		ID: 77, TenantID: 7, ServiceName: "roads", Title: "道路底图", Description: "二维瓦片",
		DefaultSRID: 3857, Status: "active", CreatedBy: 12,
		Protocols: models.JSONB{
			"xyz":       map[string]interface{}{"enabled": true, "formats": []interface{}{"mvt"}},
			"ogc_tiles": map[string]interface{}{"enabled": true},
		},
		Extent: models.JSONB{"extent": []interface{}{-180.0, -85.0, 180.0, 85.0}},
		Layers: []models.TileServiceLayer{
			{ID: 1, ServiceID: 77, LayerName: "roads", Title: "道路", Description: "道路图层", LayerType: "dynamic", Enabled: true,
				LayerConfig: models.JSONB{"source": map[string]interface{}{"engine_id": 999, "schema": "secret", "table": "roads"}}},
			{ID: 2, ServiceID: 77, LayerName: "disabled", Title: "Disabled", Enabled: false},
		},
	}
	descriptor, err := BuildTileConsumerDescriptor(service)
	if err != nil {
		t.Fatal(err)
	}
	if descriptor.Ref.ServiceType != models.ConsumerServiceTypeTile || descriptor.Ref.ServiceID != 77 || descriptor.OutputContract.Kind != "" {
		t.Fatalf("unexpected tile descriptor identity: %#v", descriptor)
	}
	if descriptor.Tile == nil || descriptor.Tile.Authorization != models.ConsumerAuthorizationAuthorized || len(descriptor.Tile.Protocols) != 2 || len(descriptor.Tile.Layers) != 1 {
		t.Fatalf("unexpected tile contract: %#v", descriptor.Tile)
	}
	if descriptor.Tile.CRS.CRSRef != "EPSG:3857" || len(descriptor.Tile.Extent) != 4 || descriptor.ContractFingerprint == "" {
		t.Fatalf("missing tile spatial contract: %#v", descriptor.Tile)
	}
	encoded, err := json.Marshal(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	payload := string(encoded)
	for _, forbidden := range []string{"engine_id", `"schema":`, "secret", `"table":`, "layer_config", "credentials", "s3://"} {
		if strings.Contains(payload, forbidden) {
			t.Fatalf("tile descriptor leaked %q: %s", forbidden, payload)
		}
	}
}

func TestBuildTileConsumerDescriptorFailsClosedForInactiveOrMissingLayers(t *testing.T) {
	service := &models.TileService{ID: 1, ServiceName: "roads", DefaultSRID: 3857, Status: "inactive", Protocols: models.JSONB{"xyz": map[string]interface{}{"enabled": true}}, Layers: []models.TileServiceLayer{{LayerName: "roads", Enabled: true}}}
	if _, err := BuildTileConsumerDescriptor(service); !errors.Is(err, ErrInvalidConsumerContract) {
		t.Fatalf("inactive tile service error = %v", err)
	}
	service.Status = "active"
	service.Layers[0].Enabled = false
	if _, err := BuildTileConsumerDescriptor(service); !errors.Is(err, ErrInvalidConsumerContract) {
		t.Fatalf("disabled tile layer error = %v", err)
	}
}

func TestTileAuthorizationStatesHaveStableConsumerSemantics(t *testing.T) {
	states := []models.ConsumerAuthorizationState{
		models.ConsumerAuthorizationAuthorized,
		models.ConsumerAuthorizationRequestRequired,
		models.ConsumerAuthorizationRequestPending,
		models.ConsumerAuthorizationExpired,
		models.ConsumerAuthorizationRevoked,
		models.ConsumerAuthorizationUnavailable,
	}
	if len(states) != 6 || states[0] != "authorized" || states[3] != "expired" || states[4] != "revoked" {
		t.Fatalf("unexpected authorization states: %#v", states)
	}
}

func TestBuildQueryConsumerImpactIsStableAndPublic(t *testing.T) {
	service := consumerDescriptorTestService()
	first := BuildQueryConsumerImpact(service)
	service.Status = "inactive"
	second := BuildQueryConsumerImpact(service)
	if first.ContractFingerprint == "" || first.ContractFingerprint != second.ContractFingerprint {
		t.Fatalf("inactive lifecycle changed public contract fingerprint: first=%+v second=%+v", first, second)
	}
	if !first.AddressStable || !first.OfflineTemporarilyUnavailable || !first.SourceGrantRevocationStopsQuery {
		t.Fatalf("missing lifecycle impact: %+v", first)
	}
	if !first.RestEnabled || first.OGCFeaturesEnabled {
		t.Fatalf("unexpected protocol impact: %+v", first)
	}
	encoded, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"dependency-secret", "secret-source-table", "engine_id", "source_snapshot"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("consumer impact leaked %q: %s", forbidden, encoded)
		}
	}
}

func TestBuildQueryConsumerDescriptorSupportsRESTOnlyOGCOnlyAndBoth(t *testing.T) {
	for _, tc := range []struct {
		name string
		rest bool
		ogc  bool
		want int
	}{
		{name: "rest-only", rest: true, ogc: false, want: 1},
		{name: "ogc-only", rest: false, ogc: true, want: 1},
		{name: "both", rest: true, ogc: true, want: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := consumerDescriptorTestService()
			service.Protocols = models.JSONB{
				"rest_api":     map[string]interface{}{"enabled": tc.rest, "formats": []interface{}{"json", "csv", "geojson"}},
				"ogc_features": map[string]interface{}{"enabled": tc.ogc, "version": "1.0"},
			}
			descriptor, err := BuildQueryConsumerDescriptor(service, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(descriptor.ProtocolFingerprints) != tc.want {
				t.Fatalf("protocol fingerprints=%v", descriptor.ProtocolFingerprints)
			}
			if descriptor.ContractFingerprint == "" {
				t.Fatal("missing aggregate fingerprint")
			}
			if len(descriptor.ProtocolCapabilities) != tc.want {
				t.Fatalf("protocol capabilities=%v", descriptor.ProtocolCapabilities)
			}
			if tc.ogc {
				if descriptor.ProtocolFingerprints["ogc_features"] == "" {
					t.Fatal("missing OGC Features protocol fingerprint")
				}
				if !tc.rest && (descriptor.Operations[0].Key != "ogc_features" || descriptor.Operations[0].Method != "GET") {
					t.Fatalf("unexpected OGC operation: %#v", descriptor.Operations)
				}
			}
			if tc.rest && descriptor.ProtocolFingerprints["rest_api"] == "" {
				t.Fatal("missing ADDP REST protocol fingerprint")
			}
			for protocol, capability := range descriptor.ProtocolCapabilities {
				if capability.Fingerprint != descriptor.ProtocolFingerprints[protocol] || capability.Path == "" || capability.Version == "" {
					t.Fatalf("invalid %s capability: %#v", protocol, capability)
				}
			}
		})

	}
}

func TestValidateQueryConsumerContractRejectsIncompleteActiveService(t *testing.T) {
	service := consumerDescriptorTestService()
	delete(service.DataConfig, models.QueryServiceSourceSnapshotKey)

	err := ValidateQueryConsumerContract(service)
	if !errors.Is(err, ErrInvalidConsumerContract) || !strings.Contains(err.Error(), "output fields are missing") {
		t.Fatalf("ValidateQueryConsumerContract() error = %v", err)
	}
}

func TestConsumerContractFingerprintChangesOnlyWithPublicContract(t *testing.T) {
	service := consumerDescriptorTestService()
	initial, err := BuildQueryConsumerDescriptor(service, false)
	if err != nil {
		t.Fatal(err)
	}

	service.Title = "renamed"
	service.Description = "new description"
	service.PublicAccess = !service.PublicAccess
	snapshot := service.SourceSnapshot()
	snapshot.DependencyHash = "content-refresh-only"
	snapshot.CapturedAt = snapshot.CapturedAt.Add(time.Hour)
	service.DataConfig[models.QueryServiceSourceSnapshotKey] = queryServiceSnapshotPayload(snapshot)
	refreshed, err := BuildQueryConsumerDescriptor(service, false)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.ContractFingerprint != initial.ContractFingerprint {
		t.Fatalf("metadata/content refresh changed contract fingerprint: %s != %s", refreshed.ContractFingerprint, initial.ContractFingerprint)
	}

	snapshot.Table.Fields[1].Type = datatype.FieldTypeDouble
	service.DataConfig[models.QueryServiceSourceSnapshotKey] = queryServiceSnapshotPayload(snapshot)
	changed, err := BuildQueryConsumerDescriptor(service, false)
	if err != nil {
		t.Fatal(err)
	}
	if changed.ContractFingerprint == initial.ContractFingerprint {
		t.Fatal("public field type change did not change contract fingerprint")
	}
}

func TestQueryShapeFingerprintExcludesFilterLiterals(t *testing.T) {
	request := &models.QueryExecutionRequest{
		Parameters: map[string]interface{}{"threshold": 10},
		Select:     []string{"category", "value"},
		Filter:     &models.QueryFilter{Field: "category", Op: "eq", Value: "secret-a"},
		OrderBy:    []models.QueryOrder{{Field: "id", Direction: "asc"}},
		Page:       models.QueryPageRequest{Limit: 100, Cursor: "secret-cursor-a"},
		Format:     "json",
	}
	first, err := QueryShapeFingerprint(request)
	if err != nil {
		t.Fatal(err)
	}
	request.Filter.Value = "secret-b"
	request.Parameters["threshold"] = 20
	request.Page.Cursor = "secret-cursor-b"
	second, err := QueryShapeFingerprint(request)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("literal-only change altered query shape: %s != %s", first, second)
	}
	request.Parameters["other"] = true
	parameterShape, err := QueryShapeFingerprint(request)
	if err != nil {
		t.Fatal(err)
	}
	if parameterShape == first {
		t.Fatal("named parameter key change did not alter query shape")
	}
	delete(request.Parameters, "other")
	request.Filter.Op = "ne"
	third, err := QueryShapeFingerprint(request)
	if err != nil {
		t.Fatal(err)
	}
	if third == first {
		t.Fatal("operator change did not alter query shape")
	}
}

func consumerDescriptorTestService() *models.QueryService {
	engine := uint(2)
	srid := 4326
	dimension := 2
	snapshot := &models.QueryServiceDependencySnapshot{
		CapturedAt:     time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC),
		DependencyHash: "dependency-secret",
		Table: &datatype.TableInfo{Fields: []datatype.FieldInfo{
			{Name: "id", Type: datatype.FieldTypeBigInt, Nullable: false},
			{Name: "value", Type: datatype.FieldTypeInt, Nullable: true},
			{Name: "location", Type: datatype.FieldTypeGeometry, Nullable: true},
		}},
		Spatial: &datatype.SpatialInfo{
			SRID: &srid, CRSRef: "EPSG:4326", PrimaryGeometryColumn: "location",
			GeometryColumns: []datatype.GeometryColumnInfo{{Name: "location", GeometryType: "Point", SRID: &srid, Dimension: &dimension}},
		},
	}
	return &models.QueryService{
		ID: 42, TenantID: 7, ServiceName: "consumer-test", Title: "Consumer test",
		Description: "descriptor", ConfigType: "sql", EngineID: &engine, SqlQuery: "SELECT * FROM secret_source",
		SchemaName: "private_schema", TargetTable: "secret-source-table",
		DataConfig: models.JSONB{
			models.QueryServiceSourceSnapshotKey: queryServiceSnapshotPayload(snapshot),
			"stable_key":                         []interface{}{"id"},
			"filterable_fields":                  []interface{}{"value", "location"},
		},
		Protocols: models.JSONB{"rest_api": map[string]interface{}{
			"enabled": true, "formats": []interface{}{"json", "csv", "geojson"},
		}},
		PublicAccess: false, MaxFeatures: 500, Status: "active",
	}
}

func containsConsumerValue(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func TestConsumerContainsContractRequiresTextAndProvider(t *testing.T) {
	s := consumerDescriptorTestService()
	snapshot := s.SourceSnapshot()
	snapshot.Table.Fields = append(snapshot.Table.Fields, datatype.FieldInfo{Name: "nickname", Type: datatype.FieldTypeString})
	s.DataConfig[models.QueryServiceSourceSnapshotKey] = queryServiceSnapshotPayload(snapshot)
	s.DataConfig["filterable_fields"] = []interface{}{"value", "location", "nickname"}
	before, err := BuildQueryConsumerDescriptor(s, false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := BuildQueryConsumerDescriptor(s, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range after.InputContract.Fields {
		has := containsConsumerValue(f.Operators, "contains")
		if has != (f.Filterable && f.Type == datatype.FieldTypeString) {
			t.Fatalf("invalid contains capability: %#v", f)
		}
		found = found || has
	}
	if !found || before.ContractFingerprint == after.ContractFingerprint {
		t.Fatal("capability change not fingerprinted")
	}
}

type containsEngineStub struct {
	calls              int
	tenantID, engineID uint
	engineType         string
	err                error
}

func (s *containsEngineStub) GetEngineForTenant(ctx context.Context, tenantID, engineID uint) (*commonmodels.Engine, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	s.calls++
	s.tenantID = tenantID
	s.engineID = engineID
	return &commonmodels.Engine{EngineType: s.engineType}, s.err
}
func TestConsumerContainsResolvesTenantEngineAndFailsClosed(t *testing.T) {
	source := consumerDescriptorTestService()
	source.TenantID = 7
	id := uint(2)
	source.EngineID = &id
	client := &containsEngineStub{engineType: "postgresql"}
	catalog := &ConsumerCatalogService{systemClient: client}
	cache := map[uint]bool{}
	for range 2 {
		if supported, err := catalog.supportsContains(t.Context(), source, cache); err != nil || !supported {
			t.Fatal(supported, err)
		}
	}
	if client.calls != 1 || client.tenantID != 7 || client.engineID != 2 {
		t.Fatal(client)
	}
	client.err = errors.New("unavailable")
	if supported, err := catalog.supportsContains(t.Context(), source, map[uint]bool{}); err == nil || supported {
		t.Fatal("used stale capability")
	}
	client.err = nil
	client.engineType = "oracle"
	if supported, err := catalog.supportsContains(t.Context(), source, map[uint]bool{}); err != nil || supported {
		t.Fatal(supported, err)
	}
	runtimeID := uint(9)
	source.RuntimeEngineID = &runtimeID
	if _, err := catalog.supportsContains(t.Context(), source, map[uint]bool{}); err != nil || client.engineID != 9 {
		t.Fatal("wrong execution engine", err)
	}
}
