//go:build trino_admission

package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	trinoplugin "github.com/addp/common/engine/plugins/trino"
	"github.com/addp/common/execution"
	"github.com/addp/develop/backend/internal/protection"
	"github.com/addp/develop/backend/internal/trino"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestTrinoDevelopPreparedFederation(t *testing.T) {
	callbacks := &trino.Callbacks{}
	server, listener, err := callbacks.Listen("127.0.0.1:8444", "/proof")
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(listener)
	t.Cleanup(func() { _ = server.Close() })
	db, err := gorm.Open(postgres.Open(os.Getenv("ADDP_TRINO_PROJECTION_DSN")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err = db.Exec("CREATE SCHEMA develop").Error; err != nil {
		t.Fatal(err)
	}
	store, err := projectionstore.Migrate(db, "develop", "develop", nil)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile("/state/identity.json")
	if err != nil {
		t.Fatal(err)
	}
	var actor struct {
		TenantID             uint
		AuthorizationID      int64
		ExecutionID          uuid.UUID
		Credential           string
		AsyncAuthorizationID int64
		Lease                execution.Lease
	}
	if err := json.Unmarshal(raw, &actor); err != nil {
		t.Fatal(err)
	}
	if actor.TenantID == 0 || actor.AuthorizationID <= 0 || actor.ExecutionID == uuid.Nil || actor.Credential == "" || actor.AsyncAuthorizationID <= 0 || actor.Lease.Token == "" {
		t.Fatal("incomplete isolated System test identity")
	}
	const targetID = 21
	tenant := actor.TenantID
	approval := t.TempDir()
	copyFromProof := func(name, dest string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("/proof", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(approval, "coordinators", strconv.FormatUint(uint64(tenant), 10), "21", "1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	copyFromProof("client-ca.crt", filepath.Join(approval, "client-ca.crt"))
	for _, filename := range []string{"sources.json", "coordinator.json"} {
		copyFromProof("coordinators/7/21/1/"+filename, filepath.Join(dir, filename))
	}
	if err := store.ApplyBatch(t.Context(), int64(tenant), "", &dataprotection.ProjectionChangesResponse{
		SchemaVersion: dataprotection.ProjectionChangesSchemaV1,
		Changes:       []dataprotection.ProjectionChange{}, NextCursor: "trino-baseline",
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	t.Setenv("SSL_CERT_FILE", filepath.Join(approval, "client-ca.crt"))
	registered, err := plugin.Get(trinoplugin.Type)
	if err != nil {
		t.Fatal(err)
	}
	connection := plugin.ConnectionInfo{"host": "127.0.0.1", "port": 8443, "protocol": "https"}
	if err := registered.ValidateConnectionInfo(connection); err != nil {
		t.Fatal(err)
	}
	if err := registered.TestConnection(t.Context(), connection); err != nil {
		t.Fatal(err)
	}

	const authority = "http://127.0.0.1:8445"
	httpClient := &http.Client{Timeout: 10 * time.Second}
	selectScenario := func(revokeAt, pgVersion, engine int) {
		t.Helper()
		response, err := httpClient.Post(authority+"/fixture/scenario?revoke_at="+strconv.Itoa(revokeAt)+"&pg_version="+strconv.Itoa(pgVersion)+"&revoke_engine="+strconv.Itoa(engine), "", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			t.Fatalf("fixture scenario failed: %d", response.StatusCode)
		}
	}
	scenario := func(at, version int) { selectScenario(at, version, 12) }
	assertObservations := func(count, allowed, denied, stale int) {
		t.Helper()
		response, err := httpClient.Get(authority + "/fixture/observations")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var stats map[string]int
		if err := json.NewDecoder(response.Body).Decode(&stats); err != nil || response.StatusCode != http.StatusOK ||
			stats["calls"] != count || stats["allowed"] != allowed || stats["denied"] != denied || stats["stale"] != stale {
			t.Fatalf("System observation evidence: %+v, %v", stats, err)
		}
	}
	countContentReads := func() int {
		t.Helper()
		const statement = "SELECT count(*) FROM regexp_split_to_table(pg_read_file(pg_current_logfile('jsonlog')), chr(10)) entry WHERE CASE WHEN entry <> '' THEN entry::json->>'user'='reader' AND entry::json->>'message' LIKE 'execute % FROM ONLY %orders%' ELSE false END"
		var count int
		if err := db.Raw(statement).Scan(&count).Error; err != nil {
			t.Fatal(err)
		}
		return count
	}
	svc := NewFederatedQueryService(client.NewSystemServiceClient(authority, staticServiceTokenSource("isolated"), httpClient), nil)
	svc.SetTrinoCoordinator(callbacks, approval)
	gate := protection.NewGate(store)
	svc.SetProtectionGate(gate)

	const query = "SELECT p.id,p.amount,m.label,c.marker FROM pg_source.public.orders p JOIN mysql_source.addp_test.customers m ON p.customer_id=m.id JOIN ch_source.\"default\".original c ON c.id=m.id ORDER BY p.id;\n"
	frozen, err := svc.FreezeBinding(t.Context(), tenant, targetID, query)
	if err != nil {
		t.Fatal(err)
	}
	run := func() (*FederatedQueryResult, error) {
		return svc.ExecuteQuery(t.Context(), tenant, frozen, actor.ExecutionID, actor.AuthorizationID, query, 30, 10, actor.Credential)
	}
	initialReads := countContentReads()
	result, err := run()
	if err != nil || result == nil || result.RowCount != 2 ||
		result.Fields[0].Type != datatype.FieldTypeBigInt || result.Fields[1].Precision != 38 || result.Fields[1].Scale != 18 {
		t.Fatalf("invalid federated result: result=%+v error=%v", result, err)
	}
	if result.Rows[0]["id"] != json.Number("-9007199254740993") || result.Rows[1]["id"] != json.Number("9007199254740993") ||
		result.Rows[0]["marker"] != json.Number("102") || result.Rows[1]["marker"] != json.Number("101") ||
		result.Rows[0]["label"] != nil || result.Rows[1]["label"] != "中文  " ||
		result.Rows[0]["amount"] != "-200.987654321098765432" || result.Rows[1]["amount"] != "100.123456789012345678" {
		t.Fatalf("exact result values: %+v", result.Rows)
	}
	assertObservations(2, 2, 0, 0)
	if countContentReads() <= initialReads {
		t.Fatal("authorized query did not execute on the PostgreSQL source")
	}
	for _, engine := range []int{12, 13} {
		for _, observeAt := range []int{1, 2} {
			selectScenario(observeAt, 2, engine)
			before := countContentReads()
			if result, err := run(); result != nil || !errors.Is(err, client.ErrDevelopQueryReadDenied) {
				t.Fatalf("revocation before observation %d returned a result: result=%+v error=%v", observeAt, result, err)
			}
			assertObservations(observeAt, observeAt-1, 1, 0)
			if executed := countContentReads() > before; executed != (observeAt == 2) {
				t.Fatalf("physical read did not match the observation boundary %d", observeAt)
			}
		}
	}
	scenario(0, 2)

	scenario(0, 3)
	beforeStale := countContentReads()
	staleResult, staleErr := run()
	if staleResult != nil || !errors.Is(staleErr, client.ErrTrinoSourceBindingStale) {
		t.Fatalf("stale source binding: result=%+v error=%v", staleResult, staleErr)
	}
	diagnostic := queryFailureDiagnostic(queryErrorCode(staleErr), staleErr.Error(), staleErr)
	if diagnostic == nil || diagnostic.Stage != "authorization" || diagnostic.Reason != client.TrinoSourceBindingStaleCode {
		t.Fatalf("stale source diagnostic: %+v", diagnostic)
	}
	assertObservations(1, 0, 0, 1)
	scenario(1, 3)
	if got, err := run(); got != nil || !errors.Is(err, client.ErrDevelopQueryReadDenied) {
		t.Fatalf("revoked source took stale path: result=%+v error=%v", got, err)
	}
	assertObservations(1, 0, 1, 0)
	if countContentReads() != beforeStale {
		t.Fatal("stale binding reached the PostgreSQL source")
	}
	scenario(0, 2)

	asyncID := uuid.MustParse(actor.Lease.ExecutionID)
	runAsync := func(lease execution.Lease) (*FederatedQueryResult, error) {
		ctx := execution.ContextWithLease(t.Context(), lease)
		return svc.ExecuteQuery(ctx, tenant, frozen, asyncID, actor.AsyncAuthorizationID, query, 30, 10, "")
	}
	wrong := actor.Lease
	wrong.Token = uuid.NewString()
	beforeAsync := countContentReads()
	if invalid, err := runAsync(wrong); invalid != nil || !errors.Is(err, client.ErrDevelopQueryReadDenied) {
		t.Fatalf("foreign lease admitted: result=%+v error=%v", invalid, err)
	}
	assertObservations(1, 0, 1, 0)
	if countContentReads() != beforeAsync {
		t.Fatal("foreign lease reached the PostgreSQL source")
	}
	scenario(0, 2)
	if valid, err := runAsync(actor.Lease); valid == nil || valid.RowCount != 2 || err != nil {
		t.Fatalf("live lease denied: result=%+v error=%v", valid, err)
	}
	assertObservations(2, 2, 0, 0)
	if countContentReads() <= beforeAsync {
		t.Fatal("live lease did not read PostgreSQL")
	}
	complete, err := httpClient.Post(authority+"/fixture/complete", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	complete.Body.Close()
	if complete.StatusCode != http.StatusNoContent {
		t.Fatalf("complete Trino fixture execution: %d", complete.StatusCode)
	}
	scenario(0, 2)
	beforeAsync = countContentReads()
	if completed, err := runAsync(actor.Lease); completed != nil || !errors.Is(err, client.ErrDevelopQueryReadDenied) {
		t.Fatalf("completed lease admitted: result=%+v error=%v", completed, err)
	}
	assertObservations(1, 0, 1, 0)
	if countContentReads() != beforeAsync {
		t.Fatal("completed lease reached the PostgreSQL source")
	}
	scenario(0, 2)

	now := time.Now().UTC()
	fields := []datatype.FieldInfo{{Name: "amount", Path: []string{"amount"}, Type: datatype.FieldTypeDecimal, Precision: 38, Scale: 18}}
	component := dataprotection.Component{Key: "amount", Path: []dataprotection.PathSegment{{Name: "amount", Container: "scalar"}}, ValueType: "decimal"}
	component.SchemaFingerprint, err = dataprotection.ComponentSchemaFingerprint(fields, component)
	if err != nil {
		t.Fatal(err)
	}
	schemaHash, err := dataprotection.TableSchemaSnapshotHash(fields)
	if err != nil {
		t.Fatal(err)
	}
	table, err := dataprotection.DataItemTargetFromCatalogPath(plugin.TabularCatalogModel("schema"), plugin.TabularItemPath(11, "schema", "public", "orders"))
	if err != nil {
		t.Fatal(err)
	}
	projection := dataprotection.Projection{
		TargetEngineID: 11, SchemaVersion: dataprotection.ProjectionSchemaV5, ProjectionID: "trino-admission-amount",
		Revision: "00000000000000000001", ConsumerOwner: "develop", State: dataprotection.ProjectionStateActive,
		Target: table, SourceSnapshotHash: schemaHash, ValidFrom: now.Add(-time.Minute),
		Rules: []dataprotection.Rule{{Action: "query", Component: component,
			Decision: dataprotection.Decision{Effect: dataprotection.EffectDeny, InvalidValueEffect: dataprotection.EffectDeny}}},
	}
	if err := projection.Seal(); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyBatch(t.Context(), int64(tenant), "trino-baseline", &dataprotection.ProjectionChangesResponse{
		SchemaVersion: dataprotection.ProjectionChangesSchemaV1, Changes: []dataprotection.ProjectionChange{{
			ChangeID: "trino-change", Operation: dataprotection.ChangeOperationUpsert, Projection: &projection,
		}}, NextCursor: "trino-change",
	}, now); err != nil {
		t.Fatal(err)
	}
	scenario(0, 3)
	before := countContentReads()
	if result, err = run(); result != nil || !errors.Is(err, protection.ErrRequired) || gate.HasActiveExecutionsForTenant(int64(tenant)) {
		t.Fatalf("protected contents admitted: result=%+v error=%v", result, err)
	}
	assertObservations(0, 0, 0, 0)
	if countContentReads() != before {
		t.Fatal("protected query reached the physical PostgreSQL source")
	}
	b, err := json.Marshal(map[string]interface{}{
		"sources": []string{"postgresql", "mysql", "clickhouse"}, "revoked_engines": []int{12, 13},
		"row_count": 2, "exact_values": true, "observations_per_success": 2,
		"source_denial_before_read": true, "source_denial_before_delivery": true,
		"registered_coordinator_native_status": true, "live_lease_read": true, "foreign_and_completed_leases_denied_before_read": true,
		"protected_field_denied": true, "observation_peer": "system_engine_access_postgresql",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/evidence/develop-prepared-query.json", b, 0600); err != nil {
		t.Fatal(err)
	}
}
