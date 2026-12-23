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
	task := models.Orchestration{TenantID: 7, Name: "daily", Steps: models.Steps{{ID: "read", Name: "read", Provider: "develop", TaskType: "query", TaskID: 5}}, DraftEnabled: true, DraftSchedule: "0 3 * * *", BusinessPeriod: "day", BusinessTimezone: "Asia/Shanghai"}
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
	loc, err := time.LoadLocation("Asia/Shanghai")
	must(err)
	if task.NextRunAt.In(loc).Hour() != 3 {
		t.Fatal("wrong release timezone")
	}
	first := *task.AuthorizationRef
	change(cmd, 409)
	task.DraftSchedule = "0 7 * * *"
	task.BusinessTimezone = "UTC"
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
			token, path string
			code        int
		}{{"task", "1/batches", 403}, {"flow", "1/batches", 200}, {"flow", "1/batches?before=123", 400}, {"flow", "2/batches", 409}} {
			req := httptest.NewRequest("GET", fmt.Sprintf("/api/v1/orchestrator/orchestrations/%d/releases/%s", task.ID, tc.path), nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.code {
				t.Fatalf("batch history %s: status %d: %s", tc.path, w.Code, w.Body.String())
			}
		}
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
	if task.BusinessTimezone != "UTC" || task.NextRunAt.In(loc).Hour() != 3 {
		t.Fatal("draft timezone changed production")
	}
	task.BusinessTimezone = "Asia/Shanghai"
	task.DraftSchedule = task.Schedule
	must(repo.UpdateForTenant(&task))
	publishTarget := func(n int64) {
		must(execution.ChangeProduction(db, 7, execution.ReleaseRef{Module: "develop", TaskType: "query", TaskID: 5, Number: n, Revision: n, Digest: strings.Repeat("a", 64)}, false, nil, nil))
	}
	publishTarget(2)
	perms := []string{"orchestrator.workflow.read", "orchestrator.workflow.update", "orchestrator.workflow.execute"}
	auth := authtest.NewTenantUserAuthContextServer(t, "7", map[string][]string{
		"Bearer addp_at_fixture": append(perms, "system.execution_authorization.create"),
		"Bearer unscheduled":     perms,
		"Bearer noexecute":       perms[:2],
		"Bearer noread":          perms[1:],
		"Bearer noupdate":        {perms[0], perms[2]},
	})
	defer auth.Close()
	router := SetupRouter(repo, nil, nil, auth.URL, nil, h.taskAuthorizationClient, nil, modulelifecycle.NewStandalone("orchestrator"))
	upgrade := models.UpgradeCommand{Version: task.Version, ReleaseNumber: task.ReleaseNumber, Module: "develop", TaskID: 5, Number: 2, Revision: 2, Action: "check"}
	request := func(token string, status int) UpgradeResult {
		t.Helper()
		data, err := json.Marshal(upgrade)
		must(err)
		req := httptest.NewRequest("POST", fmt.Sprintf("/api/v1/orchestrator/orchestrations/%d/release-upgrades", task.ID), bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("upgrade %s %s: %d, want %d %s", token, upgrade.Action, w.Code, status, w.Body.String())
		}
		var result UpgradeResult
		if status == 200 {
			must(json.Unmarshal(w.Body.Bytes(), &result))
		}
		current, err := repo.GetByIDAndTenant(task.ID, 7)
		must(err)
		task = *current
		return result
	}
	for _, token := range []string{"noexecute", "noread", "noupdate", "unscheduled"} {
		request(token, 403)
	}
	const token = "addp_at_fixture"
	other := authtest.NewTenantUserAuthContextServer(t, "8", map[string][]string{"Bearer addp_at_fixture": append(perms, "system.execution_authorization.create")})
	defer other.Close()
	original := router
	router = SetupRouter(repo, nil, nil, other.URL, nil, h.taskAuthorizationClient, nil, modulelifecycle.NewStandalone("orchestrator"))
	request(token, 404)
	router = original
	upgrade.Version = 0
	request(token, 400)
	upgrade.Version = task.Version
	preview := request(token, 200)
	oldRef := *task.AuthorizationRef
	if preview.Release != nil || len(preview.Changes) != 1 || calls.Load() != 3 {
		t.Fatal("preview signed a subject or missed changes")
	}
	upgrade.Action = "apply"
	upgrade.Message = "approved"
	upgrade.Digest = "stale"
	request(token, 409)
	upgrade.Digest = preview.Digest
	wrongTenant.Store(true)
	request(token, 403)
	if calls.Load() != 4 || task.Version != upgrade.Version || *task.AuthorizationRef != oldRef {
		t.Fatal("authorization denial changed production")
	}
	wrongTenant.Store(false)
	receipt := request(token, 200)
	if receipt.Release == nil || receipt.Version != task.Version || receipt.Release.Revision != 2 || *task.AuthorizationDefinitionHash != preview.Digest || *task.AuthorizationRef == oldRef || calls.Load() != 5 {
		t.Fatal("missing fresh subject")
	}
	request(token, 409)
	change(models.VersionCommand{Version: task.Version, Action: "pause", Number: task.ReleaseNumber, Message: "pause", Digest: preview.Digest}, 200)
	publishTarget(3)
	upgrade = models.UpgradeCommand{Action: "check", Version: task.Version, ReleaseNumber: task.ReleaseNumber, Module: "develop", TaskID: 5, Number: 3, Revision: 3}
	preview = request("unscheduled", 200)
	upgrade.Action, upgrade.Message, upgrade.Digest = "apply", "paused", preview.Digest
	request("unscheduled", 200)
	history, err = repo.History(t.Context(), &task, 0)
	must(err)
	if task.Enabled || task.AuthorizationRef != nil || task.NextRunAt != nil || !history.Resumable || calls.Load() != 5 {
		t.Fatal("pause lost or subject created")
	}
	change(models.VersionCommand{Version: task.Version, Action: "resume", Number: task.ReleaseNumber, Message: "resume", Digest: preview.Digest}, 200)
	if !task.Enabled || calls.Load() != 6 || *task.AuthorizationDefinitionHash != preview.Digest {
		t.Fatal("failed to resume upgraded schedule")
	}
	// Simulate a failure after both revision insertion and head update.
	publishTarget(4)
	upgrade = models.UpgradeCommand{Action: "check", Version: task.Version, ReleaseNumber: task.ReleaseNumber, Module: "develop", TaskID: 5, Number: 4, Revision: 4}
	preview = request(token, 200)
	upgrade.Action, upgrade.Message, upgrade.Digest = "apply", "storage failure", preview.Digest
	must(db.Exec("CREATE TRIGGER orchestrator.fail_upgrade BEFORE INSERT ON orchestration_releases BEGIN SELECT RAISE(ABORT, 'release unavailable'); END").Error)
	request(token, 500)
	history, err = repo.History(t.Context(), &task, 0)
	must(err)
	if len(history.Revisions) != 3 || task.Version != upgrade.Version || task.ReleaseNumber != upgrade.ReleaseNumber || history.Draft.Pins["read"].Number != 3 {
		t.Fatal("failed publication left a partial revision")
	}

	must(db.Exec("DROP TRIGGER orchestrator.fail_upgrade").Error)
	originalSubject := *task.AuthorizationRef
	beforeNumber := task.ReleaseNumber
	upgrade.Message = "reviewed"
	receipt = request(token, 200)
	if receipt.Release.Action != "upgrade" {
		t.Fatal("upgrade recorded as ordinary publish")
	}
	upgradedSubject := *task.AuthorizationRef
	undo := models.UpgradeCommand{Action: "check_rollback", Version: task.Version, ReleaseNumber: task.ReleaseNumber, Module: "develop", TaskID: 5, Number: 4, Revision: 4}
	upgrade = undo
	beforeChecks := calls.Load()
	preview = request(token, 200)
	if preview.RestoreNumber != beforeNumber || preview.RestoreRevision != 3 || calls.Load() != beforeChecks {
		t.Fatal("rollback checked wrong release or signed a subject")
	}
	upgrade.Action, upgrade.Message, upgrade.Digest = "apply_rollback", "operator reviewed", preview.Digest
	request("unscheduled", 403)
	wrongTenant.Store(true)
	request(token, 403)
	if task.ReleaseNumber != undo.ReleaseNumber || *task.AuthorizationRef != upgradedSubject {
		t.Fatal("denied rollback changed active schedule")
	}
	wrongTenant.Store(false)
	receipt = request(token, 200)
	if receipt.Release == nil || receipt.Release.Action != "rollback" || receipt.Release.RollbackFrom != beforeNumber || receipt.Release.Revision != 3 || task.BaseRevision != 4 || task.NextRunAt == nil || !task.Enabled || task.AuthorizationRef == nil || *task.AuthorizationRef == originalSubject || *task.AuthorizationRef == upgradedSubject || *task.AuthorizationDefinitionHash != preview.Digest {
		t.Fatal("manual rollback lost schedule, reused authorization or changed draft")
	}
	request(token, 409)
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
