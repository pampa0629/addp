package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/orchestrator/internal/models"
	"github.com/addp/orchestrator/internal/repository"
	"github.com/gin-gonic/gin"
)

func TestScheduleRequiresFreshSubjectForPublishedVersion(t *testing.T) {
	db := versionTestDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Exec("ATTACH DATABASE ':memory:' AS common").Error)
	must(repository.PrepareVersions(db))
	must(execution.EnsureReleaseStore(db))
	repo := repository.NewOrchestrationRepository(db)
	task := models.Orchestration{TenantID: 7, Name: "daily", Steps: models.Steps{{ID: "read", Name: "read", Provider: "develop", TaskType: "query", TaskID: 5}}, DraftEnabled: true, DraftSchedule: "0 3 * * *"}
	must(repo.Create(&task))
	must(execution.ChangeProduction(db, 7, execution.ReleaseRef{Module: "develop", TaskType: "query", TaskID: 5, Number: 1, Revision: 1, Digest: strings.Repeat("b", 64)}, false, nil, nil))
	var calls atomic.Int32
	var wrongTenant atomic.Bool
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req client.TaskAuthorizationSubjectRequest
		if r.URL.Path != "/api/v1/system/auth/task-authorization-subjects" || r.Header.Get("Authorization") != "Bearer addp_at_fixture" || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("invalid authorization request")
			w.WriteHeader(400)
			return
		}
		tenant := "7"
		if wrongTenant.Load() {
			tenant = "8"
		}
		json.NewEncoder(w).Encode(client.TaskAuthorizationSubject{ID: fmt.Sprint(calls.Add(1)), OwnerModule: req.OwnerModule, TaskType: req.TaskType, TaskRef: req.TaskRef, DefinitionHash: req.DefinitionHash, TenantID: tenant, PrincipalID: "9", TenantMembershipID: "1", AuthorizationVersion: "1", AuthorizedAt: time.Now().UTC()})
	}))
	defer system.Close()
	h := OrchestrationHandler{orchRepo: repo, taskAuthorizationClient: client.NewSystemExecutionAuthorizationClient(system.URL, system.Client())}
	change := func(cmd models.VersionCommand, status int) {
		t.Helper()
		data, err := json.Marshal(cmd)
		must(err)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", bytes.NewReader(data))
		c.Request.Header.Set("Authorization", "Bearer addp_at_fixture")
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(task.ID)}}
		setTestAuthorizationContext(c, 7, 9)
		h.ChangeVersion(c)
		if w.Code != status {
			t.Fatalf("%s: status %d, want %d, %s", cmd.Action, w.Code, status, w.Body.String())
		}
		current, err := repo.GetByIDAndTenant(task.ID, 7)
		must(err)
		task = *current
	}
	change(models.VersionCommand{Action: "submit", Version: 1, Upgrade: map[string]int64{"read": 1}, Message: "review"}, 200)
	history, err := repo.History(t.Context(), &task, 0)
	must(err)
	if task.Enabled || task.NextRunAt != nil || calls.Load() != 0 {
		t.Fatal("draft activated schedule")
	}
	cmd := models.VersionCommand{Action: "publish", Version: 2, Number: 1, Message: "daily", Digest: history.Revisions[0].Digest}
	change(cmd, 200)
	if !task.Online || !task.Enabled || task.NextRunAt == nil || !task.NextRunAt.After(time.Now()) || task.AuthorizationRef == nil || *task.AuthorizationDefinitionHash != cmd.Digest {
		t.Fatal("missing schedule")
	}
	first := *task.AuthorizationRef
	change(cmd, 409)
	task.DraftSchedule = "0 7 * * *"
	must(repo.UpdateForTenant(&task))
	cmd.Version = task.Version
	cmd.Action = "pause"
	change(cmd, 200)
	if !task.Online || task.Enabled || task.NextRunAt != nil || task.AuthorizationRef != nil || calls.Load() != 1 {
		t.Fatal("pause retained grant or took production offline")
	}
	cmd.Version = task.Version
	t.Run("paused online references require workflow read", func(t *testing.T) {
		auth := authtest.NewTenantUserAuthContextServer(t, "7", map[string][]string{
			"Bearer task": {"develop.task.read"},
			"Bearer flow": {"orchestrator.workflow.read"},
		})
		defer auth.Close()
		router := SetupRouter(repo, nil, nil, auth.URL, nil, nil, nil, modulelifecycle.NewStandalone("orchestrator"))
		for _, tc := range []struct {
			token, target string
			status        int
		}{{"task", "develop/5", 403}, {"flow", "unknown/5", 400}, {"flow", "develop/0", 400}, {"flow", "develop/5", 200}} {
			req := httptest.NewRequest("GET", "/api/v1/orchestrator/production-dependencies/"+tc.target, nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("%s %s: %d, want %d", tc.token, tc.target, w.Code, tc.status)
			}
			if tc.status == 200 {
				var rows []repository.Impact
				if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].ID != task.ID || rows[0].Enabled || rows[0].ReleaseNumber != 2 || rows[0].TargetNumber != 1 {
					t.Fatalf("paused impact: %v %v", rows, err)
				}
			}
		}
	})
	cmd.Number = 2
	cmd.Action = "resume"
	wrongTenant.Store(true)
	change(cmd, 403)
	if task.Enabled || task.Version != cmd.Version {
		t.Fatal("wrong tenant activated schedule")
	}
	wrongTenant.Store(false)
	change(cmd, 200)
	if !task.Enabled || task.Schedule != "0 3 * * *" || task.DraftSchedule != "0 7 * * *" || task.AuthorizationRef == nil || *task.AuthorizationRef == first || calls.Load() != 3 {
		t.Fatal("resume used draft or prior authorization")
	}
}

func TestProductionInspectionExplainsBlockedStepsWithoutChangingDraft(t *testing.T) {
	db := versionTestDB(t)
	if err := repository.PrepareVersions(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS common").Error; err != nil {
		t.Fatal(err)
	}
	if err := execution.EnsureReleaseStore(db); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewOrchestrationRepository(db)
	task := &models.Orchestration{TenantID: 7, Name: "daily", Steps: models.Steps{
		{ID: "unbound", Provider: "develop", TaskType: "query", TaskID: 5},
		{ID: "overridden", Provider: "develop", TaskType: "workflow", TaskID: 7, Parameters: map[string]any{"limit": 3}},
		{ID: "other", Provider: "meta", TaskType: "scan", TaskID: 8},
	}}
	if err := repo.Create(task); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := repo.SaveVersion(ctx, task, 9, models.VersionCommand{Action: "submit", Version: task.Version, Message: "review"}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.InspectVersion(ctx, task, 1)
	if err != nil || got.Checks["unbound"] != "missing" || got.Checks["overridden"] != "parameters" || got.Checks["other"] != "unsupported" || len(got.Pins) != 0 {
		t.Fatalf("unexpected checks: %+v %v", got, err)
	}
	current, err := repo.GetByIDAndTenant(task.ID, task.TenantID)
	if err != nil || current.Version != 2 || current.Online || current.ReleaseNumber != 0 {
		t.Fatal("inspection changed task", current, err)
	}
	_, digest, err := got.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PrepareRelease(ctx, current, 9, models.VersionCommand{Action: "publish", Number: 1, Version: current.Version, Message: "publish", Digest: digest}); err != execution.ErrReleaseUnavailable {
		t.Fatal("blocked revision passed release check", err)
	}
}
