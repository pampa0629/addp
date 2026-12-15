package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/inference"
	commonauth "github.com/addp/common/middleware/auth"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type semanticReaderTest struct{ calls int }

func (r *semanticReaderTest) Read(ctx context.Context, tenant uint, id string) (inference.SemanticExecution, error) {
	r.calls++
	return inference.SemanticExecution{TenantID: tenant, ExecutionID: id}, nil
}
func TestSemanticOwnerRoute(t *testing.T) {
	auth := authtest.NewTenantServiceAuthContextServer(t, "7", map[string]authtest.TenantServiceIdentity{
		"Bearer inference": {ClientID: "addp-inference", Permissions: []string{"develop.semantic_execution.read"}},
		"Bearer other":     {ClientID: "addp-ai-workflow", Permissions: []string{"develop.semantic_execution.read"}},
		"Bearer generic":   {ClientID: "addp-inference", Permissions: []string{"develop.task.read"}},
	})
	defer auth.Close()
	router := gin.New()
	api := router.Group("/api/v1/develop")
	api.Use(commonauth.MustNewMiddleware(commonauth.MiddlewareConfig{SystemURL: auth.URL}), commonauth.MustNewContextGuard("tenant"))
	reader := &semanticReaderTest{}
	registerSemanticExecutionRoutes(api, reader)
	path := "/api/v1/develop/runtime/semantic-executions/" + uuid.NewString()
	for _, tc := range []struct {
		token, path string
		code        int
	}{
		{"generic", path, 403}, {"other", path, 403}, {"inference", path + "?tenant_id=8", 400}, {"inference", path, 200},
	} {
		w := performDevelopCatalogRequest(router, http.MethodGet, tc.path, tc.token, "")
		if w.Code != tc.code || tc.code == 200 && !strings.Contains(w.Body.String(), `"tenant_id":"7"`) {
			t.Fatalf("%s %d %s", tc.token, w.Code, w.Body.String())
		}
	}
	if reader.calls != 1 {
		t.Fatal(reader.calls)
	}
}
