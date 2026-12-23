package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/datatype"
	commonModels "github.com/addp/common/models"
	serviceModels "github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type recordingQueryServiceTokenProvider struct {
	tenantID atomic.Uint32
}

func (provider *recordingQueryServiceTokenProvider) Token(_ context.Context, tenantID uint) (string, error) {
	provider.tenantID.Store(uint32(tenantID))
	return "addp_at_service_token", nil
}

func TestCreateServiceUsesTenantContextForDirectSQLEngine(t *testing.T) {
	tokenProvider := &recordingQueryServiceTokenProvider{}
	systemServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer systemServer.Close()

	engineID := uint(3)
	svc := NewQueryServiceService(nil, commonClient.NewSystemClient(systemServer.URL, tokenProvider), nil, "")
	_, err := svc.CreateService(context.Background(), &serviceModels.CreateQueryServiceRequest{
		ServiceName: "commerce-order-analysis",
		Title:       "Commerce order analysis",
		ConfigType:  "sql",
		EngineID:    &engineID,
		SqlQuery:    "SELECT order_no FROM orders",
		OutputContract: &serviceModels.QueryServiceOutputContract{Table: &datatype.TableInfo{
			Fields: []datatype.FieldInfo{{Name: "order_no", Type: datatype.FieldTypeString}},
		}},
	}, 7, 11)
	if err == nil {
		t.Fatal("CreateService(context.Background(), ) error = nil, want System API failure")
	}
	if got := tokenProvider.tenantID.Load(); got != 7 {
		t.Fatalf("System service token tenant ID = %d, want 7", got)
	}
}

func TestQueryServiceReadKeepsNamedParameterArrayContract(t *testing.T) {
	db := openQueryServiceCreateTestDB(t)
	repo := repository.NewQueryServiceRepository(db)
	svc := NewQueryServiceService(repo, nil, nil, "")
	engineID := uint(3)
	for i, definitions := range [][]serviceModels.QueryServiceNamedParameter{
		nil, {}, {{Name: "minimum_id", Type: datatype.FieldTypeInt, Required: true}},
	} {
		query := "SELECT id FROM accounts ORDER BY id"
		if len(definitions) > 0 {
			query = "SELECT id FROM accounts WHERE id>=:minimum_id ORDER BY id"
		}
		snapshot := buildSQLDependencySnapshot(query, &serviceModels.QueryServiceOutputContract{Table: &datatype.TableInfo{
			Fields: []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeBigInt}},
		}}, time.Now())
		item := &serviceModels.QueryService{TenantID: 7, ServiceName: fmt.Sprintf("array_contract_%d", i), Title: "Array contract",
			ConfigType: "sql", EngineID: &engineID, SqlQuery: query, CreatedBy: 11,
			NamedParameters: append([]serviceModels.QueryServiceNamedParameter{}, definitions...),
			DataConfig:      serviceModels.JSONB{serviceModels.QueryServiceSourceSnapshotKey: queryServiceSnapshotPayload(snapshot)},
			Protocols:       serviceModels.JSONB{},
		}
		if err := repo.Create(item); err != nil {
			t.Fatal(err)
		}
		dto, err := svc.GetService(item.ID, 7)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(dto)
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &wire); err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(append([]serviceModels.QueryServiceNamedParameter{}, definitions...))
		if string(wire["named_parameters"]) != string(want) {
			t.Fatalf("named_parameters = %s, want array %s", wire["named_parameters"], want)
		}
		if dto.SqlQuery != query || dto.DataConfig[serviceModels.QueryServiceSourceSnapshotKey].(map[string]interface{})["source"] != nil {
			t.Fatal("parameter serialization changed SQL or invented a Meta source")
		}
	}
}

func TestCreateServiceRemovesRecordWhenLineagePublicationFails(t *testing.T) {
	db := openQueryServiceCreateTestDB(t)
	metaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/system/engines/9":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 9, "engine_type": "mysql"})
		case "/api/v1/meta/items/33":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(commonModels.MetaItem{
				ID: 33, TenantID: 7, EngineID: 9, ItemType: "table", Name: "sales", FullName: "public.sales", Fingerprint: "sales-fingerprint",
				Attributes: map[string]interface{}{
					"item": map[string]interface{}{"data_type": "table"},
					"type_info": map[string]interface{}{"table": map[string]interface{}{
						"fields": []interface{}{
							map[string]interface{}{"name": "id", "type": "bigint", "native_type": "int8", "nullable": false, "primary_key": true},
							map[string]interface{}{"name": "name", "type": "string", "native_type": "text", "nullable": true},
						},
						"primary_key": []interface{}{"id"},
					}},
				},
			})
		case "/api/v1/meta/lineage/services":
			http.Error(w, "lineage unavailable", http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	defer metaServer.Close()

	metaClient := commonClient.NewMetaClient(metaServer.URL, commonClient.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) {
		return "test-token", nil
	}))
	svc := NewQueryServiceService(repository.NewQueryServiceRepository(db), commonClient.NewSystemClient(metaServer.URL, &recordingQueryServiceTokenProvider{}), metaClient, "")
	engineID := uint(9)
	_, err := svc.CreateService(context.Background(), &serviceModels.CreateQueryServiceRequest{
		ServiceName: "lineage_failure", Title: "Lineage failure", ConfigType: "table", EngineID: &engineID,
		DataConfig: map[string]interface{}{
			"locator":           "addp://engine/9/path/public/sales?type=table&item_id=33",
			"default_fields":    []string{"id", "name"},
			"filterable_fields": []string{"name"},
		},
	}, 7, 11)
	if err == nil || !strings.Contains(err.Error(), "record service lineage publication failed") {
		t.Fatalf("expected lineage publication failure, got %v", err)
	}
	var count int64
	if err := db.Model(&serviceModels.QueryService{}).Where("service_name = ?", "lineage_failure").Count(&count).Error; err != nil {
		t.Fatalf("count query services: %v", err)
	}
	if count != 0 {
		t.Fatalf("persisted query services = %d, want 0 after lineage publication failure", count)
	}
}

func openQueryServiceCreateTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:query-service-create-lineage?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS service").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE service.query_services (
        source_revision TEXT NOT NULL DEFAULT '',
        version INTEGER NOT NULL DEFAULT 1,
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		service_name TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL,
		description TEXT,
		keywords TEXT,
		config_type TEXT NOT NULL,
		engine_id INTEGER,
		runtime_engine_id INTEGER,
		schema_name TEXT,
		table_name TEXT,
		sql_query TEXT,
		named_parameters JSON NOT NULL DEFAULT '[]',
		data_config JSON NOT NULL,
		protocols JSON NOT NULL,
		public_access BOOLEAN,
		max_features INTEGER,
		status TEXT,
		error_message TEXT,
		owner_membership_id INTEGER NOT NULL DEFAULT 0, created_by INTEGER NOT NULL,
		created_at DATETIME,
		updated_at DATETIME
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&serviceModels.QueryDraft{}, &serviceModels.QueryAccessRule{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { sqlDB.Close() })
	return db
}

func TestBuildTableDependencySnapshotUsesCommonFacts(t *testing.T) {
	t.Parallel()

	scannedAt := time.Date(2026, 7, 14, 8, 0, 0, 0, time.UTC)
	item := &commonModels.MetaItem{
		ID:          33,
		EngineID:    9,
		ItemType:    "object",
		Name:        "sales.parquet",
		Fingerprint: "item-fingerprint-33",
		ScannedAt:   &scannedAt,
		Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "table",
				"format":    "parquet",
				"layout":    "single",
			},
			"storage": map[string]interface{}{
				"physical_path": "bucket/public/sales.parquet",
			},
			"type_info": map[string]interface{}{
				"table": map[string]interface{}{
					"fields": []interface{}{
						map[string]interface{}{"name": "id", "type": "bigint", "native_type": "int8", "primary_key": true},
						map[string]interface{}{"name": "shape", "type": "geometry", "native_type": "geometry"},
					},
					"primary_key": []interface{}{"id"},
					"row_count":   int64(100),
				},
			},
			"capabilities": map[string]interface{}{
				"spatial": map[string]interface{}{
					"geometry_columns": []interface{}{
						map[string]interface{}{"name": "shape", "geometry_type": "Point", "srid": 32650, "crs_ref": "EPSG:32650"},
					},
					"primary_geometry_column": "shape",
					"extent":                  []interface{}{500000.0, 3500000.0, 510000.0, 3510000.0},
				},
			},
		},
	}

	snapshot, err := buildTableDependencySnapshot(item, scannedAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("buildTableDependencySnapshot() error = %v", err)
	}
	if snapshot.Source == nil || snapshot.Source.ItemID != 33 || snapshot.Source.ItemFingerprint != "item-fingerprint-33" {
		t.Fatalf("source = %#v", snapshot.Source)
	}
	if snapshot.Table == nil || len(snapshot.Table.Fields) != 2 || snapshot.Table.RowCount != nil {
		t.Fatalf("table = %#v", snapshot.Table)
	}
	if snapshot.Spatial == nil || snapshot.Spatial.PrimaryGeometryName() != "shape" || snapshot.Spatial.Extent == nil {
		t.Fatalf("spatial = %#v", snapshot.Spatial)
	}
	if snapshot.ObjectTable == nil || snapshot.ObjectTable.PhysicalPath != "bucket/public/sales.parquet" {
		t.Fatalf("object table = %#v", snapshot.ObjectTable)
	}
	if snapshot.DependencyHash == "" {
		t.Fatal("dependency hash is empty")
	}
}

func TestValidateQueryFieldPolicyNormalizesAndRejectsUnknownFields(t *testing.T) {
	t.Parallel()

	table := &datatype.TableInfo{Fields: []datatype.FieldInfo{
		{Name: "id", Type: datatype.FieldTypeBigInt},
		{Name: "name", Type: datatype.FieldTypeString},
	}}
	config := serviceModels.JSONB{
		"default_fields":    []interface{}{" id ", "name"},
		"filterable_fields": []string{"name"},
	}
	if err := validateQueryFieldPolicy(config, table); err != nil {
		t.Fatalf("validateQueryFieldPolicy() error = %v", err)
	}
	if fields, ok := config["default_fields"].([]string); !ok || len(fields) != 2 || fields[0] != "id" {
		t.Fatalf("normalized default fields = %#v", config["default_fields"])
	}
	if err := validateQueryFieldPolicy(serviceModels.JSONB{"filterable_fields": []interface{}{"missing"}}, table); err == nil {
		t.Fatal("unknown filterable field must be rejected")
	}
}

func TestDependencyHashIgnoresExtentAndScanTimes(t *testing.T) {
	t.Parallel()

	srid := 4326
	first := &serviceModels.QueryServiceDependencySnapshot{
		Source: &serviceModels.QueryServiceSourceRef{ItemID: 1, ItemFingerprint: "fp"},
		Table:  &datatype.TableInfo{Fields: []datatype.FieldInfo{{Name: "shape", Type: datatype.FieldTypeGeometry}}},
		Spatial: &datatype.SpatialInfo{
			GeometryColumns:       []datatype.GeometryColumnInfo{{Name: "shape", SRID: &srid}},
			PrimaryGeometryColumn: "shape",
			Extent:                boundingBoxPtr(0, 0, 1, 1),
		},
	}
	second := &serviceModels.QueryServiceDependencySnapshot{
		Source:  &serviceModels.QueryServiceSourceRef{ItemID: 1, ItemFingerprint: "fp"},
		Table:   first.Table.Clone(),
		Spatial: first.Spatial.Clone(),
	}
	second.Spatial.Extent = boundingBoxPtr(10, 10, 20, 20)

	if queryServiceDependencyHash(first) != queryServiceDependencyHash(second) {
		t.Fatal("extent change must not change dependency hash")
	}
	second.Spatial.GeometryColumns[0].Name = "new_shape"
	if queryServiceDependencyHash(first) == queryServiceDependencyHash(second) {
		t.Fatal("geometry contract change must change dependency hash")
	}
}

func TestDependencyHashIncludesFederatedObjectTableMapping(t *testing.T) {
	t.Parallel()

	first := buildSQLDependencySnapshot("SELECT * FROM lake.sales", nil, time.Now())
	first.FederatedObjectTables = map[string]map[string]string{
		"lake": {"sales": "bucket/sales-v1.parquet"},
	}
	second := buildSQLDependencySnapshot("SELECT * FROM lake.sales", nil, time.Now())
	second.FederatedObjectTables = map[string]map[string]string{
		"lake": {"sales": "bucket/sales-v2.parquet"},
	}
	if queryServiceDependencyHash(first) == queryServiceDependencyHash(second) {
		t.Fatal("federated object table mapping change must change dependency hash")
	}
}

func TestDependencyHashIncludesFederatedSourceEngineIDs(t *testing.T) {
	t.Parallel()

	first := buildSQLDependencySnapshot("SELECT * FROM source.sales", nil, time.Now())
	first.FederatedSourceEngineIDs = []uint{9}
	second := buildSQLDependencySnapshot("SELECT * FROM source.sales", nil, time.Now())
	second.FederatedSourceEngineIDs = []uint{10}
	if queryServiceDependencyHash(first) == queryServiceDependencyHash(second) {
		t.Fatal("federated source engine change must change dependency hash")
	}
}

func TestTableResourceRefFromRequestDerivesExecutionSnapshot(t *testing.T) {
	t.Parallel()

	engineID := uint(9)
	ref, err := tableResourceRefFromRequest(&serviceModels.CreateQueryServiceRequest{
		ConfigType: "table",
		EngineID:   &engineID,
		DataConfig: map[string]interface{}{
			"locator": "addp://engine/9/path/public/sales?type=table&item_id=33",
		},
	})
	if err != nil {
		t.Fatalf("tableResourceRefFromRequest() error = %v", err)
	}

	if ref.EngineID != 9 || ref.SchemaName != "public" || ref.TableName != "sales" || ref.ItemID != 33 {
		t.Fatalf("table ref = %+v", ref)
	}
}

func TestTableResourceRefFromRequestRejectsLegacyTableIdentity(t *testing.T) {
	t.Parallel()

	_, err := tableResourceRefFromRequest(&serviceModels.CreateQueryServiceRequest{
		ConfigType: "table",
		SchemaName: "public",
		TableName:  "sales",
	})
	if err == nil {
		t.Fatal("tableResourceRefFromRequest() error = nil, want missing locator error")
	}
}

func TestQueryServiceUserDataConfigRejectsManagedSnapshotFields(t *testing.T) {
	t.Parallel()

	_, err := queryServiceUserDataConfig(map[string]interface{}{
		"geometry": map[string]interface{}{"column": "shape"},
	}, "table")
	if err == nil {
		t.Fatal("queryServiceUserDataConfig() error = nil, want managed field rejection")
	}
}

func TestMatchesFederatedObjectTable(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		reference string
		name      string
		fullName  string
		want      bool
	}{
		{reference: "sales", name: "sales", want: true},
		{reference: "sales_2026", name: "sales 2026", want: true},
		{reference: "public.sales", name: "sales", fullName: "public.sales", want: true},
		{reference: "public.sales", name: "sales", fullName: "bucket/public.sales", want: true},
		{reference: "customers", name: "sales", fullName: "public.sales", want: false},
	} {
		if got := matchesFederatedObjectTable(test.reference, test.name, test.fullName); got != test.want {
			t.Fatalf("matchesFederatedObjectTable(%q, %q, %q) = %t, want %t", test.reference, test.name, test.fullName, got, test.want)
		}
	}
}

func boundingBoxPtr(minX, minY, maxX, maxY float64) *datatype.BoundingBox {
	bbox := datatype.NewBoundingBox(minX, minY, maxX, maxY)
	return &bbox
}

func TestLineagePublicationReplayUsesOwnerNamesAndTenant(t *testing.T) {
	db := openQueryServiceCreateTestDB(t)
	// Two pages prove replay does not stop at the first batch.
	for i := 1; i <= 101; i++ {
		if err := db.Exec(`INSERT INTO service.query_services (tenant_id,service_name,title,config_type,data_config,protocols,created_by,status,updated_at) VALUES (7,?,?,'table',?,X'7B7D',1,?,?)`, fmt.Sprintf("svc%d", i), fmt.Sprintf("指标服务%d", i), []byte(`{"source_snapshot":{"dependency_hash":"current","source":{"item_id":33}}}`), map[bool]string{true: "active", false: "inactive"}[i%2 == 1], time.Now().UTC()).Error; err != nil {
			t.Fatal(err)
		}
	}
	var received []commonClient.MetaLineageServicePublication
	var lost atomic.Bool
	fail := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req commonClient.MetaLineageServicePublication
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		received = append(received, req)
		if req.ServiceID == 101 {
			lost.Store(true)
		}
		if fail && req.ServiceID == 1 {
			http.Error(w, "unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	provider := &recordingQueryServiceTokenProvider{}
	svc := NewQueryServiceService(repository.NewQueryServiceRepository(db), nil, commonClient.NewMetaClient(server.URL, provider), "")
	if err := db.AutoMigrate(&serviceModels.MaintenanceProgress{}); err != nil {
		t.Fatal(err)
	}
	job := periodicForTest(db, lineageJob)
	job.lineage = svc
	job.cron = "* * * * *"
	now := time.Now().UTC().Truncate(time.Minute)
	if err := job.resume(t.Context(), db, now); err == nil {
		t.Fatal("expected delivery failure")
	}
	if len(received) != 101 {
		t.Fatalf("replayed %d services", len(received))
	}
	fail = false
	received = nil
	peer := job
	if err := peer.resume(t.Context(), db, now.Add(30*time.Second)); err != nil || len(received) != 0 {
		t.Fatalf("peer duplicate: %d %v", len(received), err)
	}
	if err := peer.resume(t.Context(), db, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(received) != 101 || provider.tenantID.Load() != 7 {
		t.Fatalf("replay count %d tenant %d", len(received), provider.tenantID.Load())
	}
	for _, req := range received {
		if req.ServiceName != fmt.Sprintf("指标服务%d", req.ServiceID) || req.ServiceUpdatedAt.IsZero() || req.PublishedRevision != "current" {
			t.Fatalf("owner fact = %+v", req)
		}
		want := 0
		if req.ServiceID%2 == 1 {
			want = 1
		}
		if len(req.Dependencies) != want {
			t.Fatalf("status dependencies = %+v", req)
		}
	}

	// Lose eligibility after publishing the final item but before its page checkpoint.
	received = nil
	lost.Store(false)
	job.registered = func() bool { return !lost.Load() }
	later := now.Add(2 * time.Minute)
	if err := job.resume(t.Context(), db, later); err != nil || len(received) != 101 {
		t.Fatalf("interrupted replay: %d %v", len(received), err)
	}
	received = nil
	if err := peer.resume(t.Context(), db, later); err != nil || len(received) != 1 || received[0].ServiceID != 101 {
		t.Fatalf("peer replayed wrong page: %d %v", len(received), err)
	}
}
