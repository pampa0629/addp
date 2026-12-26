package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestServiceQueryResourceGrantClientUsesMembershipAndContract(t *testing.T) {
	expiresAt := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	request, err := NewServiceQueryResourceGrantRequest("53", 42, 91, "sha256:contract", &expiresAt)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/service/runtime/resource-grants/query/73" || r.Header.Get("Authorization") != "Bearer asset-tenant-7" || r.Header.Get("X-Tenant-ID") != "" {
			t.Fatalf("request=%s authorization=%q tenant_header=%q", r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Tenant-ID"))
		}
		var body ServiceQueryAssetResourceGrantRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.ResourceID != "53" || body.SubjectID != "42" || body.SubjectPrincipalID != "91" || body.ContractFingerprint != "sha256:contract" || body.Permission != ServiceQueryGrantPermission {
			t.Fatalf("body=%#v", body)
		}
		status := ServiceQueryGrantStatusActive
		if r.Method == http.MethodDelete {
			status = ServiceQueryGrantStatusRevoked
		}
		_ = json.NewEncoder(w).Encode(ServiceQueryAssetResourceGrantResponse{ID: "grant-1", SourceIdentity: "73", Status: status, ContractFingerprint: body.ContractFingerprint})
	}))
	defer server.Close()

	client := NewServiceQueryResourceGrantClient(server.URL, staticServiceGrantTokenSource("asset-tenant-7"), server.Client()).WithTenantID(7)
	if _, err := client.FulfillAssetGrant(context.Background(), 73, request); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RevokeAssetGrant(context.Background(), 73, request); err != nil {
		t.Fatal(err)
	}
}

type staticServiceGrantTokenSource string

func (source staticServiceGrantTokenSource) Token(_ context.Context, _ uint) (string, error) {
	return string(source), nil
}
