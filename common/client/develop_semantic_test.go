package client

import (
	"encoding/json"
	"github.com/addp/common/inference"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReadSemanticExecutionChecksOwnerAndTenant(t *testing.T) {
	id := uuid.NewString()
	binding := inference.SemanticExecution{DispatchSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", TenantID: 7, ExecutionID: id, AuthorizationID: 3, Attempt: 1, EngineID: 5, ConnectionVersion: 2,
		Profile: inference.ResolveProfileResponse{SchemaVersion: inference.SchemaVersion, ModelProfileID: "roof", ProfileVersion: 1, DeploymentID: "cpu"}}
	path := "semantic-executions/"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/develop/runtime/"+path+id || r.Header.Get("Authorization") != "Bearer tenant-token" {
			t.Error("unexpected request")
		}
		_ = json.NewEncoder(w).Encode(binding)
	}))
	defer server.Close()
	c := newDevelopCatalogTestClient(server)
	got, err := c.ReadSemanticExecution(t.Context(), 7, id)
	if err != nil || got != binding {
		t.Fatal(got, err)
	}
	binding.PromptTarget = "car"
	if _, err := c.ReadSemanticExecution(t.Context(), 7, id); err == nil {
		t.Fatal("batch binding visible through semantic route")
	}
	path = "prompt-executions/"
	if got, err := c.ReadPromptExecution(t.Context(), 7, id); err != nil || got != binding {
		t.Fatal(got, err)
	}
	binding.PromptTarget = inference.PromptBuildingInstances
	if got, err := c.ReadPromptExecution(t.Context(), 7, id); err != nil || got != binding {
		t.Fatal(got, err)
	}
	binding.Instance = true
	if _, err := c.ReadPromptExecution(t.Context(), 7, id); err == nil {
		t.Fatal("prompt cannot claim the CPU instance operation")
	}
	binding.Instance = false
	for _, target := range []string{"", "car and road", "tree_instances"} {
		binding.PromptTarget = target
		if _, err := c.ReadPromptExecution(t.Context(), 7, id); err == nil {
			t.Fatal("invalid batch binding")
		}
	}
	binding.PromptTarget = ""
	path = "semantic-executions/"
	binding.TenantID = 8
	if _, err := c.ReadSemanticExecution(t.Context(), 7, id); err == nil {
		t.Fatal("accepted different tenant")
	}
	binding.TenantID = 7
	binding.ExecutionID = uuid.NewString()
	if _, err := c.ReadSemanticExecution(t.Context(), 7, id); err == nil {
		t.Fatal("accepted different execution")
	}
	if _, err := c.ReadSemanticExecution(t.Context(), 7, "invalid"); err == nil {
		t.Fatal("accepted invalid execution")
	}
}
