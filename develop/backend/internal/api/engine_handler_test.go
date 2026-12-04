package api

import (
	"context"
	"encoding/json"
	"github.com/addp/common/authorization"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dbbridge"
	commonModels "github.com/addp/common/models"
	"github.com/gin-gonic/gin"
)

type staticDevelopServiceTokens string

func (t staticDevelopServiceTokens) Token(context.Context, uint) (string, error) {
	return string(t), nil
}

func (t staticDevelopServiceTokens) PlatformToken(context.Context) (string, error) {
	return string(t), nil
}

func TestListEnginesReturnsOnlySystemQueryEngines(t *testing.T) {
	capabilitiesJSON, err := dbbridge.GenerateCapabilities("postgresql")
	if err != nil {
		t.Fatalf("GenerateCapabilities(postgresql): %v", err)
	}
	capabilities := commonModels.JSONString(capabilitiesJSON)

	systemServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/system/engine-access/metadata-checks/develop-navigation" {
			if r.Header.Get("Authorization") != "Bearer addp_at_user" {
				t.Error("original user replaced")
			}
			var q authorization.SourceNavigationCheckRequest
			json.NewDecoder(r.Body).Decode(&q)
			result := authorization.SourceMetadataCheck{ObservedAt: time.Now()}
			for _, target := range q.Targets {
				result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: true})
			}
			json.NewEncoder(w).Encode(result)
			return
		}
		if r.URL.Path != "/api/v1/system/runtime/engine-descriptors" {
			t.Fatalf("unexpected system path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer addp_at_service" {
			t.Fatalf("Authorization = %q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []commonModels.EngineRuntimeDescriptor{
				{
					ID: 12, Name: "pg-main", EngineType: "postgresql",
					LifecycleState: commonModels.EngineLifecycleActive, ConnectionStatus: commonModels.EngineConnectionOnline,
					Capabilities: &capabilities,
				},
				{
					ID: 21, Name: "SuperMap SDX+ for PostgreSQL", EngineType: "postgresql",
					LifecycleState: commonModels.EngineLifecycleActive, ConnectionStatus: commonModels.EngineConnectionOffline,
					Capabilities: &capabilities,
				},
			},
			"total": 2, "page": 1, "page_size": 100,
		})
	}))
	defer systemServer.Close()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := NewEngineHandler(commonClient.NewSystemServiceClient(
		systemServer.URL, staticDevelopServiceTokens("addp_at_service"), nil,
	), nil)
	router.GET("/engines", func(c *gin.Context) {
		setTenantAuthContextForTest(c, 7, 1)
		handler.ListEngines(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/engines", nil)
	req.Header.Set("Authorization", "Bearer addp_at_user")
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
	var engines []commonModels.EngineRuntimeDescriptor
	if err := json.Unmarshal(resp.Body.Bytes(), &engines); err != nil {
		t.Fatalf("decode engines: %v; body=%s", err, resp.Body.String())
	}
	if len(engines) != 2 {
		t.Fatalf("engines len = %d, want 2; body=%s", len(engines), resp.Body.String())
	}
	if engines[0].ID != 12 || engines[1].ID != 21 || engines[1].ConnectionStatus != commonModels.EngineConnectionOffline {
		t.Fatalf("ListEngines must retain the registered offline option without appending pseudo engines: %#v", engines)
	}
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal(resp.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if _, exists := raw[0]["connection_info"]; exists {
		t.Fatalf("Develop engine descriptor leaked connection_info: %s", resp.Body.String())
	}
}
