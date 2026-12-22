package client

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/models"
)

func TestDevelopAdmissionDecisionOnly(t *testing.T) {
	for _, mode := range []string{"grant", "unknown-forbidden", "denied", "unavailable", "rate-limit", "redirect", "invalidated", "wrong-engine", "expired", "connection", "too-long"} {
		t.Run(mode, func(t *testing.T) {
			tokens := &tableCheckTokens{}
			calls := 0
			req := ExecutionEngineAccessRequest{EngineID: "12", ExecutionID: developQueryReadFixture(t).ExecutionID, RequiredEffects: []string{"read"}, DevelopAdmission: &DevelopQueryAdmission{}}
			server := authtest.NewExecutionServiceServer(t, "7", "addp-develop", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var input ExecutionEngineAccessRequest
				if r.Method != "POST" || r.URL.Path != "/api/v1/system/execution-authorizations/8/engine-accesses" || json.NewDecoder(r.Body).Decode(&input) != nil || input.DevelopAdmission == nil || input.DevelopAdmission.Attempt != 0 {
					t.Error("wrong admission request")
				}
				now := time.Now().UTC()
				result := ExecutionEngineAccess{AuthorizationID: "8", ExecutionID: req.ExecutionID, EngineID: "12", Audience: "develop", Effects: req.RequiredEffects, ExpiresAt: now.Add(time.Minute), DevelopAdmission: &DevelopQueryReadObservation{ObservedAt: now, ExpiresAt: now.Add(30 * time.Second)}}
				switch mode {
				case "denied":
					w.WriteHeader(403)
					_, _ = w.Write([]byte(`{"error_code":"permission_denied"}`))
					return
				case "unknown-forbidden":
					w.WriteHeader(403)
					return
				case "rate-limit":
					w.WriteHeader(429)
					return
				case "unavailable":
					w.WriteHeader(503)
					return
				case "redirect":
					w.Header().Set("Location", "/unexpected")
					w.WriteHeader(307)
					return
				case "invalidated":
					w.WriteHeader(401)
					return
				case "wrong-engine":
					result.EngineID = "13"
				case "expired":
					result.DevelopAdmission.ExpiresAt = now
				case "connection":
					result.Engine = &models.Engine{ID: 12}
				case "too-long":
					result.DevelopAdmission.ExpiresAt = now.Add(31 * time.Second)
				}
				if err := json.NewEncoder(w).Encode(result); err != nil {
					t.Error(err)
				}
			}), "addp_at_table_check")
			defer server.Close()
			deadline, err := NewSystemServiceClient(server.URL, tokens, server.Client()).WithTenantID(7).CheckDevelopQueryAdmission(t.Context(), "8", req)
			if calls != 1 || (deadline != nil) != (mode == "grant") || (err == nil) != (mode == "grant") || errors.Is(err, ErrDevelopQueryDenied) != (mode == "denied") || tokens.invalidated != (mode == "invalidated") {
				t.Fatalf("calls %d, err %v", calls, err)
			}
		})
	}
}
