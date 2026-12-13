package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/orchestrator/internal/api"
)

func TestRuntimeStopClosesHTTPAdmissionBeforeListenerShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	authServer := authtest.NewTenantServiceAuthContextServer(t, "7", nil)
	defer authServer.Close()
	router := api.SetupRouter(nil, nil, nil, authServer.URL, nil, nil, nil, nil, newRuntimeLifecycle(ctx))
	check := func(method, path string, want int, code string) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != want || !strings.Contains(w.Body.String(), code) {
			t.Fatalf("%s %s: status=%d body=%s", method, path, w.Code, w.Body.String())
		}
	}
	check(http.MethodGet, "/health/ready", http.StatusOK, "local_dependencies")
	cancel()
	check(http.MethodGet, "/health/live", http.StatusOK, "live")
	check(http.MethodGet, "/health/ready", http.StatusServiceUnavailable, "module_stopping")
	check(http.MethodPost, "/api/v1/orchestrator/orchestrations/1/execute", http.StatusServiceUnavailable, "module_not_ready")
	check(http.MethodPost, "/api/v1/orchestrator/task-provider/tasks/orchestration/1/execute", http.StatusServiceUnavailable, "module_not_ready")
}
