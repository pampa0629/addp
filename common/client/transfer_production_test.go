package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	plugin "github.com/addp/common/engine/plugin"
	"github.com/google/uuid"
)

func TestTransferProductionReceiptBoundedServiceClient(t *testing.T) {
	receipt := TransferProductionReceipt{TargetEngineVersion: 1, SchemaVersion: TransferProductionReceiptSchema, TenantID: 7, ExecutionID: uuid.NewString(), Attempt: 1, Target: plugin.TabularItemPath(2, "schema", "outdoor", "persons"), Preparation: plugin.TableTargetCreated, CommittedAt: time.Now().UTC()}
	encoded, _ := json.Marshal(receipt)
	database := receipt
	database.Target = plugin.TabularItemPath(2, "database", "outdoor", "persons")
	database.CreatedAndCommitted = true
	unproven, _ := json.Marshal(database)
	database.CreatedTableDigest = strings.Repeat("a", 64)
	proven, _ := json.Marshal(database)
	sources, _ := plugin.NewQueryReadSet(plugin.TabularItemPath(3, "schema", "outdoor", "source"))
	sourceJSON, _ := json.Marshal(sources)
	for _, tc := range []struct {
		name, body string
		status     int
		ok         bool
	}{
		{"MySQL database", string(proven), 200, true},
		{"unproven MySQL creation", string(unproven), 200, false},
		{"original table", strings.Replace(string(encoded), `"created_and_committed":false`, `"created_and_committed":true,"created_table_digest":"`+strings.Repeat("a", 64)+`"`, 1), 200, true},
		{"digest without proven creation", strings.Replace(string(encoded), `"created_and_committed":false`, `"created_and_committed":false,"created_table_digest":"`+strings.Repeat("a", 64)+`"`, 1), 200, false},
		{"invalid table digest", strings.Replace(string(encoded), `"created_and_committed":false`, `"created_and_committed":true,"created_table_digest":"bad"`, 1), 200, false},
		{"valid machine origin", string(encoded), 200, true},
		{"proven creation commit", strings.Replace(string(encoded), `"created_and_committed":false`, `"created_and_committed":true`, 1), 200, true},
		{"recreated overclaim", strings.Replace(strings.Replace(string(encoded), `"preparation":"created"`, `"preparation":"recreated"`, 1), `"created_and_committed":false`, `"created_and_committed":true`, 1), 200, false},
		{"invalid creation type", strings.Replace(string(encoded), `"created_and_committed":false`, `"created_and_committed":"true"`, 1), 200, false},
		{"valid actual sources", strings.Replace(string(encoded), `"source_read_set":null`, `"source_read_set":`+string(sourceJSON)+`,"source_engine_versions":[{"engine_id":"3","version":"8"}]`, 1), 200, true},
		{"empty actual sources", strings.Replace(string(encoded), `"source_read_set":null`, `"source_read_set":{"paths":[]}`, 1), 200, false},
		{"retired receipt schema", strings.Replace(string(encoded), TransferProductionReceiptSchema, "transfer.production-receipt/v2", 1), 200, false},
		{"valid user origin", strings.Replace(string(encoded), `"user_origin":null`, `"user_origin":{"principal_id":"31","tenant_membership_id":"33","authorization_version":"5"}`, 1), 200, true},
		{"incomplete user origin", strings.Replace(string(encoded), `"user_origin":null`, `"user_origin":{"principal_id":"31"}`, 1), 200, false},
		{"invalid UTF8 target", strings.Replace(string(encoded), "persons", string([]byte{255}), 1), 200, false},
		{"cross tenant", strings.Replace(string(encoded), `"tenant_id":"7"`, `"tenant_id":"8"`, 1), 200, false},
		{"other execution", strings.Replace(string(encoded), receipt.ExecutionID, uuid.NewString(), 1), 200, false},
		{"unknown field", strings.Replace(string(encoded), `"attempt":1`, `"attempt":1,"token":"secret"`, 1), 200, false},
		{"trailing", string(encoded) + `{}`, 200, false},
		{"oversized", strings.Repeat(" ", 256<<10) + string(encoded), 200, false},
		{"not ready", `{"error":"secret"}`, 409, false},
		{"not found", `{"error":"secret"}`, 404, false},
		{"dependency failed", `{"error":"secret"}`, 503, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/api/v1/transfer/runtime/executions/"+receipt.ExecutionID+"/production-receipt" || r.URL.RawQuery != "" || r.Header.Get("X-Tenant-ID") != "" || r.Header.Get("Authorization") != "Bearer addp_at_system" {
					t.Error("unexpected receipt transport")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			result, err := NewTransferClient(server.URL, staticTenantToken("addp_at_system")).ReadProductionReceipt(t.Context(), 7, receipt.ExecutionID)
			if (err == nil) != tc.ok || err != nil && strings.Contains(err.Error(), "secret") {
				t.Fatalf("receipt=%+v error=%v", result, err)
			}
		})
	}
	redirected := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/leak" {
			redirected = true
		}
		http.Redirect(w, r, "/leak", http.StatusFound)
	}))
	defer server.Close()
	if _, err := NewTransferClient(server.URL, staticTenantToken("addp_at_system")).ReadProductionReceipt(t.Context(), 7, receipt.ExecutionID); err == nil || redirected {
		t.Fatal("receipt request followed redirect")
	}
}
