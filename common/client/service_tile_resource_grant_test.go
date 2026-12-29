package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestServiceTileResourceGrantClientUsesMembershipAndContract(t *testing.T) {
	expiresAt := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	request, err := NewServiceTileResourceGrantRequest("53", 42, 91, "sha256:tile", &expiresAt)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/service/runtime/resource-grants/tile/73" || r.Header.Get("Authorization") != "Bearer asset-tenant-7" || r.Header.Get("X-Tenant-ID") != "" {
			t.Fatalf("request=%s authorization=%q tenant_header=%q", r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Tenant-ID"))
		}
		var body ServiceTileAssetResourceGrantRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.ResourceID != "53" || body.SubjectID != "42" || body.SubjectPrincipalID != "91" || body.ContractFingerprint != "sha256:tile" || body.Permission != ServiceTileGrantPermission {
			t.Fatalf("body=%#v", body)
		}
		status := ServiceTileGrantStatusActive
		if r.Method == http.MethodDelete {
			status = ServiceTileGrantStatusRevoked
		}
		_ = json.NewEncoder(w).Encode(ServiceTileAssetResourceGrantResponse{ID: "grant-1", SourceIdentity: "73", Status: status, ContractFingerprint: body.ContractFingerprint})
	}))
	defer server.Close()

	client := NewServiceTileResourceGrantClient(server.URL, staticServiceGrantTokenSource("asset-tenant-7"), server.Client()).WithTenantID(7)
	if _, err := client.FulfillAssetGrant(context.Background(), 73, request); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RevokeAssetGrant(context.Background(), 73, request); err != nil {
		t.Fatal(err)
	}
}
