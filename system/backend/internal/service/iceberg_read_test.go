package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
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
	if !d.denied && owner == "addp-develop" && runtime == "addp-spark" && req.Develop != nil && req.Develop.ExecutionID == req.ExecutionID {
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
	storage := engine("minio", false, models.ConnectionInfo{"endpoint": os.Getenv("ADDP_ICEBERG_MINIO_ENDPOINT"), "use_ssl": false})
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
	catalog := engine("iceberg_rest", false, info)
	decision := &icebergTestDecision{deadline: time.Now().Add(20 * time.Minute)}
	broker := NewIcebergReadService(engines, store, decision)
	intent := client.IcebergReadIntent{ExecutionID: uuid.NewString(), RuntimeEngineID: runtime.ID, EngineVersion: catalog.Version, TableUUID: tableID, UserCredential: "private-original-credential", Target: plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: catalog.ID, Segments: []plugin.EngineCatalogSegment{{Term: "server", Kind: "server"}, {Term: "namespace", Kind: "namespace", Name: "science"}, {Term: "table", Kind: "table", Name: "observations"}}}}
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
	if readerFile != "" {
		ref = issue()
		read, err := broker.Redeem(t.Context(), tenant, "addp-duckdb", ref)
		if err != nil || read.TableUUID != tableID || read.SessionToken == "" || read.ExpiresAt.After(decision.deadline) {
			t.Fatalf("isolated Polaris redemption failed: %v", err)
		}
		deny(tenant, "addp-duckdb", ref)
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
			redeem := client.IcebergReadRedemption{IcebergReadReference: *reference, OwnerClientID: "addp-develop"}
			deny(tenant, "addp-duckdb", redeem)
			read, err := broker.Redeem(t.Context(), tenant, "addp-spark", redeem)
			if err != nil || read.TargetEngineID != "13" || read.TargetVersion != "5" || read.TableUUID != tableID || (version != nil && read.Version != *version) {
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
				Metadata string `json:"first_metadata"`
				Snapshot int64  `json:"first"`
			}
			initial, err := os.ReadFile(filepath.Join(filepath.Dir(file), "table.json"))
			if err != nil || json.Unmarshal(initial, &empty) != nil || json.Unmarshal([]byte(os.Getenv("ADDP_ICEBERG_READ_RECEIPT")), &first) != nil || first.Snapshot <= 0 {
				t.Fatal("missing snapshot fixture")
			}
			writeRead(filepath.Join(filepath.Dir(file), "spark-lease.json"), map[string]*client.IcebergRuntimeRead{
				"current": latest,
				"first":   sparkLease(&plugin.IcebergReadVersion{MetadataLocation: first.Metadata, SnapshotID: first.Snapshot}),
				"empty":   sparkLease(&plugin.IcebergReadVersion{MetadataLocation: empty.Metadata, SnapshotID: -1}),
			})
		}
	}
}
