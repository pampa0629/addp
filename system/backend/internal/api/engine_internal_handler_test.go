package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRegisterUnhealthyWorkflowRuntimeCreatesIdentityAndObservesOffline(t *testing.T) {
	db := newRuntimeRegistrationTestDB(t)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"unhealthy","service":"test-workflow","version":"1","dependencies":{"pdal":{"available":false,"required":true}}}`))
	}))
	defer runtime.Close()
	repo := repository.NewEngineRepository(db)
	handler := NewEngineHandler(service.NewEngineService(repo, nil, nil))
	router := gin.New()
	router.POST("/runtime/engines", handler.RegisterRuntimeEngine)
	payload, err := json.Marshal(map[string]interface{}{
		"engine_type": "unready_workflow", "name": "Unready Workflow", "is_builtin": true,
		"connection_info": systemTestWorkflowConnectionInfo(t, runtime.URL),
		"capabilities": map[string]interface{}{"schema_version": "engine.capabilities/v1",
			"engine_type": "unready_workflow", "engine_family": "workflow",
			"compute": map[string]interface{}{"workflow": map[string]interface{}{
				"supported": true, "runtime_api": "addp.workflow/v1", "dynamic_operators": true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/runtime/engines", bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("unhealthy registration rejected: %d %s", response.Code, response.Body.String())
	}
	var stored models.Engine
	if err := db.Where("engine_type = ?", "unready_workflow").First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.ID == 0 || stored.LifecycleState != models.EngineLifecycleActive {
		t.Fatalf("identity not retained: %+v", stored)
	}
	// The fixture cleanup waits for the asynchronous observation and asserts offline.
}

func newRuntimeRegistrationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sqlite connection pool: %v", err)
	}
	// Registration starts an asynchronous observation. SQLite shared-cache table
	// locks must not make its writes race with assertions on another connection.
	sqlDB.SetMaxOpenConns(1)
	observationDone := make(chan error, 1)
	if err := db.Callback().Update().After("gorm:commit_or_rollback_transaction").Register("test:runtime_observation_done", func(tx *gorm.DB) {
		values, ok := tx.Statement.Dest.(map[string]interface{})
		if tx.Statement.Table != "engines" || !ok || values["last_check_at"] == nil {
			return
		}
		err := tx.Error
		if err == nil && (tx.RowsAffected != 1 || values["connection_status"] != models.EngineConnectionOffline) {
			err = fmt.Errorf("observation rows=%d status=%v, want one offline runtime", tx.RowsAffected, values["connection_status"])
		}
		observationDone <- err
	}); err != nil {
		_ = sqlDB.Close()
		t.Fatalf("observe connection check: %v", err)
	}
	t.Cleanup(func() {
		// These fixtures fail the connection check deliberately. Its offline
		// observation is the last database operation before the worker returns.
		select {
		case err := <-observationDone:
			if err != nil {
				t.Errorf("background connection observation: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("background connection observation did not finish")
		}
		if err := sqlDB.Close(); err != nil {
			t.Errorf("close sqlite: %v", err)
		}
	})
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatalf("auto migrate engine: %v", err)
	}
	return db
}

func newOfflineRuntimeTestServer(t *testing.T) (string, int) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	address := server.Listener.Addr().String()
	_, portText, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	return address, port
}

func TestRegisterRuntimeEngineCreatesNewIDForDifferentPhysicalEndpoint(t *testing.T) {
	address, port := newOfflineRuntimeTestServer(t)
	db := newRuntimeRegistrationTestDB(t)

	repo := repository.NewEngineRepository(db)
	engine := &models.Engine{
		Name:           "GeoPython Runtime",
		EngineType:     "geopython_workflow",
		EngineOrigin:   "extension",
		IsBuiltin:      true,
		LifecycleState: models.EngineLifecycleActive,
		ConnectionInfo: models.ConnectionInfo{
			"protocol": "http",
			"host":     "runtime.internal",
			"port":     8080,
		},
	}
	if err := repo.Create(engine); err != nil {
		t.Fatalf("create engine: %v", err)
	}

	router := gin.New()
	handler := NewEngineHandler(service.NewEngineService(repo, nil, nil))
	router.Use(func(c *gin.Context) {
		if err := sharedauth.SetAuthContextForGin(c, testIAMServiceActorContext("platform", "addp-geopython")); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	router.POST("/api/v1/system/runtime/engines", handler.RegisterRuntimeEngine)
	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/system/runtime/engines",
		bytes.NewBufferString(fmt.Sprintf(`{"engine_type":"geopython_workflow","name":"GeoPython Runtime","connection_info":{"protocol":"http","port":%d},"capabilities":{"schema_version":"engine.capabilities/v1","engine_type":"geopython_workflow","engine_family":"workflow","compute":{"workflow":{"supported":true,"runtime_api":"addp.workflow/v1","dynamic_operators":true}}},"is_builtin":true}`, port)),
	)
	request.RemoteAddr = address
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("register status = %d body=%s, want 202", response.Code, response.Body.String())
	}
	stored, err := repo.GetByID(engine.ID)
	if err != nil {
		t.Fatalf("get stored engine: %v", err)
	}
	if stored.ConnectionInfo["host"] != "runtime.internal" {
		t.Fatalf("stored host = %#v, want unchanged runtime.internal", stored.ConnectionInfo["host"])
	}
	var count int64
	if err := db.Model(&models.Engine{}).Count(&count).Error; err != nil {
		t.Fatalf("count engines: %v", err)
	}
	if count != 2 {
		t.Fatalf("engine count = %d, want 2 permanent instances", count)
	}
}

func TestRegisterRuntimeEngineKeepsSubmittedCapabilitiesForBuiltinCustomRuntime(t *testing.T) {
	address, port := newOfflineRuntimeTestServer(t)
	db := newRuntimeRegistrationTestDB(t)

	repo := repository.NewEngineRepository(db)
	router := gin.New()
	handler := NewEngineHandler(service.NewEngineService(repo, nil, nil))
	router.POST("/api/v1/system/runtime/engines", handler.RegisterRuntimeEngine)
	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/system/runtime/engines",
		bytes.NewBufferString(fmt.Sprintf(`{
			"engine_type":"tenant_workflow_runtime",
			"name":"Tenant Workflow Runtime",
			"connection_info":{"protocol":"http","port":%d},
			"capabilities":{
				"schema_version":"engine.capabilities/v1",
				"engine_type":"tenant_workflow_runtime",
				"engine_family":"workflow",
				"compute":{"workflow":{"supported":true,"runtime_api":"addp.workflow/v1","dynamic_operators":true}}
			},
			"is_builtin":true
		}`, port)),
	)
	request.RemoteAddr = address
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("register status = %d body=%s, want 202", response.Code, response.Body.String())
	}

	var stored models.Engine
	err := db.Where("engine_type = ?", "tenant_workflow_runtime").First(&stored).Error
	if err != nil {
		t.Fatalf("get registered runtime: %v", err)
	}
	if stored.Capabilities == nil || !bytes.Contains([]byte(*stored.Capabilities), []byte(`"runtime_api":"addp.workflow/v1"`)) {
		t.Fatalf("stored capabilities = %v, want submitted workflow declaration", stored.Capabilities)
	}
}

func TestBuiltinModel3DRegistrationRecordsAuthenticatedOwner(t *testing.T) {
	testBuiltinWorkflowRegistration(t, "model3d_workflow", "addp-model3d")
}

func TestBuiltinSparkRegistrationRecordsAuthenticatedOwner(t *testing.T) {
	testBuiltinWorkflowRegistration(t, "spark_workflow", "addp-spark")
}

func TestBuiltinAIWorkflowRegistrationRecordsAuthenticatedOwner(t *testing.T) {
	testBuiltinWorkflowRegistration(t, "ai_workflow", "addp-ai-workflow")
}

func testBuiltinWorkflowRegistration(t *testing.T, engineType, owner string) {
	t.Helper()
	address, port := newOfflineRuntimeTestServer(t)
	db := newRuntimeRegistrationTestDB(t)
	repo := repository.NewEngineRepository(db)
	handler := NewEngineHandler(service.NewEngineService(repo, nil, nil))
	register := func(clientID, kind string, builtin bool) int {
		t.Helper()
		router := gin.New()
		router.Use(func(c *gin.Context) {
			if err := sharedauth.SetAuthContextForGin(c, testIAMServiceActorContext("platform", clientID)); err != nil {
				t.Fatal(err)
			}
			c.Next()
		})
		router.POST("/runtime/engines", handler.RegisterRuntimeEngine)
		payload := fmt.Sprintf(`{"engine_type":"%s","name":"Workflow Runtime","connection_info":{"protocol":"http","port":%d},"capabilities":{"schema_version":"engine.capabilities/v1","engine_type":"%s","engine_family":"workflow","compute":{"workflow":{"supported":true,"runtime_api":"addp.workflow/v1","dynamic_operators":true}}},"is_builtin":%t}`, kind, port, kind, builtin)
		req := httptest.NewRequest(http.MethodPost, "/runtime/engines", bytes.NewBufferString(payload))
		req.RemoteAddr = address
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	for _, tc := range []struct {
		kind    string
		builtin bool
	}{
		{"custom_workflow", true}, {"spark_workflow", true}, {"ai_workflow", false}, {" AI_WORKFLOW ", true},
	} {
		if got := register("addp-ai-workflow", tc.kind, tc.builtin); got != http.StatusForbidden {
			t.Fatalf("AI registration %v returned HTTP %d", tc, got)
		}
	}
	if got := register("addp-meta", engineType, true); got != 403 {
		t.Fatalf("foreign registrar HTTP %d", got)
	}
	if got := register(owner, engineType, true); got != 202 {
		t.Fatalf("Owner registration HTTP %d", got)
	}
	var engine models.Engine
	if err := db.Where("engine_type=?", engineType).First(&engine).Error; err != nil || engine.RuntimeRegistrar != owner {
		t.Fatalf("registrar=%q err=%v", engine.RuntimeRegistrar, err)
	}
	if err := db.Model(&engine).UpdateColumn("runtime_registrar", nil).Error; err != nil {
		t.Fatal(err)
	}
	if got := register("addp-meta", engineType, true); got != 403 {
		t.Fatalf("legacy registration by foreign client HTTP %d", got)
	}
	if got := register("addp-meta", engineType, false); got != http.StatusForbidden {
		t.Fatalf("downgrade of legacy builtin HTTP %d", got)
	}
	if got := register(owner, engineType, true); got != 202 {
		t.Fatalf("legacy registration by owner HTTP %d", got)
	}
	stored, err := repo.GetByID(engine.ID)
	if err != nil || stored.RuntimeRegistrar != owner || stored.Version <= engine.Version {
		t.Fatalf("renewing legacy registration: %v", err)
	}
}

func TestRegisterRuntimeEnginePreservesStableAdvertisedHost(t *testing.T) {
	db := newRuntimeRegistrationTestDB(t)

	repo := repository.NewEngineRepository(db)
	router := gin.New()
	handler := NewEngineHandler(service.NewEngineService(repo, nil, nil))
	router.POST("/api/v1/system/runtime/engines", handler.RegisterRuntimeEngine)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/system/runtime/engines", bytes.NewBufferString(`{
		"engine_type":"custom_runtime",
		"name":"Stable Runtime",
		"connection_info":{"protocol":"http","host":"stable-runtime","port":18080},
		"capabilities":{"schema_version":"engine.capabilities/v1","engine_type":"custom_runtime","engine_family":"custom"},
		"is_builtin":true
	}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("register status = %d body=%s, want 202", response.Code, response.Body.String())
	}
	var stored models.Engine
	err := db.Where("engine_type = ?", "custom_runtime").First(&stored).Error
	if err != nil {
		t.Fatal(err)
	}
	if stored.ConnectionInfo["host"] != "stable-runtime" {
		t.Fatalf("stored host = %#v, want stable-runtime", stored.ConnectionInfo["host"])
	}
}

func TestRegisterRuntimeEngineReadDuringConnectionObservation(t *testing.T) {
	db := newRuntimeRegistrationTestDB(t)
	writeHeld := make(chan struct{})
	releaseWrite := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseWrite) }) }
	t.Cleanup(release)
	if err := db.Callback().Update().After("gorm:update").Before("gorm:commit_or_rollback_transaction").Register("test:hold_runtime_observation", func(tx *gorm.DB) {
		values, ok := tx.Statement.Dest.(map[string]interface{})
		if tx.Statement.Table == "engines" && ok && values["last_check_at"] != nil && tx.Error == nil {
			close(writeHeld)
			<-releaseWrite
		}
	}); err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	router.POST("/api/v1/system/runtime/engines", NewEngineHandler(service.NewEngineService(repository.NewEngineRepository(db), nil, nil)).RegisterRuntimeEngine)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/system/runtime/engines", bytes.NewBufferString(`{
		"engine_type":"custom_runtime",
		"name":"Concurrent Runtime",
		"connection_info":{"protocol":"http","host":"stable-runtime","port":18080},
		"capabilities":{"schema_version":"engine.capabilities/v1","engine_type":"custom_runtime","engine_family":"custom"},
		"is_builtin":true
	}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("register status = %d body=%s, want 202", response.Code, response.Body.String())
	}
	select {
	case <-writeHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("connection observation did not reach the uncommitted write")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	readDone := make(chan error, 1)
	var stored models.Engine
	go func() {
		readDone <- db.WithContext(ctx).Where("engine_type = ?", "custom_runtime").First(&stored).Error
	}()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-readDone:
			release()
			if err != nil {
				t.Fatalf("read concurrent with connection observation: %v", err)
			}
			if stored.ConnectionStatus != models.EngineConnectionOffline || stored.LastCheckAt == nil {
				t.Fatalf("read did not observe the committed connection check: %#v", stored)
			}
			return
		case <-ticker.C:
			// Release only once the reader is contending for the held connection.
			// With the old pool it instead obtains a second connection and fails
			// with SQLITE_LOCKED while the observation owns the table write lock.
			if sqlDB.Stats().WaitCount > 0 {
				release()
			}
		case <-ctx.Done():
			release()
			t.Fatal("concurrent runtime read did not finish")
		}
	}
}

func TestRegisterNativeServingRequiresServiceRuntime(t *testing.T) {
	// Keep the unready endpoint alive until the database cleanup observes offline.
	address, _ := newOfflineRuntimeTestServer(t)
	db := newRuntimeRegistrationTestDB(t)
	handler := NewEngineHandler(service.NewEngineService(repository.NewEngineRepository(db), nil, nil))
	connectionInfo := systemTestWorkflowConnectionInfo(t, "http://"+address)
	for _, tc := range []struct {
		client  string
		builtin bool
		want    int
	}{
		{"addp-meta", true, 403}, {"addp-service", false, 403}, {"addp-service", true, 202},
	} {
		router := gin.New()
		router.Use(func(c *gin.Context) {
			if err := sharedauth.SetAuthContextForGin(c, testIAMServiceActorContext("platform", tc.client)); err != nil {
				t.Fatal(err)
			}
			c.Next()
		})
		router.POST("/runtime/engines", handler.RegisterRuntimeEngine)
		body, err := json.Marshal(map[string]any{"engine_type": "native_serving", "name": "Native Serving", "is_builtin": tc.builtin, "connection_info": connectionInfo})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/runtime/engines", bytes.NewReader(body)))
		if rec.Code != tc.want {
			t.Fatalf("registration %s builtin=%v: %d %s", tc.client, tc.builtin, rec.Code, rec.Body.String())
		}
	}
	var stored models.Engine
	if err := db.Where("engine_type = ?", "native_serving").First(&stored).Error; err != nil || stored.TenantID != nil || !stored.IsBuiltin || stored.RuntimeRegistrar != "addp-service" {
		t.Fatalf("stored native instance: %#v %v", stored, err)
	}
}
