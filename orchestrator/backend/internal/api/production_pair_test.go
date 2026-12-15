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

	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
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
	run := func(o *orch.Orchestration, want int64, denial string) {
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
		checkpoint(fmt.Sprintf("run %s %s %d %s", parent.ExecutionID, child, want, denial))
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
			if frozen.Release.TaskID != o.ID || frozen.Release.Number != release || frozen.Release.Revision != want || pin.TaskType != kind || pin.TaskID != 42 || pin.Number != want || pin.Revision != want {
				t.Fatal("historical production plan changed")
			}
		})
		finished, err := svc.GetExecutionByExecutionID(ctx, parent.ExecutionID, 7)
		must(err)
		if finished.Status != status {
			t.Fatalf("flow %d status=%s want %s", o.ID, finished.Status, status)
		}
		t.Logf("flow %d release #%d pinned %s V%d: %s (%s)", o.ID, release, kind, want, status, denial)
	}
	checkpoint("save-v2")
	run(a, 1, "allow")
	run(b, 1, "allow")
	checkpoint("publish-v2")
	run(b, 1, "allow")
	publish(b, 2)
	impacts, err := repo.Impacts(ctx, 7, "develop", 42)
	must(err)
	if len(impacts) != 2 || impacts[0].ID != a.ID || impacts[0].TargetNumber != 1 || impacts[1].ID != b.ID || impacts[1].TargetNumber != 2 {
		t.Fatal("selective upgrade drifted", impacts)
	}
	run(a, 1, "allow")
	run(b, 2, "allow")
	run(b, 2, "read")

	checkpoint("rollback")
	run(a, 1, "allow")
	run(b, 2, "allow")
	activate(a, "pause")
	activate(b, "offline")
	impacts, err = repo.Impacts(ctx, 7, "develop", 42)
	must(err)
	if len(impacts) != 1 || impacts[0].Enabled || impacts[0].ID != a.ID || !a.Online || a.NextRunAt != nil || a.AuthorizationRef != nil {
		t.Fatal("pause dropped dependency or retained schedule")
	}
	checkpoint("blocked")
	activate(a, "offline")
	checkpoint("withdraw")
	for _, verify := range history {
		verify()
	}
}
