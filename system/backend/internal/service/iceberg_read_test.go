package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/query/plan"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type icebergTestDecision struct {
	denied   bool
	calls    int
	deadline time.Time
}

func (d *icebergTestDecision) AuthorizeIcebergRead(_ context.Context, _ int64, owner, runtime string, req client.IcebergReadIntent) (time.Time, error) {
	d.calls++
	if !d.denied && owner == "addp-develop" && (runtime == "addp-spark" || runtime == "addp-duckdb" && (req.ExplicitProjection || req.Aggregate != nil)) && req.Develop != nil && req.Develop.ExecutionID == req.ExecutionID {
		return d.deadline, nil
	}
	if d.denied || owner != "addp-manager" || runtime != "addp-duckdb" || req.UserCredential != "private-original-credential" {
		return time.Time{}, commonapi.ErrForbidden
	}
	return d.deadline, nil
}

func TestIcebergReadHandoff(t *testing.T) {
	db := newEngineServiceTestDB(t)
	repo := repository.NewEngineRepository(db)
	cache := miniredis.RunT(t)
	store := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	t.Cleanup(func() { store.Close() })
	engines := NewEngineService(repo, []byte(strings.Repeat("k", 32)), store)
	tenant := uint(7)
	engine := func(kind string, builtin bool, info models.ConnectionInfo) *models.Engine {
		encoded, err := engines.encryptConnectionInfoForStorage(kind, info)
		if err != nil {
			t.Fatal(err)
		}
		row := &models.Engine{Name: kind, EngineType: kind, EngineOrigin: "general", TenantID: &tenant, IsBuiltin: builtin, ConnectionInfo: encoded, Version: 1, LifecycleState: "active", ConnectionStatus: "online"}
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	runtime := engine("duckdb", true, models.ConnectionInfo{"host": "localhost", "port": 8104})
	endpoint := os.Getenv("ADDP_ICEBERG_MINIO_ENDPOINT")
	if endpoint == "" {
		endpoint = "storage.invalid:9000"
	}
	storage := engine("minio", false, models.ConnectionInfo{"endpoint": endpoint, "use_ssl": false})
	info := models.ConnectionInfo{"catalog_uri": "http://127.0.0.1:1/api/catalog", "warehouse": "lake-fixture", "bucket": "lake-fixture", "prefix": "warehouse", "storage_engine_id": storage.ID}
	tableID := uuid.NewString()
	readerFile := os.Getenv("ADDP_ICEBERG_READER")
	if readerFile != "" {
		raw, err := os.ReadFile(readerFile)
		if err != nil {
			t.Fatal(err)
		}
		var reader map[string]string
		if json.Unmarshal(raw, &reader) != nil {
			t.Fatal("invalid fixture reader")
		}
		info["catalog_uri"] = os.Getenv("POLARIS_TEST_URI") + "/api/catalog"
		info["client_id"], info["client_secret"], info["oauth_scope"] = reader["client_id"], reader["client_secret"], "PRINCIPAL_ROLE:table_reader"
		tableID = reader["table_uuid"]
	}
	if readerFile == "" {
		const location = "s3://lake-fixture/warehouse/observations"
		catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			write := json.NewEncoder(w).Encode
			switch r.URL.Path {
			case "/v1/oauth/tokens":
				write(map[string]string{"access_token": "test", "token_type": "bearer"})
			case "/v1/config":
				write(map[string]any{})
			case "/v1/namespaces/science/tables/observations":
				if r.Header.Get("X-Iceberg-Access-Delegation") != "vended-credentials" {
					t.Error("expected Catalog lease request")
				}
				write(map[string]any{
					"metadata-location":   location + "/metadata/v1.json",
					"metadata":            map[string]any{"format-version": 2, "table-uuid": tableID, "location": location, "current-schema-id": 0, "schemas": []any{map[string]any{"schema-id": 0, "type": "struct", "fields": []any{map[string]any{"id": 1, "name": "name", "required": false, "type": "string"}}}}, "default-spec-id": 0, "partition-specs": []any{map[string]any{"spec-id": 0, "fields": []any{}}}},
					"storage-credentials": []any{map[string]any{"prefix": location, "config": map[string]string{"s3.access-key-id": "fixture", "s3.secret-access-key": "fixture", "s3.session-token": "fixture", "s3.session-token-expires-at-ms": strconv.FormatInt(time.Now().Add(30*time.Minute).UnixMilli(), 10)}}},
				})
			default:
				t.Error("unexpected Catalog path")
				w.WriteHeader(404)
			}
		}))
		defer catalog.Close()
		info["catalog_uri"], info["client_id"], info["client_secret"] = catalog.URL, "fixture", "fixture"
	}
	catalog := engine("iceberg_rest", false, info)
	decision := &icebergTestDecision{deadline: time.Now().Add(20 * time.Minute)}
	broker := NewIcebergReadService(engines, store, decision)
	intent := client.IcebergReadIntent{ExecutionID: uuid.NewString(), RuntimeEngineID: runtime.ID, EngineVersion: catalog.Version, TableUUID: tableID, UserCredential: "private-original-credential", Target: plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: catalog.ID, Segments: []plugin.EngineCatalogSegment{{Term: "server", Kind: "server"}, {Term: "namespace", Kind: "namespace", Name: "science"}, {Term: "table", Kind: "table", Name: "observations"}}}}
	fp, err := authorizationfacts.PrimaryCandidateFingerprint(intent.Target)
	if err != nil {
		t.Fatal(err)
	}
	intent.Protection = client.IcebergProtection{ItemFingerprint: fp, State: client.IcebergUnmanaged}
	intent.FieldSelection = []datatype.IcebergReadField{{TableUUID: tableID, FieldID: 1, Name: "name", Type: datatype.FieldTypeString, Nullable: true}}
	issue := func() client.IcebergReadRedemption {
		t.Helper()
		ref, err := broker.Issue(t.Context(), tenant, "addp-manager", intent)
		if err != nil {
			t.Fatal(err)
		}
		keys := cache.Keys()
		if len(keys) != 1 {
			t.Fatalf("unexpected handoff records %d", len(keys))
		}
		salt, _ := cache.Get(keys[0])
		if len(salt) != 43 || strings.Contains(ref.Reference, intent.UserCredential) {
			t.Fatal("unexpected handoff contents")
		}
		return client.IcebergReadRedemption{IcebergReadReference: *ref, OwnerClientID: "addp-manager"}
	}
	deny := func(tenant uint, runtime string, ref client.IcebergReadRedemption) {
		t.Helper()
		if _, err := broker.Redeem(t.Context(), tenant, runtime, ref); !errors.Is(err, commonapi.ErrForbidden) {
			t.Fatalf("expected denied handoff, got %v", err)
		}
	}
	ref := issue()
	deny(tenant+1, "addp-duckdb", ref)
	deny(tenant, "addp-spark", ref)
	other := ref
	other.ExecutionID = uuid.NewString()
	deny(tenant, "addp-duckdb", other)
	other = ref
	other.OwnerClientID = "addp-develop"
	deny(tenant, "addp-duckdb", other)
	deny(tenant, "addp-duckdb", ref)
	ref = issue()
	cache.FastForward(time.Minute)
	deny(tenant, "addp-duckdb", ref)
	ref = issue()
	decision.denied = true
	deny(tenant, "addp-duckdb", ref)
	decision.denied = false
	deny(tenant, "addp-duckdb", ref)
	if decision.calls != 4 {
		t.Fatalf("original authorization checks %d, want 4", decision.calls)
	}
	// Simulate a Catalog replacement after the owner and Meta have agreed
	// on ID 2. Mutation after Issue must not affect the sealed reference.
	{
		intent.FieldSelection[0].FieldID = 2
		stale := issue()
		intent.FieldSelection[0].FieldID = 1
		if read, err := broker.Redeem(t.Context(), tenant, "addp-duckdb", stale); read != nil || !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("stale schema reached runtime: %v", err)
		}
		deny(tenant, "addp-duckdb", stale)
		ref = issue()
		read, err := broker.Redeem(t.Context(), tenant, "addp-duckdb", ref)
		if err != nil || read.TableUUID != tableID || read.SessionToken == "" || read.ExpiresAt.After(decision.deadline) {
			t.Fatalf("isolated Polaris redemption failed: %v", err)
		}
		deny(tenant, "addp-duckdb", ref)
		t.Run("aggregate handoff", func(t *testing.T) {
			req := intent
			req.UserCredential = ""
			req.Develop = &client.DevelopQueryReadRequest{ExecutionID: req.ExecutionID}
			req.SourceFields, req.FieldSelection = intent.FieldSelection, nil
			field := req.SourceFields[0]
			req.Aggregate = &client.IcebergAggregate{Measures: []client.IcebergMeasure{{Op: "count_rows", Alias: "n"}, {Op: "count_value", Field: &field, Alias: "observed"}}}
			req.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{{Field: field, Terms: []client.IcebergTerm{{Op: "not_null"}}}}}
			issueAggregate := func() client.IcebergReadRedemption {
				r, err := broker.Issue(t.Context(), tenant, "addp-develop", req)
				if err != nil {
					t.Fatal(err)
				}
				return client.IcebergReadRedemption{IcebergReadReference: *r, OwnerClientID: "addp-develop", SupportsAggregation: true, MaxFilterGroups: 1}
			}
			old := issueAggregate()
			old.SupportsAggregation = false
			old.SupportsFieldSelection = true
			deny(tenant, "addp-duckdb", old)
			limited := issueAggregate()
			limited.MaxFilterGroups = 0
			deny(tenant, "addp-duckdb", limited)
			revoked := issueAggregate()
			decision.denied = true
			deny(tenant, "addp-duckdb", revoked)
			decision.denied = false
			ref := issueAggregate()
			deny(tenant+1, "addp-duckdb", ref)
			deny(tenant, "addp-spark", ref)
			req.Aggregate.Measures[0].Alias = "tampered"
			req.Filter.Groups[0].Terms[0].Op = "is_null"
			read, err := broker.Redeem(t.Context(), tenant, "addp-duckdb", ref)
			if err != nil || read.FieldSelection != nil || read.ExplicitProjection || read.TableUUID != tableID || read.Aggregate == nil || len(read.Aggregate.Measures) != 2 ||
				read.Aggregate.Measures[0] != (client.IcebergMeasure{Op: "count_rows", Alias: "n"}) || read.Aggregate.Measures[1].Op != "count_value" || *read.Aggregate.Measures[1].Field != field ||
				read.Filter.Groups[0].Terms[0].Op != "not_null" {
				t.Fatalf("aggregate lease lost its sealed shape: %v", err)
			}
			deny(tenant, "addp-duckdb", ref)
		})
		duckLease := func(projected client.IcebergReadIntent, capacity uint) *client.IcebergRuntimeRead {
			t.Helper()
			projected.RuntimeEngineID, projected.UserCredential = runtime.ID, ""
			projected.Develop = &client.DevelopQueryReadRequest{ExecutionID: projected.ExecutionID}
			ref, err := broker.Issue(t.Context(), tenant, "addp-develop", projected)
			if err != nil {
				t.Fatal(err)
			}
			redeem := client.IcebergReadRedemption{IcebergReadReference: *ref, OwnerClientID: "addp-develop", SupportsAggregation: true, MaxGroupKeys: client.IcebergMaxGroupKeys, SupportsFieldSelection: capacity > 0 || projected.Filter != nil, MaxFilterGroups: capacity}
			if projected.Aggregate != nil && projected.Aggregate.DecimalStats != "" {
				redeem.DecimalStats = client.IcebergDecimalStatsV1
			} else {
				redeem.IntegerStats = client.IcebergIntegerStatsV1
			}
			if capacity == 0 || projected.Filter != nil && uint(len(projected.Filter.Groups)) > capacity {
				deny(tenant, "addp-duckdb", redeem)
				return nil
			}
			result, err := broker.Redeem(t.Context(), tenant, "addp-duckdb", redeem)
			if err != nil || result.ExplicitProjection != projected.ExplicitProjection || (result.Aggregate == nil) != (projected.Aggregate == nil) || !slices.Equal(result.FieldSelection, projected.FieldSelection) {
				t.Fatalf("projected lease: %v", err)
			}
			return result
		}
		projected := intent
		projected.SourceFields, projected.ExplicitProjection = intent.FieldSelection, true
		projected.FieldSelection = slices.Clone(intent.FieldSelection)
		projected.FieldSelection[0].Alias = "key"
		duckLease(projected, 0)
		duckLease(projected, 1)
		if readerFile == "" {
			return
		}
		writeRead := func(path string, read any) {
			t.Helper()
			if path == "" {
				return
			}
			raw, err := json.Marshal(read)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
		writeRead(os.Getenv("ADDP_ICEBERG_LEASE_FILE"), read)
		spark := engine("spark_workflow", true, models.ConnectionInfo{"host": "localhost", "port": 8098})
		intent.RuntimeEngineID, intent.ExecutionID, intent.UserCredential = spark.ID, uuid.NewString(), ""
		intent.Develop = &client.DevelopQueryReadRequest{ExecutionID: intent.ExecutionID, AuthorizationID: "27", EngineID: "13", EngineVersion: "5"}
		sparkLease := func(version *plugin.IcebergReadVersion) *client.IcebergRuntimeRead {
			t.Helper()
			intent.Version = version
			reference, err := broker.Issue(t.Context(), tenant, "addp-develop", intent)
			if err != nil {
				t.Fatal(err)
			}
			redeem := client.IcebergReadRedemption{IcebergReadReference: *reference, OwnerClientID: "addp-develop", SupportsAggregation: true, MaxGroupKeys: client.IcebergMaxGroupKeys, SupportsFieldSelection: true, MaxFilterGroups: client.IcebergMaxFilterGroups}
			if intent.Aggregate != nil && intent.Aggregate.DecimalStats != "" {
				redeem.DecimalStats = client.IcebergDecimalStatsV1
			} else {
				redeem.IntegerStats = client.IcebergIntegerStatsV1
			}
			deny(tenant, "addp-duckdb", redeem)
			read, err := broker.Redeem(t.Context(), tenant, "addp-spark", redeem)
			if err != nil || read.TargetEngineID != "13" || read.TargetVersion != "5" || read.TableUUID != intent.TableUUID || (version != nil && read.Version != *version) {
				t.Fatalf("Spark redemption failed: %v", err)
			}
			// The isolated executor addresses the same fixture on its private network.
			read.Endpoint = "minio:9000"
			return read
		}
		latest := sparkLease(nil)
		if file := os.Getenv("ADDP_ICEBERG_LEASE_FILE"); file != "" {
			var empty struct{ Metadata string }
			var first struct {
				DecimalUUID     string                    `json:"decimal_uuid"`
				DecimalVersion  plugin.IcebergReadVersion `json:"decimal_version"`
				ProjectionUUID  string                    `json:"projection_uuid"`
				StatsVersion    plugin.IcebergReadVersion `json:"stats_version"`
				LargeVersion    plugin.IcebergReadVersion `json:"large_version"`
				RenamedMetadata string                    `json:"renamed_metadata"`
				Metadata        string                    `json:"first_metadata"`
				Snapshot        int64                     `json:"first"`
			}
			initial, err := os.ReadFile(filepath.Join(filepath.Dir(file), "table.json"))
			if err != nil || json.Unmarshal(initial, &empty) != nil || json.Unmarshal([]byte(os.Getenv("ADDP_ICEBERG_READ_RECEIPT")), &first) != nil || first.Snapshot <= 0 {
				t.Fatal("missing snapshot fixture")
			}
			leases := map[string]*client.IcebergRuntimeRead{
				"current": latest,
				"first":   sparkLease(&plugin.IcebergReadVersion{MetadataLocation: first.Metadata, SnapshotID: first.Snapshot}),
				"empty":   sparkLease(&plugin.IcebergReadVersion{MetadataLocation: empty.Metadata, SnapshotID: -1}),
			}
			intent.ExplicitProjection, intent.SourceFields, intent.FieldSelection = true, projected.SourceFields, projected.FieldSelection
			leases["alias_first"] = sparkLease(&leases["first"].Version)
			leases["alias_empty"] = sparkLease(&leases["empty"].Version)
			leases["alias_renamed"] = sparkLease(&plugin.IcebergReadVersion{MetadataLocation: first.RenamedMetadata, SnapshotID: first.Snapshot})
			aliasIntent := intent
			intent.TableUUID = first.DecimalUUID
			intent.Target.Segments = slices.Clone(intent.Target.Segments)
			intent.Target.Segments[2].Name = "decimal_stats"
			intent.Protection.ItemFingerprint, err = authorizationfacts.PrimaryCandidateFingerprint(intent.Target)
			if err != nil {
				t.Fatal(err)
			}
			intent.FieldSelection = []datatype.IcebergReadField{{TableUUID: intent.TableUUID, FieldID: 1, Name: "kind", Type: datatype.FieldTypeString, Nullable: true}}
			for i, column := range []struct {
				name  string
				scale int
			}{{"amount", 2}, {"whole", 0}, {"tiny", 18}} {
				intent.FieldSelection = append(intent.FieldSelection, datatype.IcebergReadField{
					TableUUID: intent.TableUUID, FieldID: i + 2, Name: column.name, Type: datatype.FieldTypeDecimal, Nullable: true,
					Decimal: datatype.IcebergDecimal{Precision: 19, Scale: column.scale},
				})
			}
			intent.SourceFields = slices.Clone(intent.FieldSelection)
			// Simulate Meta and Develop agreeing on an obsolete p or s. The live
			// Catalog schema must independently block redemption before handoff.
			for _, d := range []datatype.IcebergDecimal{{Precision: 18, Scale: 2}, {Precision: 19, Scale: 1}} {
				stale := intent
				stale.Version = &first.DecimalVersion
				stale.SourceFields = slices.Clone(intent.SourceFields)
				stale.SourceFields[1].Decimal = d
				stale.FieldSelection = slices.Clone(stale.SourceFields)
				ref, err := broker.Issue(t.Context(), tenant, "addp-develop", stale)
				if err != nil {
					t.Fatal(err)
				}
				redeem := client.IcebergReadRedemption{IcebergReadReference: *ref, OwnerClientID: "addp-develop", SupportsFieldSelection: true}
				if read, err := broker.Redeem(t.Context(), tenant, "addp-spark", redeem); read != nil || !errors.Is(err, commonapi.ErrConflict) {
					t.Fatalf("stale Decimal reached runtime: %v", err)
				}
			}
			leases["decimal"] = sparkLease(&first.DecimalVersion)
			writeRead(filepath.Join(filepath.Dir(file), "decimal-lease.json"), duckLease(intent, 1))
			// Keep Decimal GROUP BY in the native prototype only. Develop does not
			// receive this intent yet, while System still seals the key identity,
			// Decimal capability and snapshot before either runtime can redeem it.
			decimalGroup := intent
			decimalGroup.Aggregate = &client.IcebergAggregate{
				DecimalStats: client.IcebergDecimalStatsV1,
				Keys:         client.IcebergGroupKeys{intent.SourceFields[0]},
				Measures: []client.IcebergMeasure{
					{Op: "sum", Field: &intent.SourceFields[1], Alias: "total"},
					{Op: "avg", Field: &intent.SourceFields[1], Alias: "mean"},
				},
			}
			decimalGroup.GroupLimit, decimalGroup.Filter = 4, nil
			decimalGroup.FieldSelection, decimalGroup.ExplicitProjection = nil, false
			intent = decimalGroup
			groupRef, err := broker.Issue(t.Context(), tenant, "addp-develop", decimalGroup)
			if err != nil {
				t.Fatal(err)
			}
			groupDenied := client.IcebergReadRedemption{IcebergReadReference: *groupRef, OwnerClientID: "addp-develop", SupportsAggregation: true, MaxGroupKeys: 1, DecimalStats: client.IcebergDecimalStatsV1}
			decision.denied = true
			deny(tenant, "addp-spark", groupDenied)
			decision.denied = false
			groupRef, err = broker.Issue(t.Context(), tenant, "addp-develop", decimalGroup)
			if err != nil {
				t.Fatal(err)
			}
			groupDenied.IcebergReadReference = *groupRef
			if read, err := broker.Redeem(t.Context(), tenant, "addp-spark", groupDenied); err != nil || read.Aggregate == nil || read.Aggregate.DecimalStats != client.IcebergDecimalStatsV1 || len(read.Aggregate.Keys) != 1 || read.Aggregate.Keys[0].FieldID != 1 {
				t.Fatalf("Decimal grouping handoff failed: err=%v read=%+v source=%+v schema=%+v aggregate=%+v develop=%+v protection=%+v", err, read, decimalGroup.SourceFields, decimalGroup.SourceSchema(), decimalGroup.Aggregate, decimalGroup.Develop, decimalGroup.Protection)
			}
			intent = aliasIntent
			writeRead(filepath.Join(filepath.Dir(file), "decimal-group-lease.json"), duckLease(decimalGroup, client.IcebergMaxFilterGroups))
			intent.TableUUID = first.ProjectionUUID
			intent.Target.Segments = slices.Clone(intent.Target.Segments)
			intent.Target.Segments[2].Name = "projections"
			intent.Protection.ItemFingerprint, err = authorizationfacts.PrimaryCandidateFingerprint(intent.Target)
			if err != nil {
				t.Fatal(err)
			}
			intent.SourceFields = nil
			for i, name := range []string{"station", "quality", "private"} {
				intent.SourceFields = append(intent.SourceFields, datatype.IcebergReadField{TableUUID: intent.TableUUID, FieldID: i + 1, Name: name, Type: datatype.FieldTypeString, Nullable: true})
			}
			intent.FieldSelection = []datatype.IcebergReadField{intent.SourceFields[1], intent.SourceFields[0]}
			intent.FieldSelection[0].Alias, intent.FieldSelection[1].Alias = "metric", "site"
			intent.SourceFields = append(intent.SourceFields, datatype.IcebergReadField{TableUUID: intent.TableUUID, FieldID: 4, Name: "reading", Type: datatype.FieldTypeBigInt, Nullable: true})
			leases["projection"] = sparkLease(nil)
			writeRead(filepath.Join(filepath.Dir(file), "projection-lease.json"), duckLease(intent, 1))
			intent.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{{Field: intent.SourceFields[3], Terms: []client.IcebergTerm{
				{Op: "ge", Value: &plan.Literal{Type: datatype.FieldTypeBigInt, Text: "9007199254740993"}},
				{Op: "lt", Value: &plan.Literal{Type: datatype.FieldTypeBigInt, Text: "9007199254740995"}},
			}}}}
			duckLease(intent, 0)
			leases["filtered"] = sparkLease(nil)
			writeRead(filepath.Join(filepath.Dir(file), "filtered-lease.json"), duckLease(intent, 1))
			// Each bound and the second hidden field excludes a different row.
			intent.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{
				{Field: intent.SourceFields[3], Terms: []client.IcebergTerm{
					{Op: "ge", Value: &plan.Literal{Type: datatype.FieldTypeBigInt, Text: "9007199254740992"}},
					{Op: "lt", Value: &plan.Literal{Type: datatype.FieldTypeBigInt, Text: "9007199254740996"}},
				}},
				{Field: intent.SourceFields[2], Terms: []client.IcebergTerm{
					{Op: "ne", Value: &plan.Literal{Type: datatype.FieldTypeString, Text: "hidden-A"}},
				}},
			}}
			duckLease(intent, 1) // single-group consumer must be rejected
			for _, key := range []string{"and", "reversed"} {
				if key == "reversed" {
					slices.Reverse(intent.Filter.Groups)
				}
				leases[key] = sparkLease(&leases["projection"].Version)
				writeRead(filepath.Join(filepath.Dir(file), key+"-lease.json"), duckLease(intent, client.IcebergMaxFilterGroups))
			}
			detail := intent
			reading := intent.SourceFields[3]
			intent.ExplicitProjection, intent.FieldSelection = false, nil
			intent.Aggregate = &client.IcebergAggregate{Measures: []client.IcebergMeasure{
				{Op: "count_rows", Alias: "n"}, {Op: "count_value", Field: &reading, Alias: "observed"},
				{Op: "min", Field: &reading, Alias: "lo"}, {Op: "max", Field: &reading, Alias: "hi"},
			}}
			// Exercise independent capacities before handing the same scope to both drivers.
			t.Run("sealed grouping scope", func(t *testing.T) {
				grouped := intent
				grouped.Version = &leases["projection"].Version
				grouped.GroupLimit = 37
				plan := *intent.Aggregate
				plan.Keys = client.IcebergGroupKeys{intent.SourceFields[1], intent.SourceFields[0]}
				grouped.Aggregate = &plan
				issue := func(keys, filters uint) client.IcebergReadRedemption {
					t.Helper()
					ref, err := broker.Issue(t.Context(), tenant, "addp-develop", grouped)
					if err != nil {
						t.Fatal(err)
					}
					return client.IcebergReadRedemption{IcebergReadReference: *ref, OwnerClientID: "addp-develop", SupportsAggregation: true, MaxGroupKeys: keys, MaxFilterGroups: filters}
				}
				deny(tenant, "addp-spark", issue(0, 2))
				deny(tenant, "addp-spark", issue(1, 2))
				deny(tenant, "addp-spark", issue(2, 1))
				noAggregation := issue(2, 2)
				noAggregation.SupportsAggregation = false
				deny(tenant, "addp-spark", noAggregation)
				revoked := issue(2, 2)
				decision.denied = true
				deny(tenant, "addp-spark", revoked)
				decision.denied = false
				ref := issue(2, 2)
				deny(tenant+1, "addp-spark", ref)
				deny(tenant, "addp-duckdb", ref)
				grouped.GroupLimit = 100
				grouped.Aggregate = nil
				grouped.Filter = nil
				read, err := broker.Redeem(t.Context(), tenant, "addp-spark", ref)
				if err != nil || read.GroupLimit != 37 || read.Version != *grouped.Version || read.FieldSelection != nil || !reflect.DeepEqual(read.Aggregate, &plan) || !reflect.DeepEqual(read.Filter, intent.Filter) {
					t.Fatalf("lost frozen grouping, measures, filters or snapshot: %v", err)
				}
				deny(tenant, "addp-spark", ref)
			})
			for _, key := range []string{"aggregate_and", "aggregate_all", "aggregate_large", "aggregate_null", "aggregate_empty"} {
				version := &leases["projection"].Version
				switch key {
				case "aggregate_all":
					intent.Filter = nil
				case "aggregate_large":
					version = &first.LargeVersion
				case "aggregate_null":
					intent.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{{Field: reading, Terms: []client.IcebergTerm{{Op: "is_null"}}}}}
				case "aggregate_empty":
					intent.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{{Field: reading, Terms: []client.IcebergTerm{{Op: "eq", Value: &plan.Literal{Type: datatype.FieldTypeBigInt, Text: "0"}}}}}}
				}
				leases[key] = sparkLease(version)
				writeRead(filepath.Join(filepath.Dir(file), key+"-lease.json"), duckLease(intent, client.IcebergMaxFilterGroups))
			}
			station, quality := intent.SourceFields[0], intent.SourceFields[1]
			for _, tc := range []struct {
				name   string
				keys   client.IcebergGroupKeys
				limit  int
				prior  bool
				filter *client.IcebergFilter
			}{
				{"single", client.IcebergGroupKeys{quality}, 3, false, nil},
				{"overflow", client.IcebergGroupKeys{quality}, 2, false, nil},
				{"multi", client.IcebergGroupKeys{quality, station}, 7, false, nil},
				{"and", client.IcebergGroupKeys{quality, station}, 2, false, detail.Filter},
				{"empty", client.IcebergGroupKeys{quality, station}, 1, false, intent.Filter},
				{"large", client.IcebergGroupKeys{station, quality}, 1, true, nil},
				{"integer", client.IcebergGroupKeys{reading}, 7, false, nil},
			} {
				version := &leases["projection"].Version
				if tc.prior {
					version = &first.LargeVersion
				}
				intent.Aggregate.Keys, intent.GroupLimit, intent.Filter = tc.keys, tc.limit, tc.filter
				key := "group_" + tc.name
				leases[key] = sparkLease(version)
				writeRead(filepath.Join(filepath.Dir(file), key+"-lease.json"), duckLease(intent, client.IcebergMaxFilterGroups))
			}
			intent.Aggregate = &client.IcebergAggregate{
				IntegerStats: client.IcebergIntegerStatsV1,
				Keys:         client.IcebergGroupKeys{station},
				Measures:     []client.IcebergMeasure{{Op: "sum", Field: &reading, Alias: "total"}, {Op: "avg", Field: &reading, Alias: "mean"}},
			}
			intent.GroupLimit, intent.Filter, intent.Version = 12, nil, &first.StatsVersion
			t.Run("integer stats capability", func(t *testing.T) {
				for _, rule := range []string{"", "unknown", client.IcebergIntegerStatsV1} {
					ref, err := broker.Issue(t.Context(), tenant, "addp-develop", intent)
					if err != nil {
						t.Fatal(err)
					}
					redemption := client.IcebergReadRedemption{IcebergReadReference: *ref, OwnerClientID: "addp-develop", SupportsAggregation: true, MaxGroupKeys: 1, IntegerStats: rule}
					decision.denied = rule == client.IcebergIntegerStatsV1
					deny(tenant, "addp-spark", redemption)
					decision.denied = false
					redemption.IntegerStats = client.IcebergIntegerStatsV1
					deny(tenant, "addp-spark", redemption)
				}
			})
			for key, version := range map[string]*plugin.IcebergReadVersion{"stats": &first.StatsVersion, "stats_large": &first.LargeVersion} {
				leases[key] = sparkLease(version)
				duck := duckLease(intent, client.IcebergMaxFilterGroups)
				if duck.Version != *version || !reflect.DeepEqual(duck.Aggregate, intent.Aggregate) || !reflect.DeepEqual(leases[key].Aggregate, intent.Aggregate) {
					t.Fatal("numeric contract or version changed")
				}
				writeRead(filepath.Join(filepath.Dir(file), key+"-lease.json"), duck)
			}
			// Mixed statistics keep the same ordered aggregate and hidden filter proofs.
			intent.Aggregate.Measures = append(intent.Aggregate.Measures, client.IcebergMeasure{Op: "count_value", Field: &reading, Alias: "observed"})
			for _, key := range []string{"aggregate_and", "aggregate_empty", "aggregate_null", "group_and", "group_empty", "group_overflow"} {
				old := leases[key]
				intent.Aggregate.Keys, intent.GroupLimit, intent.Filter = old.Aggregate.Keys, old.GroupLimit, old.Filter
				leases["numeric_"+key] = sparkLease(&old.Version)
				writeRead(filepath.Join(filepath.Dir(file), "numeric_"+key+"-lease.json"), duckLease(intent, client.IcebergMaxFilterGroups))
			}
			intent = detail
			writeRead(filepath.Join(filepath.Dir(file), "spark-lease.json"), leases)
			expected, err := json.Marshal(intent.Filter)
			if err != nil {
				t.Fatal(err)
			}
			reference, err := broker.Issue(t.Context(), tenant, "addp-develop", intent)
			if err != nil {
				t.Fatal(err)
			}
			redeem := client.IcebergReadRedemption{IcebergReadReference: *reference, OwnerClientID: "addp-develop", SupportsFieldSelection: true, MaxFilterGroups: 2}
			intent.Filter.Groups[1].Terms[0].Value.Text = "0"
			result, err := broker.Redeem(t.Context(), tenant, "addp-spark", redeem)
			if err != nil {
				t.Fatal(err)
			}
			actual, err := json.Marshal(result.Filter)
			if err != nil || !bytes.Equal(actual, expected) {
				t.Fatal("lost or changed a sealed filter group")
			}
			deny(tenant, "addp-spark", redeem)
		}
	}
}
