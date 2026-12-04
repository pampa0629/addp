package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/google/uuid"
)

func TestFederatedAuthorizationSeparatesSelectedTargetActorAndSources(t *testing.T) {
	descriptor := func(id uint, engineType string, fed plugin.QueryFederationCapability) commonModels.EngineRuntimeDescriptor {
		caps := plugin.NewFederatedQueryCapabilities(engineType, "addp.query-runtime/v1", nil, nil)
		caps.Compute.Query.Federation = &fed
		value, _ := json.Marshal(caps)
		encoded := commonModels.JSONString(value)
		return commonModels.EngineRuntimeDescriptor{ID: id, EngineType: engineType, Capabilities: &encoded,
			LifecycleState: commonModels.EngineLifecycleActive, ConnectionStatus: commonModels.EngineConnectionOnline}
	}
	// A registered provider supplies SQL behavior; the descriptor owns routing.
	target := descriptor(90, "spark", plugin.QueryFederationCapability{Supported: true, RuntimeAPI: "addp.query-runtime/v1", ExecutionAudience: "spark", RuntimeEngineType: "spark_workflow"})
	actor := descriptor(99, "spark_workflow", plugin.QueryFederationCapability{Supported: true, RuntimeAPI: "addp.query-runtime/v1", ExecutionAudience: "spark", TargetEngineTypes: []string{"spark"}})
	actor.IsBuiltin = true
	actor.RuntimeEndpoint = &commonModels.EngineRuntimeEndpoint{Protocol: "http", Host: "private-runtime", Port: 8098}
	var dispatched *plugin.FederatedQueryRequest
	descriptorLists := 0
	queryID, executionID := uuid.NewString(), uuid.New()
	lease := execution.Lease{ExecutionID: executionID.String(), TenantID: 7, Attempt: 2, Token: uuid.NewString()}
	ctx := execution.ContextWithLease(t.Context(), lease)
	query := "SELECT p.id FROM pg.public.parcels p JOIN mysql.gis.owners o ON p.id = o.id"
	reads, err := plugin.NewQueryReadSet(plugin.TabularItemPath(12, "schema", "public", "parcels"), plugin.TabularItemPath(13, "database", "gis", "owners"))
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer addp_at_service" {
			t.Error("missing service identity")
		}
		switch r.URL.Path {
		case "/api/v1/system/runtime/engine-descriptors/90":
			json.NewEncoder(w).Encode(target)
		case "/api/v1/system/runtime/engine-descriptors/99":
			json.NewEncoder(w).Encode(actor)
		case "/api/v1/system/runtime/engine-descriptors":
			descriptorLists++
			json.NewEncoder(w).Encode(map[string]interface{}{"data": []commonModels.EngineRuntimeDescriptor{actor}, "total": 1, "page": 1, "page_size": 100})
		case "/api/v1/queries":
			calls = append(calls, "prepare")
			if r.Method != http.MethodPost {
				t.Errorf("prepare method %s", r.Method)
			}
			body, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				t.Error(readErr)
			}
			if strings.Contains(string(body), "addp_at_service") || strings.Contains(string(body), "connection_info") || strings.Contains(string(body), lease.Token) {
				t.Error("runtime wire body contains caller token or source connection")
			}
			var request plugin.FederatedQueryRequest
			if err := json.Unmarshal(body, &request); err != nil {
				t.Error(err)
			}
			dispatched = &request
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(plugin.FederatedQueryPreparation{
				QueryID: queryID, TargetVersion: "4",
				Sources: []plugin.FederatedSourceVersion{{ID: 12, Type: "postgresql", Version: "5"}, {ID: 13, Type: "mysql", Version: "6"}},
				Scope:   &plugin.QueryEngineReadScope{EngineIDs: []uint{12, 13}}, Reads: reads,
			})
		case "/api/v1/system/engine-access/read-observations/develop-query":
			calls = append(calls, "observe")
			var observation commonClient.DevelopQueryReadRequest
			if err := json.NewDecoder(r.Body).Decode(&observation); err != nil || observation.Validate() != nil ||
				r.Method != http.MethodPost || observation.EngineID != "90" || observation.EngineVersion != "4" ||
				observation.ExecutionID != executionID.String() || observation.AuthorizationID != "8" ||
				observation.Attempt != lease.Attempt || observation.LeaseToken != lease.Token || observation.SampleCredential != "" ||
				!reflect.DeepEqual(observation.ReadSet, reads) || !reflect.DeepEqual(observation.SourceVersions, map[string]string{"12": "5", "13": "6"}) {
				t.Error("System did not receive the original lease and exact versioned source set")
			}
			now := time.Now()
			json.NewEncoder(w).Encode(commonClient.DevelopQueryReadObservation{ObservedAt: now, ExpiresAt: now.Add(time.Minute)})
		case "/api/v1/queries/" + queryID:
			calls = append(calls, "close")
			if r.Method != http.MethodDelete {
				t.Errorf("close method %s", r.Method)
			}
			w.WriteHeader(http.StatusNoContent)
		case "/api/v1/queries/" + queryID + "/execute":
			calls = append(calls, "execute")
			body, err := io.ReadAll(r.Body)
			if err != nil || r.Method != http.MethodPost || string(body) != "{}" {
				t.Error("invalid retained-query execution")
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"columns": []string{"id"},
				"fields": []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeBigInt}},
				"rows":   []map[string]interface{}{{"id": "9007199254740993"}}})
		default:
			t.Errorf("unexpected credential or catalog request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	endpoint, _ := url.Parse(server.URL)
	actor.RuntimeEndpoint.Host = endpoint.Hostname()
	actor.RuntimeEndpoint.Port, _ = strconv.Atoi(endpoint.Port())
	client := commonClient.NewSystemServiceClient(server.URL, staticServiceTokenSource("addp_at_service"), server.Client())
	binding, _, err := NewFederatedQueryService(client, nil).runtime(context.Background(), 7, 90)
	if err != nil || binding.Target.ID != 90 || binding.Runtime.ID != 99 || binding.Audience != "spark" {
		t.Fatalf("binding=%+v error=%v", binding, err)
	}
	frozen := &models.FederatedQueryBinding{SchemaVersion: federatedBindingSchema, SelectedEngineID: 90, RuntimeEngineID: 99, Audience: "spark", SourceEngineIDs: []uint{12, 13}}
	sources := []uint{12, 13}
	ids, err := federatedAuthorizationEngineIDs(frozen)
	if err != nil || frozen.Audience != "spark" || !reflect.DeepEqual(ids, []uint{12, 13, 90}) || !reflect.DeepEqual(sources, []uint{12, 13}) {
		t.Fatalf("authorization ids=%v audience=%s sources=%v error=%v", ids, frozen.Audience, sources, err)
	}
	invalid := *frozen
	invalid.SourceEngineIDs = []uint{90}
	if _, err := federatedAuthorizationEngineIDs(&invalid); err == nil {
		t.Fatal("compute target was admitted as a source")
	}
	federated := NewFederatedQueryService(client, nil)
	federated.SetProtectionGate(preparedServiceGateFixture{})
	listsBeforeDispatch := descriptorLists
	result, err := federated.ExecuteQuery(ctx, 7, frozen, executionID, 8, query, 30, 10, "")
	if err != nil || result.RowCount != 1 || dispatched == nil {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	if !reflect.DeepEqual(calls, []string{"prepare", "observe", "execute", "observe", "close"}) {
		t.Fatalf("query lifecycle = %v", calls)
	}
	if dispatched.Query != query || dispatched.TargetEngineID != 90 || !reflect.DeepEqual(dispatched.SourceEngineIDs, []uint{12, 13}) ||
		dispatched.ExecutionID != executionID.String() || dispatched.ExecutionAuthorizationID != "8" || dispatched.CallerAccessToken != "" {
		t.Fatalf("runtime request mixed identities or serialized the caller token: %+v", dispatched)
	}
	if descriptorLists != listsBeforeDispatch {
		t.Fatal("dispatch rediscovered a replacement Runtime")
	}
	for _, change := range []func(){
		func() { actor.ID = 100 },
		func() { actor.ID = 99; actor.LifecycleState = "disabled" },
	} {
		change()
		dispatched = nil
		calls = nil
		if _, err := federated.ExecuteQuery(ctx, 7, frozen, executionID, 8, query, 30, 10, ""); err == nil || dispatched != nil || len(calls) != 0 {
			t.Fatal("changed Runtime was dispatched")
		}
	}
}
