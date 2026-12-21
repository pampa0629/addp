package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/addp/common/modulelifecycle"
	orch "github.com/addp/orchestrator/internal/models"
	"github.com/addp/orchestrator/internal/repository"
	"github.com/addp/orchestrator/internal/service"
	"github.com/gin-gonic/gin"
)

// Run only as the Orchestrator half of the Develop PostgreSQL gate. The
// pipe orders user actions and worker ticks. Dispatch and observation must
// use the actual HTTP contract and the same durable Common execution store.
func TestProductionPairPeer(t *testing.T) {
	kind := os.Getenv("ADDP_PAIR_KIND")
	manual := kind == "workflow-write"
	if manual {
		kind = "workflow"
	}
	dir := os.Getenv("ADDP_PAIR_DIR")
	if dir == "" {
		t.Skip("run with make test-develop-postgres")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ack := bufio.NewScanner(os.Stdin)
	checkpoint := func(action string) {
		t.Helper()
		fmt.Println("CHECKPOINT", action)
		if !ack.Scan() || ack.Text() != "ok" {
			t.Fatalf("Develop stopped at %s", action)
		}
	}
	db := versionTestDB(t)
	must(db.Exec("ATTACH DATABASE ? AS common", dir+"/common.db").Error)
	must(repository.PrepareVersions(db))
	repo := repository.NewOrchestrationRepository(db)
	svc := service.NewExecutionService(db)
	ctx := t.Context()
	// The peer inherits the Develop test package working directory.
	data, err := os.ReadFile("../../../module-declaration.json")
	must(err)
	var manifest struct {
		Provider models.TaskProviderDeclaration `json:"task_provider"`
	}
	must(json.Unmarshal(data, &manifest))
	provider := taskProviderForAPITest("develop", os.Getenv("ADDP_PAIR_PROVIDER"))
	provider.TaskProviderDeclaration = manifest.Provider
	discovery := newTaskProviderSystemServerWithProvider(t, provider)
	defer discovery.Close()
	runner := service.NewExecutor(svc, newTaskProviderResolverForAPITest(discovery), apiServiceTokens("addp_at_orchestrator"))
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req client.TaskAuthorizationSubjectRequest
		if r.URL.Path != "/api/v1/system/auth/task-authorization-subjects" || r.Header.Get("Authorization") != "Bearer addp_at_fixture" || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(403)
			return
		}
		json.NewEncoder(w).Encode(client.TaskAuthorizationSubject{ID: "18", OwnerModule: req.OwnerModule, TaskType: req.TaskType, TaskRef: req.TaskRef, DefinitionHash: req.DefinitionHash, TenantID: "7", PrincipalID: "9", TenantMembershipID: "1", AuthorizationVersion: "1", AuthorizedAt: time.Now().UTC()})
	}))
	defer system.Close()
	h := OrchestrationHandler{orchRepo: repo, taskAuthorizationClient: client.NewSystemExecutionAuthorizationClient(system.URL, system.Client())}
	change := func(o *orch.Orchestration, cmd orch.VersionCommand) {
		t.Helper()
		cmd.Version = o.Version
		cmd.Message = "production pair"
		body, err := json.Marshal(cmd)
		must(err)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", bytes.NewReader(body))
		c.Request.Header.Set("Authorization", "Bearer addp_at_fixture")
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(o.ID)}}
		setTestAuthorizationContext(c, 7, 9)
		h.ChangeVersion(c)
		if manual {
			if w.Code != 409 {
				t.Fatalf("manual release pin status %d", w.Code)
			}
			return
		}
		if w.Code != 200 {
			t.Fatalf("flow %d %s status %d", o.ID, cmd.Action, w.Code)
		}
		current, err := repo.GetByIDAndTenant(o.ID, 7)
		must(err)
		*o = *current
	}
	activate := func(o *orch.Orchestration, action string) {
		t.Helper()
		history, err := repo.History(ctx, o, 0)
		must(err)
		latest := history.Revisions[0]
		n := o.ReleaseNumber
		if action == "publish" {
			n = latest.Number
		}
		change(o, orch.VersionCommand{Action: action, Number: n, Digest: latest.Digest})
	}
	publish := func(o *orch.Orchestration, n int64) {
		t.Helper()
		change(o, orch.VersionCommand{Action: "submit", Upgrade: map[string]int64{"read": n}})
		activate(o, "publish")
	}
	upgrade := func(o *orch.Orchestration, n, rev int64) {
		t.Helper()
		cmd := orch.UpgradeCommand{Action: "check", Version: o.Version, ReleaseNumber: o.ReleaseNumber, Module: "develop", TaskID: 42, Number: n, Revision: rev}
		for _, action := range []string{"check", "apply"} {
			cmd.Action = action
			data, err := json.Marshal(cmd)
			must(err)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/", bytes.NewReader(data))
			c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(o.ID)}}
			setTestAuthorizationContext(c, 7, 9)
			h.UpgradeRelease(c)
			if w.Code != 200 {
				t.Fatalf("%s upgrade: %d %s", action, w.Code, w.Body.String())
			}
			var result UpgradeResult
			must(json.Unmarshal(w.Body.Bytes(), &result))
			if len(result.Changes) != 1 || result.Changes[0].Number != n-1 {
				t.Fatal("wrong direct reference preview")
			}
			if action == "check" {
				if result.Release != nil || result.Version != o.Version {
					t.Fatal("check changed production")
				}
				cmd.Message = "selective upgrade"
				cmd.Digest = result.Digest
			} else if result.Release == nil || result.Release.Digest != cmd.Digest || result.Version != o.Version+1 || result.Release.Number != n {
				t.Fatal("incorrect upgrade receipt")
			}
		}
		current, err := repo.GetByIDAndTenant(o.ID, 7)
		must(err)
		*o = *current
	}
	a, b := &orch.Orchestration{Name: "daily", DraftEnabled: true, DraftSchedule: "0 3 * * *"}, &orch.Orchestration{Name: "review"}
	for _, o := range []*orch.Orchestration{a, b} {
		o.TenantID = 7
		o.Steps = orch.Steps{{ID: "read", Name: "read", Provider: "develop", TaskType: kind, TaskID: 42}}
		must(repo.Create(o))
		if manual {
			h, err := repo.History(ctx, o, 0)
			must(err)
			if len(h.Latest) != 0 {
				t.Fatal("manual release offered as upgrade")
			}
			change(o, orch.VersionCommand{Action: "submit", Upgrade: map[string]int64{"read": 1}})
			h, err = repo.History(ctx, o, 0)
			must(err)
			if len(h.Revisions) != 0 || len(h.Releases) != 0 {
				t.Fatal("rejected pin persisted")
			}
			checkpoint("manual-only")
			return
		}
		publish(o, 1)
	}
	var history []func()
	run := func(o *orch.Orchestration, target, revision int64, denial string) {
		t.Helper()
		parent, err := svc.RunProduction(ctx, o.ID, 7, o.ReleaseNumber, service.ExecutionActor{PrincipalID: 9, TenantMembershipID: 1, AuthorizationVersion: 1})
		must(err)
		item, lease, err := svc.ClaimNext(ctx, "pair", time.Minute)
		must(err)
		if item == nil || lease == nil || item.ExecutionID != parent.ExecutionID {
			t.Fatal("wrong orchestration claimed")
		}
		must(runner.Advance(ctx, *lease))
		dispatch, err := svc.OwnedExecution(ctx, *lease)
		must(err)
		results, err := json.Marshal(dispatch.Metadata["step_results"])
		must(err)
		var steps orch.StepResults
		must(json.Unmarshal(results, &steps))
		if steps["read"].Phase != "waiting" {
			t.Fatal("not waiting for Develop")
		}
		child, ok := steps["read"].Result["execution_id"].(string)
		if !ok || child == "" {
			t.Fatal("missing child receipt")
		}
		checkpoint(fmt.Sprintf("run %s %s %d %d %s", parent.ExecutionID, child, revision, target, denial))
		must(runner.Advance(ctx, *lease))
		status := "failed"
		if denial == "allow" {
			must(runner.Advance(ctx, *lease))
			status = "success"
		}
		// Re-read the original execution after both definitions have gone offline.
		release := o.ReleaseNumber
		history = append(history, func() {
			finished, err := svc.GetExecutionByExecutionID(ctx, parent.ExecutionID, 7)
			must(err)
			if finished.Status != status || finished.Attempt != 1 {
				t.Fatalf("parent status %s want %s", finished.Status, status)
			}
			data, err := json.Marshal(finished.ExecutionConfig["production"])
			must(err)
			var frozen execution.ProductionPlan
			must(json.Unmarshal(data, &frozen))
			pin := frozen.Steps["read"]
			if frozen.Release.TaskID != o.ID || frozen.Release.Number != release || frozen.Release.Revision != target || pin.TaskType != kind || pin.TaskID != 42 || pin.Number != target || pin.Revision != revision {
				t.Fatal("historical production plan changed")
			}
		})
		finished, err := svc.GetExecutionByExecutionID(ctx, parent.ExecutionID, 7)
		must(err)
		if finished.Status != status {
			t.Fatalf("flow %d status=%s want %s", o.ID, finished.Status, status)
		}
		t.Logf("flow %d release #%d pinned %s #%d / V%d: %s (%s)", o.ID, release, kind, target, revision, status, denial)
	}
	// Read the same tenant-scoped projection that the release panel consumes.
	impactsFor := func(tenant uint) []repository.Impact {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/production-dependencies/develop/42", nil)
		c.Params = gin.Params{{Key: "module", Value: "develop"}, {Key: "id", Value: "42"}}
		setTestAuthorizationContext(c, tenant, 9)
		h.Impacts(c)
		var rows []repository.Impact
		must(json.Unmarshal(w.Body.Bytes(), &rows))
		if w.Code != http.StatusOK || rows == nil {
			t.Fatal("missing impact response", w.Code)
		}
		return rows
	}
	checkpoint("save-v2")
	run(a, 1, 1, "allow")
	run(b, 1, 1, "allow")
	checkpoint("publish-v2")
	run(b, 1, 1, "allow")
	upgrade(b, 2, 2)
	impacts := impactsFor(7)
	if len(impacts) != 2 || impacts[0].ID != a.ID || impacts[0].TargetNumber != 1 || impacts[1].ID != b.ID || impacts[1].TargetNumber != 2 {
		t.Fatal("selective upgrade drifted", impacts)
	}
	run(a, 1, 1, "allow")
	run(b, 2, 2, "allow")
	run(b, 2, 2, "read")

	checkpoint("rollback")
	run(a, 1, 1, "allow")
	run(b, 2, 2, "allow")
	// A rollback is a new release even when it restores the original revision.
	for _, owner := range []*orch.Orchestration{a, b} {
		history, err := repo.History(ctx, owner, 0)
		must(err)
		if history.Latest["read"].Number != 3 || history.Latest["read"].Revision != 1 || history.Draft.Pins["read"].Number != owner.ReleaseNumber {
			t.Fatal("rollback replaced an existing pin or lost the upgrade candidate")
		}
	}
	upgrade(b, 3, 1)
	run(b, 3, 1, "allow")
	impacts = impactsFor(7)
	if len(impactsFor(8)) != 0 || len(impacts) != 2 ||
		impacts[0].ID != a.ID || impacts[0].TargetNumber != 1 || impacts[0].TargetRevision != 1 ||
		impacts[1].ID != b.ID || impacts[1].TargetNumber != 3 || impacts[1].TargetRevision != 1 {
		t.Fatal("incorrect release identity after rollback", impacts)
	}
	identity := authtest.NewTenantUserAuthContextServer(t, "7", map[string][]string{"Bearer reader": {"orchestrator.workflow.read"}, "Bearer limited": {"develop.task.read"}})
	defer identity.Close()
	reader := SetupRouter(repo, svc, nil, identity.URL, nil, nil, nil, modulelifecycle.NewStandalone("orchestrator"))
	for token, status := range map[string]int{"reader": 200, "limited": 403} {
		req := httptest.NewRequest("GET", fmt.Sprintf("/api/v1/orchestrator/orchestrations/%d/releases/3/health", b.ID), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		reader.ServeHTTP(out, req)
		if out.Code != status {
			t.Fatalf("release health status %d want %d", out.Code, status)
		}
		if status != 200 {
			continue
		}
		var health execution.ReleaseHealth
		must(json.Unmarshal(out.Body.Bytes(), &health))
		if health.Current == nil || health.Previous == nil || health.Current.First == nil || health.Previous.First == nil || len(health.Current.Recent) != 1 || health.Current.First.Status != "success" || len(health.Previous.Recent) != 3 || health.Previous.First.Status != "success" || health.Previous.Recent[1].Status != "failed" {
			t.Fatalf("incorrect historical runs: %+v", health.Previous)
		}
	}
	activate(a, "pause")
	activate(b, "offline")
	impacts = impactsFor(7)
	if len(impacts) != 1 || impacts[0].Enabled || impacts[0].ID != a.ID || !a.Online || a.NextRunAt != nil || a.AuthorizationRef != nil {
		t.Fatal("pause dropped dependency or retained schedule")
	}
	checkpoint("blocked")
	activate(a, "offline")
	if len(impactsFor(7)) != 0 {
		t.Fatal("offline owners still visible")
	}
	checkpoint("withdraw")
	for _, verify := range history {
		verify()
	}
}
