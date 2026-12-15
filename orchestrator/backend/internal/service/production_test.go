package service

import (
	"strings"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/orchestrator/internal/models"
	"github.com/addp/orchestrator/internal/repository"
	"gorm.io/gorm"
)

func TestProductionVersionLifecycle(t *testing.T) {
	db := newOrchestratorExecutionServiceTestDB(t)
	if err := repository.PrepareVersions(db); err != nil {
		t.Fatal(err)
	}
	if err := execution.EnsureReleaseStore(db); err != nil {
		t.Fatal(err)
	}
	checkVersionLifecycle(t, db)
}

// Run the same transaction checks on the two platform databases. Roll back
// fixtures, including common projection rows and pending children.
func checkVersionLifecycle(t *testing.T, db *gorm.DB) {
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	repo := repository.NewOrchestrationRepository(tx)
	svc := NewExecutionService(tx)
	ctx := t.Context()
	tenant := uint(991235)
	actor := ExecutionActor{PrincipalID: 9, TenantMembershipID: 19, AuthorizationVersion: 1}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dev := execution.ReleaseRef{Module: "develop", TaskType: "query", TaskID: 501, Number: 1, Revision: 1, Digest: strings.Repeat("a", 64)}
	change := func(n int64, offline bool) error {
		ref := dev
		ref.Number = n
		ref.Revision = n
		return tx.Transaction(func(tx *gorm.DB) error { return execution.ChangeProduction(tx, tenant, ref, offline, nil, nil) })
	}
	must(change(1, false))
	create := func(provider, kind string, target uint) *models.Orchestration {
		o := &models.Orchestration{TenantID: tenant, Name: "original", Steps: models.Steps{{ID: "read", Name: "read", Provider: provider, TaskType: kind, TaskID: target}}}
		must(repo.Create(o))
		return o
	}
	reload := func(o *models.Orchestration) {
		fresh, err := repo.GetByIDAndTenant(o.ID, tenant)
		must(err)
		*o = *fresh
	}
	submit := func(o *models.Orchestration, n int64) {
		cmd := models.VersionCommand{Action: "submit", Message: "submit", Version: o.Version, Upgrade: map[string]int64{"read": n}}
		must(repo.SaveVersion(ctx, o, 9, cmd))
		if err := repo.SaveVersion(ctx, o, 9, cmd); err == nil {
			t.Fatal("stale version accepted")
		}
		reload(o)
	}
	action := func(o *models.Orchestration, a string, n, revision int64) error {
		v, err := repo.Version(ctx, o, revision)
		must(err)
		_, digest, err := v.Encode()
		must(err)
		row, err := repo.PrepareRelease(ctx, o, 9, models.VersionCommand{Version: o.Version, Action: a, Message: a, Number: n, Digest: digest})
		if err != nil {
			return err
		}
		return repo.Activate(ctx, o, row)
	}
	child := create("develop", "query", 501)
	submit(child, 1)
	must(action(child, "publish", 1, 1))
	root := create("orchestrator", "orchestration", child.ID)
	submit(root, 1)
	must(action(root, "publish", 1, 1))
	for _, other := range []uint{tenant, tenant + 1} {
		rows, err := repo.Impacts(ctx, other, "develop", 501)
		must(err)
		if other == tenant && (len(rows) != 2 || rows[1].ID != root.ID || rows[1].TargetNumber != 1) || other != tenant && len(rows) != 0 {
			t.Fatalf("cross-tenant dependency or lost nested release: %v", rows)
		}
	}
	list, err := repo.ProductionList(ctx, tenant)
	must(err)
	if len(list) != 2 || list[0].DraftChanged || list[1].DraftChanged || list[0].ProductionRevision != 1 {
		t.Fatalf("inconsistent initial list: %+v", list)
	}
	if err := action(child, "offline", 1, 1); err == nil {
		t.Fatal("withdrew referenced child")
	}
	reload(child)
	must(change(2, false))
	child.Name = "new draft"
	must(repo.UpdateForTenant(child))
	list, err = repo.ProductionList(ctx, tenant)
	must(err)
	for _, o := range list {
		if o.DraftChanged != (o.ID == child.ID) {
			t.Fatal("draft comparison follows head")
		}
	}
	checked, err := repo.InspectVersion(ctx, root, 1)
	must(err)
	if checked.Checks["read"] != "newer" {
		t.Fatal("lost transitive upgrade notice")
	}

	history, err := repo.History(ctx, child, 0)
	must(err)
	if history.Draft.Pins["read"].Number != 1 || history.Latest["read"].Number != 2 {
		t.Fatal("implicit upgrade")
	}
	submit(child, 2)
	must(action(child, "publish", 2, 2))
	impacts, err := repo.Impacts(ctx, tenant, "develop", 501)
	must(err)
	if len(impacts) != 2 || impacts[0].TargetNumber != 2 || impacts[1].TargetNumber != 1 {
		t.Fatal("drifting impact", impacts)
	}

	if _, err := svc.RunProduction(ctx, child.ID, tenant, 1, actor); err == nil {
		t.Fatal("direct launch of old release")
	}
	if _, err := svc.RunProduction(ctx, root.ID, tenant+1, 1, actor); err == nil {
		t.Fatal("cross-tenant launch")
	}
	parent, err := svc.RunProduction(ctx, root.ID, tenant, 1, actor)
	must(err)
	plan, err := readExecutionPlan(parent.ExecutionConfig)
	must(err)
	if plan.Production.Steps["read"].Number != 1 {
		t.Fatal("root drift")
	}
	leaseToken := "e587e1e9-6d34-4841-ba48-4e3c03152723"
	expires := time.Now().UTC().Add(time.Minute)
	current := "read"
	parent.Metadata["step_results"] = models.StepResults{current: {Phase: "dispatching", Status: "running"}}
	must(tx.Model(parent).Updates(map[string]any{"metadata": parent.Metadata, "current_step": current, "status": "running", "lease_owner": "test", "lease_token": leaseToken, "lease_expires_at": expires, "attempt": 1, "started_at": time.Now().UTC()}).Error)
	dispatch := func() (*execution.TaskExecution, error) {
		return svc.CreateExecutionWithContext(ctx, child.ID, tenant, "manual", "orchestrator", &parent.ExecutionID, actor)
	}
	nested, err := dispatch()
	must(err)
	frozen, err := readExecutionPlan(nested.ExecutionConfig)
	must(err)
	if frozen.Production.Steps["read"] != dev || *nested.SourceTaskName != "original" {
		t.Fatal("nested dispatch used latest or draft")
	}
	if _, err := dispatch(); err == nil {
		t.Fatal("duplicate child")
	}
	delete(nested.ExecutionConfig, "production")
	if _, err := readExecutionPlan(nested.ExecutionConfig); err == nil {
		t.Fatal("downgraded production")
	}
	must(action(child, "rollback", 1, 1))
	must(repo.SaveVersion(ctx, child, 9, models.VersionCommand{Version: child.Version, Action: "restore", Number: 1}))
	reload(child)
	if child.Name != "original" || child.ReleaseNumber != 3 || !child.Online {
		t.Fatal("restore affected production")
	}
	must(action(root, "offline", 1, 1))
	if err := change(3, true); err == nil {
		t.Fatal("withdrew live dependency")
	}
	must(action(child, "offline", 3, 1))
	must(change(3, true))
	must(change(4, false))
	impacts, err = repo.Impacts(ctx, tenant, "develop", 501)
	must(err)
	if len(impacts) != 0 {
		t.Fatal("stale dependency")
	}
	checked, err = repo.InspectVersion(ctx, child, 1)
	must(err)
	if checked.Checks["read"] != "withdrawn" {
		t.Fatal("unsafe check after withdrawal")
	}

	if err := action(child, "publish", 1, 1); err == nil {
		t.Fatal("resurrected pre-withdrawal pin")
	}
}
