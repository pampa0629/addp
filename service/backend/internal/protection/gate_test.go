package protection

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	_ "github.com/addp/common/engine/plugins/mongodb"
	_ "github.com/addp/common/engine/plugins/postgresql"
	"github.com/addp/common/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestGateDeniesExactManagedPathAndTracksOnlyAllowedRequest(t *testing.T) {
	store, registryDB := serviceProjectionStore(t)
	installServiceProjection(t, store, models.GenerateItemFingerprint(11, "Outdoor.Persons"))
	gate := NewGate(store, registryDB, "first")
	enginePlugin, err := plugin.Get("mongodb")
	if err != nil {
		t.Fatal(err)
	}
	model := enginePlugin.(plugin.EngineCatalogModelProvider).EngineCatalogModel()
	persons := plugin.EngineCatalogBranchLeafPath(model, 11,
		plugin.EngineCatalogTermDatabase, "Outdoor",
		plugin.EngineCatalogTermCollection, plugin.EngineCatalogKindCollection, "Persons")
	if _, err := gate.BeginCatalogPath(t.Context(), 7, enginePlugin, persons); !errors.Is(err, dataprotection.ErrDenied) {
		t.Fatalf("Persons path gate error = %v, want ErrDenied", err)
	}
	if gate.reads.RequireDrained(t.Context(), 7) != nil {
		t.Fatal("denied request must not remain active")
	}

	groups := plugin.EngineCatalogBranchLeafPath(model, 11,
		plugin.EngineCatalogTermDatabase, "Outdoor",
		plugin.EngineCatalogTermCollection, plugin.EngineCatalogKindCollection, "Groups")
	end, err := gate.BeginCatalogPath(t.Context(), 7, enginePlugin, groups)
	if err != nil {
		t.Fatal(err)
	}
	if gate.reads.RequireDrained(t.Context(), 7) == nil {
		t.Fatal("allowed request must remain active until its read completes")
	}
	end()
	end()
	if gate.reads.RequireDrained(t.Context(), 7) != nil {
		t.Fatal("completed request remained active")
	}
}

func TestGateMasksManagedMongoQueryForServiceExecute(t *testing.T) {
	store, registryDB := serviceProjectionStore(t)
	model := plugin.DynamicSchemaCatalogModel()
	path := plugin.EngineCatalogBranchLeafPath(model, 11,
		plugin.EngineCatalogTermDatabase, "Outdoor",
		plugin.EngineCatalogTermCollection, plugin.EngineCatalogKindCollection, "Persons")
	fields := []datatype.FieldInfo{
		{Name: "userInfo", Path: []string{"userInfo"}, Type: datatype.FieldTypeJSON, Nullable: true},
		{Name: "phone", Path: []string{"userInfo", "phone"}, Type: datatype.FieldTypeString, Nullable: true},
	}
	installActiveServiceProjection(t, store, models.GenerateItemFingerprint(11, "Outdoor.Persons"), fields)
	prepared, err := plugin.NewPreparedQuery(
		&plugin.QueryAnalysis{Language: "mql", SchemaCoverage: plugin.QuerySchemaCoverageUnknown}, nil,
		func(context.Context) (*plugin.QueryReadSet, error) { return plugin.NewQueryReadSet(path) },
		func(context.Context, *plugin.QueryReadSet) (*plugin.QueryOutputLineage, error) {
			return &plugin.QueryOutputLineage{Sources: []plugin.QueryOutputSource{{Path: path, Fields: fields, IdentityOutput: true}}}, nil
		},
		func(context.Context) (*plugin.QueryResult, error) { return &plugin.QueryResult{}, nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	enginePlugin, err := plugin.Get("mongodb")
	if err != nil {
		t.Fatal(err)
	}
	protect, end, err := NewGate(store, registryDB, "first").BeginPreparedQuery(t.Context(), 7, enginePlugin, prepared, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	result := &plugin.QueryResult{Columns: []string{"userInfo"}, Rows: []map[string]interface{}{{
		"userInfo": map[string]interface{}{"phone": "13661384499"},
	}}}
	if err := protect.Apply(result); err != nil {
		t.Fatal(err)
	}
	if got := result.Rows[0]["userInfo"].(map[string]interface{})["phone"]; got != "136****4499" {
		t.Fatalf("masked phone = %#v", got)
	}

	if err := protect.Apply(nil); !errors.Is(err, ErrRequired) {
		t.Fatalf("result protection cause lost: %v", err)
	}
}

func TestGateAllowsUnmanagedPostgresQueryWithoutOutputLineage(t *testing.T) {
	store, registryDB := serviceProjectionStore(t)
	installServiceProjection(t, store, models.GenerateItemFingerprint(11, "Outdoor.Persons"))
	path := plugin.TabularItemPath(2, plugin.EngineCatalogTermSchema, "outdoor", "ods_outdoor_activities")
	lineageCalls := 0
	prepared, err := plugin.NewPreparedQuery(
		&plugin.QueryAnalysis{Language: "sql", SchemaCoverage: plugin.QuerySchemaCoverageUnknown}, nil,
		func(context.Context) (*plugin.QueryReadSet, error) { return plugin.NewQueryReadSet(path) },
		func(context.Context, *plugin.QueryReadSet) (*plugin.QueryOutputLineage, error) {
			lineageCalls++
			return nil, errors.New("unmanaged query must not resolve output lineage")
		},
		func(context.Context) (*plugin.QueryResult, error) { return &plugin.QueryResult{}, nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	enginePlugin, err := plugin.Get("postgresql")
	if err != nil {
		t.Fatal(err)
	}
	protect, end, err := NewGate(store, registryDB, "first").BeginPreparedQuery(t.Context(), 7, enginePlugin, prepared, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	if lineageCalls != 0 {
		t.Fatalf("OutputLineage calls = %d, want zero", lineageCalls)
	}
	if err := protect.Apply(&plugin.QueryResult{}); err != nil {
		t.Fatal(err)
	}
}

type recordingPurger struct{ calls int }

func (p *recordingPurger) PurgeProtectionDerivedData(context.Context, int64) error {
	p.calls++
	return nil
}

func TestAcknowledgementBarrierWaitsForOldRequestAndPurgesOncePerCursor(t *testing.T) {
	store, registryDB := serviceProjectionStore(t)
	if err := store.ApplyBatch(t.Context(), 7, "", &dataprotection.ProjectionChangesResponse{SchemaVersion: dataprotection.ProjectionChangesSchemaV1}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	gate := NewGate(store, registryDB, "first")
	purger := &recordingPurger{}
	barrier := NewAcknowledgementBarrier(gate, purger)

	end, err := gate.BeginUnresolvedRead(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "cursor-1"); err == nil {
		t.Fatal("barrier acknowledged while an old request was active")
	}
	if purger.calls != 0 {
		t.Fatalf("purge calls while blocked = %d", purger.calls)
	}
	end()
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "cursor-1"); err != nil {
		t.Fatal(err)
	}
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "cursor-1"); err != nil {
		t.Fatal(err)
	}
	if purger.calls != 1 {
		t.Fatalf("purge calls for one cursor = %d", purger.calls)
	}
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "cursor-2"); err != nil {
		t.Fatal(err)
	}
	if purger.calls != 2 {
		t.Fatalf("purge calls for two cursors = %d", purger.calls)
	}
}

func serviceProjectionStore(t *testing.T) (*projectionstore.Store, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS service").Error; err != nil {
		t.Fatal(err)
	}
	store, err := projectionstore.Migrate(db, "service", "service", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE service.protection_reads(read_id TEXT PRIMARY KEY,tenant_id INTEGER,process_instance_id TEXT,started_at DATETIME)").Error; err != nil {
		t.Fatal(err)
	}
	return store, db
}

func TestRoleOptionsUninitializedProjectionIsProtectionRefusal(t *testing.T) {
	store, registryDB := serviceProjectionStore(t)
	gate := NewGate(store, registryDB, "first")
	options, err := gate.RoleOptions(t.Context(), 7, dataprotection.ResourceReference{}, []string{"custom.analytics"})
	if options != nil || !errors.Is(err, projectionstore.ErrNotInitialized) || !errors.Is(err, ErrRequired) {
		t.Fatalf("uninitialized role options = %v, %v; want typed protection refusal", options, err)
	}
	if gate.reads.RequireDrained(t.Context(), 7) != nil {
		t.Fatal("refused options request remained active")
	}
}

func installServiceProjection(t *testing.T, store *projectionstore.Store, identity string) {
	t.Helper()
	now := time.Now().UTC()
	projection := dataprotection.Projection{
		TargetEngineID: 1,
		SchemaVersion:  dataprotection.ProjectionSchemaV5,
		ProjectionID:   "projection-service-persons",
		Revision:       "00000000000000000001",
		ConsumerOwner:  "service",
		State:          dataprotection.ProjectionStateEnrolling,
		Target: dataprotection.ResourceReference{
			OwnerModule: "meta", ResourceType: "data_item", ResourceIdentity: identity,
		},
		Rules: []dataprotection.Rule{}, ValidFrom: now.Add(-time.Minute), ExpiresAt: dataprotection.ProjectionDeadline(now.Add(time.Hour)),
	}
	if err := projection.Seal(); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyBatch(t.Context(), 7, "", &dataprotection.ProjectionChangesResponse{
		SchemaVersion: dataprotection.ProjectionChangesSchemaV1,
		Changes: []dataprotection.ProjectionChange{{
			ChangeID: "change-service-persons", Operation: dataprotection.ChangeOperationUpsert, Projection: &projection,
		}},
		NextCursor: "cursor-service-persons",
	}, now); err != nil {
		t.Fatal(err)
	}
}

func installActiveServiceProjection(t *testing.T, store *projectionstore.Store, identity string, fields []datatype.FieldInfo) {
	t.Helper()
	installActiveServiceProjectionAt(t, store, identity, fields, time.Now().UTC())
}

func installActiveServiceProjectionAt(t *testing.T, store *projectionstore.Store, identity string, fields []datatype.FieldInfo, now time.Time) {
	t.Helper()
	component := dataprotection.Component{
		Key:       "userInfo.phone",
		Path:      []dataprotection.PathSegment{{Name: "userInfo", Container: "object"}, {Name: "phone", Container: "scalar"}},
		ValueType: string(datatype.FieldTypeString),
	}
	var err error
	component.SchemaFingerprint, err = dataprotection.ComponentSchemaFingerprint(fields, component)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := dataprotection.TableSchemaSnapshotHash(fields)
	if err != nil {
		t.Fatal(err)
	}
	projection := dataprotection.Projection{
		TargetEngineID: 1,
		SchemaVersion:  dataprotection.ProjectionSchemaV5, ProjectionID: "projection-service-active", Revision: "00000000000000000001",
		ConsumerOwner: "service", State: dataprotection.ProjectionStateActive,
		Target:             dataprotection.ResourceReference{OwnerModule: "meta", ResourceType: "data_item", ResourceIdentity: identity},
		SourceSnapshotHash: snapshot,
		Rules: []dataprotection.Rule{{Action: "service_execute", Component: component, Decision: dataprotection.Decision{
			Effect: dataprotection.EffectMask, Algorithm: dataprotection.AlgorithmKeepPrefixSuffixV2,
			Parameters:         map[string]interface{}{"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"},
			InvalidValueEffect: dataprotection.EffectSuppress,
		}}}, ValidFrom: now.Add(-time.Minute), ExpiresAt: dataprotection.ProjectionDeadline(now.Add(time.Hour)),
	}
	if err := projection.Seal(); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyBatch(t.Context(), 7, "", &dataprotection.ProjectionChangesResponse{
		SchemaVersion: dataprotection.ProjectionChangesSchemaV1,
		Changes:       []dataprotection.ProjectionChange{{ChangeID: "change-service-active", Operation: dataprotection.ChangeOperationUpsert, Projection: &projection}},
		NextCursor:    "cursor-service-active",
	}, now); err != nil {
		t.Fatal(err)
	}
}

func TestGateRejectsExpiredActiveProjectionBeforeQueryExecution(t *testing.T) {
	store, registryDB := serviceProjectionStore(t)
	model := plugin.DynamicSchemaCatalogModel()
	path := plugin.EngineCatalogBranchLeafPath(model, 11, plugin.EngineCatalogTermDatabase, "Outdoor", plugin.EngineCatalogTermCollection, plugin.EngineCatalogKindCollection, "Persons")
	fields := []datatype.FieldInfo{{Name: "userInfo", Path: []string{"userInfo"}, Type: datatype.FieldTypeJSON, Nullable: true}, {Name: "phone", Path: []string{"userInfo", "phone"}, Type: datatype.FieldTypeString, Nullable: true}}
	installActiveServiceProjectionAt(t, store, models.GenerateItemFingerprint(11, "Outdoor.Persons"), fields, time.Now().UTC().Add(-2*time.Hour))
	executions := 0
	prepared, err := plugin.NewPreparedQuery(
		&plugin.QueryAnalysis{Language: "mql", SchemaCoverage: plugin.QuerySchemaCoverageUnknown}, nil,
		func(context.Context) (*plugin.QueryReadSet, error) { return plugin.NewQueryReadSet(path) },
		func(context.Context, *plugin.QueryReadSet) (*plugin.QueryOutputLineage, error) {
			return &plugin.QueryOutputLineage{Sources: []plugin.QueryOutputSource{{Path: path, Fields: fields, IdentityOutput: true}}}, nil
		},
		func(context.Context) (*plugin.QueryResult, error) { executions++; return &plugin.QueryResult{}, nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := plugin.Get("mongodb")
	if err != nil {
		t.Fatal(err)
	}
	gate := NewGate(store, registryDB, "first")
	protect, end, err := gate.BeginPreparedQuery(t.Context(), 7, provider, prepared, nil)
	if !errors.Is(err, dataprotection.ErrDenied) || !errors.Is(err, ErrRequired) || protect != nil || end != nil || executions != 0 || gate.reads.RequireDrained(t.Context(), 7) != nil {
		t.Fatalf("expired query admission: error=%v, protector=%t, end=%t, executions=%d, active=%t", err, protect != nil, end != nil, executions, gate.reads.RequireDrained(t.Context(), 7) != nil)
	}
	if !store.Gate(7, dataprotection.ResourceReference{OwnerModule: "meta", ResourceType: "data_item", ResourceIdentity: models.GenerateItemFingerprint(11, "Outdoor.Persons")}, time.Now().UTC()).Managed {
		t.Fatal("expired resource was released")
	}
}

func TestPeerCannotAcknowledgeDuringRead(t *testing.T) {
	store, registryDB := serviceProjectionStore(t)
	if err := store.ApplyBatch(t.Context(), 7, "", &dataprotection.ProjectionChangesResponse{SchemaVersion: dataprotection.ProjectionChangesSchemaV1}, time.Now()); err != nil {
		t.Fatal(err)
	}
	a, b := NewGate(store, registryDB, "first"), NewGate(store, registryDB, "second")
	end, err := a.BeginUnresolvedRead(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	purger := &recordingPurger{}
	barrier := NewAcknowledgementBarrier(b, purger)
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "next"); err == nil || purger.calls != 0 {
		t.Fatal("peer acknowledged before outstanding read completed")
	}
	if err := barrier.ReadyToAcknowledge(t.Context(), 8, "other"); err != nil {
		t.Fatal(err)
	}
	end()
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "next"); err != nil || purger.calls != 2 {
		t.Fatalf("purge after end: %v calls=%d", err, purger.calls)
	}
}

func TestPeerCannotReleaseAnotherProcessesRead(t *testing.T) {
	store, db := serviceProjectionStore(t)
	a, b := NewGate(store, db, "first"), NewGate(store, db, "second")
	end, err := a.begin(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER service.failed_release BEFORE DELETE ON protection_reads BEGIN SELECT RAISE(ABORT,'injected failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	end()
	if err := db.Exec("DROP TRIGGER service.failed_release").Error; err != nil {
		t.Fatal(err)
	}
	b.reads.RetryFinished(t.Context())
	if b.reads.RequireDrained(t.Context(), 7) == nil {
		t.Fatal("peer released an unconfirmed read")
	}
	a.reads.RetryFinished(t.Context())
	if err := b.reads.RequireDrained(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
}
