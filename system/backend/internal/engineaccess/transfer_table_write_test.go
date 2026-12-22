package engineaccess

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/postgresql"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
)

type transferWriteProbe struct {
	*writeProof
	digest string
}

func (v transferWriteProbe) ObserveTransferTable(ctx context.Context, tenant int64, path plugin.EngineCatalogPath, boundary string) (int64, string, string, error) {
	version, hash, err := v.VerifyTableWriteTarget(ctx, tenant, path, boundary)
	return version, hash, v.digest, err
}

func TestTransferWriteActions(t *testing.T) {
	for _, test := range []struct {
		mode          string
		existing      bool
		parent, table string
		allowed       bool
	}{
		{"append", false, "create", "", false}, {"append", false, "insert", "", false}, {"append", false, "insert create", "", true},
		{"append", true, "", "insert", true}, {"existing", false, "insert create", "", false},
		{"replace", true, "create", "drop insert", false}, {"replace", true, "create insert", "insert", false},
		{"replace", true, "create insert", "drop", true}, {"replace", false, "create insert", "", true},
		{"upsert", true, "", "insert", false}, {"upsert", true, "", "insert update", true},
		{"upsert", false, "create insert", "", false}, {"upsert", false, "create insert update", "", true},
	} {
		t.Run(fmt.Sprint(test), func(t *testing.T) {
			now := time.Now()
			expiry := now.Add(time.Second)
			rows := func(actions string) (rows []SourceGrantRelation) {
				for _, action := range strings.Fields(actions) {
					rows = append(rows, SourceGrantRelation{Action: action, Inspection: &SourceGrantInspection{Sources: []SourceGrantInspectionSource{{RequestID: uuid.New(), ExpiresAt: &expiry}}}})
				}
				return
			}
			until := now.Add(time.Minute)
			plan := client.TransferWritePlan{Mode: test.mode}
			if test.existing {
				plan.OriginalDigest = "physical"
			}
			parent, table := rows(test.parent), rows(test.table)
			err := selectTransferWrites(&plan, nil, parent, table, &until)
			if (err == nil) != test.allowed {
				t.Fatal(err)
			}
			if !test.allowed {
				return
			}
			if !until.Equal(expiry) {
				t.Fatal("grant expiry ignored")
			}
			next := plan
			if err := selectTransferWrites(&next, &plan, parent, table, &until); err != nil {
				t.Fatal(err)
			}
			if err := selectTransferWrites(&next, &plan, rows(test.parent), rows(test.table), &until); !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatal("silently switched to a new grant")
			}
		})
	}
}

// The disposable PG fixture shares one physical table between the real
// provider and IAM revocation. Only the engine registry and grant boundary
// are supplied by the existing production receipt fixture.
func exerciseTransferWriteLease(t *testing.T, db *gorm.DB, s *Service, actor Actor, receipt client.TransferProductionReceipt, proof *writeProof) func() {
	t.Helper()
	ctx := t.Context()
	if err := s.ConfigureTransferWrite([]byte(strings.Repeat("x", 32))); err != nil {
		t.Fatal(err)
	}
	u := receipt.UserOrigin
	src := receipt.SourceReadSet.Paths[0]
	path := receipt.Target
	ns, table := path.Segments[1].Name, path.Segments[2].Name
	if ns != "production" || !strings.HasPrefix(table, "new_") {
		t.Fatal("unexpected isolated target")
	}
	schema := pgx.Identifier{ns}.Sanitize()
	name := pgx.Identifier{ns, table}.Sanitize()
	if err := db.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP TABLE IF EXISTS " + name).Error; err != nil {
			t.Error(err)
		}
		if err := db.Exec("DROP SCHEMA " + schema).Error; err != nil {
			t.Error(err)
		}
	})
	if err := db.Exec("CREATE TABLE " + name + " (id bigint PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	var native string
	if err := db.Raw(`SELECT concat_ws('/',(pg_control_system()).system_identifier,d.oid,n.oid,c.oid)
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace JOIN pg_database d ON d.datname=current_database()
 WHERE n.nspname=? AND c.relname=?`, ns, table).Row().Scan(&native); err != nil {
		t.Fatal(err)
	}
	s.WithIndependentTargetVerifier(transferWriteProbe{proof, fmt.Sprintf("%x", sha256.Sum256([]byte(native)))})
	until := time.Now().Add(25 * time.Second)
	req := client.TransferTableWriteRequest{Target: path, EngineVersion: receipt.TargetEngineVersion, ExecutionID: uuid.NewString(), Attempt: 1, LeaseToken: uuid.NewString()}
	run := execution.TaskExecution{
		TenantID: int(actor.TenantID), ExecutionID: req.ExecutionID, Module: execution.ModuleTransfer, TaskType: execution.TaskTypeSync, Source: execution.ModuleTransfer, SourceTaskID: execution.NewSourceTaskIDFromUint(1),
		Status: "pending", TriggerType: "manual", ExecutionBoundary: "bounded",
		ActorPrincipalID: &u.PrincipalID, ActorTenantMembershipID: &u.TenantMembershipID, IssuedAuthorizationVersion: &u.AuthorizationVersion,
		ExecutionConfig: models.JSONMap{
			"source": map[string]any{"representation": "native", "locator": fmt.Sprintf("addp://engine/%d/path/%s/%s?type=table", src.EngineID, src.Segments[1].Name, src.Segments[2].Name)},
			"target": map[string]any{"representation": "native", "name": path.Segments[2].Name, "parent_locator": fmt.Sprintf("addp://engine/%d/path/%s?type=schema", path.EngineID, path.Segments[1].Name), "policy": map[string]any{"apply_mode": "append"}}, "load": map[string]any{"mode": "snapshot"}},
	}
	if err := db.Create(&run).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Where("tenant_id=? AND execution_id=?", actor.TenantID, run.ExecutionID).Delete(&execution.TaskExecution{}).Error; err != nil {
			t.Error(err)
		}
	})
	pending := client.TransferTableWriteRequest{Preflight: true, ExecutionID: req.ExecutionID, Target: path, EngineVersion: req.EngineVersion}
	admit, err := s.CheckTransferTableWrite(ctx, actor, pending)
	if err != nil || admit == nil || admit.ObservedAt.IsZero() || !admit.ExpiresAt.After(admit.ObservedAt) || admit.ObservationTag != "" || admit.Plan.Mode != "" || admit.Plan.Grants != nil {
		t.Fatal("pending admission must return only a time window", err)
	}
	mixed := req
	mixed.Preflight = true
	for _, bad := range []client.TransferTableWriteRequest{mixed, req} {
		if got, err := s.CheckTransferTableWrite(ctx, actor, bad); err == nil || got != nil {
			t.Fatal("pending accepted running lease")
		}
	}
	if err := db.Model(&run).Updates(map[string]any{"status": "running", "attempt": 1, "lease_token": req.LeaseToken, "lease_expires_at": until}).Error; err != nil {
		t.Fatal(err)
	}
	if got, err := s.CheckTransferTableWrite(ctx, actor, pending); err == nil || got != nil {
		t.Fatal("running attempt accepted preflight")
	}
	decision, err := s.CheckTransferTableWrite(ctx, actor, req)
	if err != nil || decision.Plan.Grants["insert"] == "" || decision.ExpiresAt.After(until.Add(time.Microsecond)) {
		t.Fatal("initial authorization", err)
	}
	req.Original = &decision.Plan
	req.ObservationTag = decision.ObservationTag
	if _, err := s.CheckTransferTableWrite(ctx, actor, req); err != nil {
		t.Fatal("renew", err)
	}
	for _, bad := range []string{"lease", "target", "version", "attempt", "tag", "digest"} {
		other := req
		switch bad {
		case "target":
			other.Target = plugin.TabularItemPath(path.EngineID, "schema", "other", path.Segments[2].Name)
		case "lease":
			other.LeaseToken = uuid.NewString()
		case "version":
			other.EngineVersion++
		case "tag":
			other.ObservationTag = ""
		case "digest":
			copyPlan := *req.Original
			copyPlan.OriginalDigest = strings.Repeat("c", 64)
			other.Original = &copyPlan
		case "attempt":
			other.Attempt++
		}
		if got, err := s.CheckTransferTableWrite(ctx, actor, other); err == nil || got != nil {
			t.Fatal("invalid", bad)
		}
	}
	checkRollback := openRevocableInsert(t, db, s, actor, req, decision, name, 1)
	return func() {
		defer s.WithIndependentTargetVerifier(proof)
		checkRollback()
		if got, err := s.CheckTransferTableWrite(ctx, actor, req); !errors.Is(err, commonapi.ErrForbidden) || got != nil {
			t.Fatal("revoked grant accepted", err)
		}
		req.Original = nil
		req.ObservationTag = ""
		if _, err := s.CheckTransferTableWrite(ctx, actor, req); err != nil {
			t.Fatal("fresh decision must see independent grant", err)
		}
	}
}

func openRevocableInsert(t *testing.T, db *gorm.DB, s *Service, actor Actor, req client.TransferTableWriteRequest, decision *client.TransferWriteDecision, name string, key int64) func() {
	t.Helper()
	ctx := t.Context()
	cfg, err := pgx.ParseConfig(os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN"))
	if err != nil {
		t.Fatal("invalid isolated PostgreSQL config")
	}
	conn := plugin.ConnectionInfo{"host": cfg.Host, "port": int(cfg.Port), "user": cfg.User, "password": cfg.Password, "database": cfg.Database, "sslmode": "disable"}
	guarded := plugin.WithBoundedWrite(ctx, &plugin.BoundedWrite{Target: req.Target, Version: req.EngineVersion, Mode: decision.Plan.Mode, OriginalDigest: decision.Plan.OriginalDigest, Recheck: func(ctx context.Context) error {
		_, err := s.CheckTransferTableWrite(ctx, actor, req)
		return err
	}})
	provider := &postgresql.PostgreSQLPlugin{}
	writer, err := provider.OpenTableWriteSession(guarded, conn, req.Target, plugin.TableWriteSessionOptions{Method: "insert", Fields: []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeBigInt}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Abort(context.Background()) })
	if err := writer.WriteBatch(guarded, &plugin.BatchData{Rows: []map[string]any{{"id": key}}}); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := writer.Close(guarded); !errors.Is(err, commonapi.ErrForbidden) || writer.(plugin.CommitMarkerProvider).CommitMarker() != nil {
			t.Fatal("revoked transaction did not abort", err)
		}
		var n int
		if err := db.Raw("SELECT count(*) FROM " + name).Row().Scan(&n); err != nil || n != 0 {
			t.Fatal("revoked write committed", n, err)
		}
	}
}

func TestTransferStandaloneActorRevalidation(t *testing.T) {
	var cfg transferTableConfig
	cfg.Source.Representation = "native"
	ordinary := transferExecution{Source: execution.ModuleTransfer, TriggerType: execution.TriggerTypeManual}
	if !ordinary.revalidatesActor(cfg) {
		t.Fatal("manual transfer must recheck current grants")
	}
	ordinary.TriggerType = execution.TriggerTypeScheduled
	if !ordinary.revalidatesActor(cfg) {
		t.Fatal("scheduled transfer must recheck current grants")
	}
	id, until := int64(42), time.Now().Add(time.Hour)
	for name, mutate := range map[string]func(*transferExecution, *transferTableConfig){
		"parent":                  func(r *transferExecution, _ *transferTableConfig) { r.ParentExecutionID = uuid.NewString() },
		"orchestration":           func(r *transferExecution, _ *transferTableConfig) { r.Source = execution.ModuleOrchestrator },
		"event":                   func(r *transferExecution, _ *transferTableConfig) { r.TriggerType = execution.TriggerTypeEvent },
		"execution authorization": func(r *transferExecution, _ *transferTableConfig) { r.ExecutionAuthorizationID = &id },
		"authorization deadline":  func(r *transferExecution, _ *transferTableConfig) { r.AuthorizationExpiresAt = &until },
		"protected": func(_ *transferExecution, c *transferTableConfig) {
			c.Source.Protection = []json.RawMessage{json.RawMessage("{}")}
		},
		"encoded": func(_ *transferExecution, c *transferTableConfig) { c.Source.Representation = "encoded" },
	} {
		run, plan := ordinary, cfg
		mutate(&run, &plan)
		if run.revalidatesActor(plan) {
			t.Errorf("%s must remain version-bound", name)
		}
	}
}
