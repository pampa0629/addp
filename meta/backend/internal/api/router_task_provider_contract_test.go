package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/common/modulelifecycle"
	metaauthorization "github.com/addp/meta/internal/authorization"
	"github.com/addp/meta/internal/config"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/service"
	"gorm.io/gorm"
)

func TestMetaTaskProviderRoutesRequireOrchestratorRuntimeIdentity(t *testing.T) {
	authServer := authtest.NewTenantServiceAuthContextServer(t, "7", map[string]authtest.TenantServiceIdentity{
		"Bearer orchestrator-read": {ClientID: "addp-orchestrator", Permissions: []string{metaauthorization.PermissionMetaTaskProviderRead}},
		"Bearer wrong-client":      {ClientID: "addp-manager", Permissions: []string{metaauthorization.PermissionMetaTaskProviderRead}},
		"Bearer human-task-read":   {ClientID: "addp-orchestrator", Permissions: []string{metaauthorization.PermissionMetaScanTaskRead}},
	})
	defer authServer.Close()

	db := metatest.OpenMetadataDB(t)
	engineService := service.NewEngineService(db, nil)
	scanService := service.NewScanService(db, engineService)
	cfg := &config.Config{}
	cfg.SystemServiceURL = authServer.URL
	router := SetupRouter(cfg, db, engineService, scanService, nil, nil, nil, modulelifecycle.NewStandalone("meta"), service.NewInspectService(nil))

	for _, test := range []struct {
		name, path, token string
		want              int
	}{
		{name: "orchestrator reaches provider handler", path: "/api/v1/meta/task-provider/tasks/unsupported/1", token: "orchestrator-read", want: http.StatusServiceUnavailable},
		{name: "wrong client rejected", path: "/api/v1/meta/task-provider/tasks/unsupported/1", token: "wrong-client", want: http.StatusForbidden},
		{name: "human task permission rejected", path: "/api/v1/meta/task-provider/tasks/unsupported/1", token: "human-task-read", want: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			request.Header.Set("Authorization", "Bearer "+test.token)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, test.want, response.Body.String())
			}
		})
	}

	legacy := httptest.NewRecorder()
	router.ServeHTTP(legacy, httptest.NewRequest(http.MethodGet, "/api/v1/meta/tasks/scan/1", nil))
	if legacy.Code != http.StatusNotFound {
		t.Fatalf("legacy mixed route status = %d, want %d", legacy.Code, http.StatusNotFound)
	}
}

func TestMetaProviderTaskPages(t *testing.T) {
	authServer := authtest.NewTenantServiceAuthContextServer(t, "7", map[string]authtest.TenantServiceIdentity{
		"Bearer orchestrator-read": {ClientID: "addp-orchestrator", Permissions: []string{metaauthorization.PermissionMetaTaskProviderRead}},
	})
	defer authServer.Close()
	db := metatest.OpenMetadataDB(t)
	metatest.CreateScanTaskTable(t, db)
	if err := db.Exec(`INSERT INTO meta.scan_tasks(id, tenant_id, engine_id, name, created_at) VALUES
 (1,7,1,'newest','2026-01-02'), (2,7,1,'a','2026-01-01'), (3,8,1,'other','2026-01-01'),
 (4,7,1,'b','2026-01-01'), (5,7,1,'c','2026-01-01')`).Error; err != nil {
		t.Fatal(err)
	}
	engine := service.NewEngineService(db, nil)
	cfg := &config.Config{}
	cfg.SystemServiceURL = authServer.URL
	router := SetupRouter(cfg, db, engine, service.NewScanService(db, engine), service.NewScanTaskService(db), nil, nil, modulelifecycle.NewStandalone("meta"), service.NewInspectService(nil))
	for i, ids := range [][]uint{{1, 5}, {4, 2}, {}} {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/meta/task-provider/tasks?task_type=scan&page=%d&page_size=2", i+1), nil)
		req.Header.Set("Authorization", "Bearer orchestrator-read")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		var page models.ListProviderScanTasksResponse
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != 200 || page.Total != 4 || page.Page != i+1 || page.PageSize != 2 || page.Items == nil || len(page.Items) != len(ids) {
			t.Fatalf("page=%d status=%d total=%d items=%d err=%v", i+1, w.Code, page.Total, len(page.Items), err)
		}
		for j, task := range page.Items {
			if task.ID != ids[j] || task.TenantID != 7 || task.TaskType != "scan" {
				t.Fatalf("page %d index %d unexpected task %d", i+1, j, task.ID)
			}
		}
	}
}

func TestProviderPageUsesCountSnapshot(t *testing.T) {
	reader, writer := databasetest.SQLiteSnapshotPair(t, "meta")
	metatest.CreateScanTaskTable(t, writer)
	const add = "INSERT INTO meta.scan_tasks(id,tenant_id,engine_id,name,created_at) VALUES (?,7,1,?,?)"
	if err := writer.Exec(add, 1, "original", "2026-01-01").Error; err != nil {
		t.Fatal(err)
	}
	inserted := false
	if err := reader.Callback().Query().After("gorm:query").Register("test:between_count_and_page", func(tx *gorm.DB) {
		if inserted || tx.Error != nil || !strings.Contains(strings.ToLower(tx.Statement.SQL.String()), "count(") {
			return
		}
		if err := writer.Exec(add, 2, "concurrent", "2026-01-02").Error; err != nil {
			t.Fatal(err)
		}
		inserted = true
	}); err != nil {
		t.Fatal(err)
	}
	tasks := service.NewScanTaskService(reader)
	for i, want := range []uint{1, 2} {
		rows, total, err := tasks.ListProviderTasks(t.Context(), 7, 1, 10)
		if err != nil || !inserted || total != int64(want) || len(rows) != int(want) || rows[0].ID != want {
			t.Fatalf("read %d: total=%d rows=%v concurrent=%t err=%v", i, total, rows, inserted, err)
		}
	}
}
