package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/modulelifecycle"
	"github.com/google/uuid"
)

func TestStandardMappingCandidateRoutesKeepReadAndUpdatePermissionsIndependent(t *testing.T) {
	system := authtest.NewTenantUserAuthContextServer(t, "7", map[string][]string{
		"Bearer read":   {"catalog.entry.read"},
		"Bearer update": {"catalog.entry.update"},
	})
	defer system.Close()
	router := SetupRouter(system.URL, modulelifecycle.NewStandalone("catalog"), nil, nil, nil, nil, nil, nil)

	for _, fixture := range []struct {
		name   string
		token  string
		path   string
		method string
		want   int
	}{
		{name: "create with read only", token: "read", path: "/api/v1/catalog/standard-mappings", method: http.MethodPost, want: http.StatusForbidden},
		{name: "create with update reaches validation", token: "update", path: "/api/v1/catalog/standard-mappings", method: http.MethodPost, want: http.StatusBadRequest},
		{name: "read with update only", token: "update", path: "/api/v1/catalog/standard-mappings/" + uuid.NewString(), method: http.MethodGet, want: http.StatusForbidden},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			req := httptest.NewRequest(fixture.method, fixture.path, strings.NewReader(`{}`))
			req.Header.Set("Authorization", "Bearer "+fixture.token)
			req.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != fixture.want {
				t.Fatalf("status=%d want=%d body=%s", response.Code, fixture.want, response.Body.String())
			}
		})
	}
}
