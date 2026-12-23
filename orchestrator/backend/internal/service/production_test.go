package service

import (
	"errors"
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
	check := models.UpgradeCommand{Action: "check", Version: child.Version, ReleaseNumber: 1, Module: "develop", TaskID: 501, Number: 2, Revision: 2}
	if _, err := repo.PrepareUpgrade(ctx, child, 9, check); !errors.Is(err, repository.ErrDraftChanged) {
		t.Fatalf("unpublished edits accepted: %v", err)
	}
	check.Version = root.Version
	if _, err := repo.PrepareUpgrade(ctx, root, 9, check); !errors.Is(err, repository.ErrNoDirectUpgrade) {
		t.Fatalf("indirect upgrade: %v", err)
	}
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
	if plan.Production.Batch != nil || plan.Production.Steps["read"].Number != 1 {
		t.Fatal("root drift")
	}
	readCtx := execution.WithReadScopes(ctx, []execution.ReadScope{{TenantID: int(tenant), PrincipalID: 9, Module: "orchestrator", Grants: []execution.ReadGrant{{TaskType: "orchestration", TaskHistory: true}}}})
	health, err := repo.ReleaseHealth(readCtx, root, 1)
	must(err)
	if health.Current.First == nil || health.Current.First.ExecutionID != parent.ExecutionID || health.Previous != nil {
		t.Fatal("queued release invisible")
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
	// A scheduled parent passes its own interval through a nested release,
	// even after the referenced child has changed.
	scheduled, err := svc.RunProduction(ctx, root.ID, tenant, 1, actor)
	must(err)
	batch, err := execution.BusinessInterval("month", "UTC", time.Date(2026, 3, 1, 1, 0, 0, 0, time.UTC))
	must(err)
	batch.ID = "f346c9aa-cd83-46a6-8b03-5cc1ac68f1c3"
	scheduled.ExecutionConfig["production"].(map[string]any)["batch"] = batch
	scheduled.Metadata["step_results"] = models.StepResults{current: {Phase: "dispatching", Status: "running"}}
	must(tx.Model(scheduled).Updates(map[string]any{"trigger_type": "scheduled", "execution_config": scheduled.ExecutionConfig, "metadata": scheduled.Metadata, "current_step": current, "status": "running", "lease_owner": "test", "lease_token": "49a92109-701a-4888-b942-702075c23912", "lease_expires_at": expires, "attempt": 1, "started_at": time.Now().UTC()}).Error)
	timedChild, err := svc.CreateExecutionWithContext(ctx, child.ID, tenant, "scheduled", "orchestrator", &scheduled.ExecutionID, actor)
	must(err)
	timedPlan, err := readExecutionPlan(timedChild.ExecutionConfig)
	must(err)
	if timedPlan.Production.Batch == nil || *timedPlan.Production.Batch != batch || timedPlan.Production.Steps["read"] != dev {
		t.Fatal("nested release lost its pin or parent batch")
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

	// Exercise a changed target between preflight and commit, including the
	// MySQL consistent-read case. A failed activation must not leave a revision.
	owner := create("develop", "query", 501)
	owner.Steps = append(owner.Steps, models.Step{ID: "again", Name: "again", Provider: "develop", TaskType: "query", TaskID: 501})
	must(repo.UpdateForTenant(owner))
	must(repo.SaveVersion(ctx, owner, 9, models.VersionCommand{Action: "submit", Version: owner.Version, Message: "two pins", Upgrade: map[string]int64{"read": 4, "again": 4}}))
	reload(owner)
	must(action(owner, "publish", 1, 1))
	must(change(5, false))
	check.Version = owner.Version
	prepare := func(n int64) *repository.UpgradePlan {
		check.Number, check.Revision = n, n
		plan, err := repo.PrepareUpgrade(ctx, owner, 9, check)
		must(err)
		if len(plan.Changes) != 2 {
			t.Fatal("lost a direct reference")
		}
		apply := check
		apply.Action, apply.Digest, apply.Message = "apply", plan.Digest, "upgrade both"
		plan, err = repo.PrepareUpgrade(ctx, owner, 9, apply)
		must(err)
		return plan
	}
	stale := prepare(5)
	must(change(6, false))
	if _, err := repo.ApplyUpgrade(ctx, owner, stale); err == nil {
		t.Fatal("target moved after preparation")
	}
	reload(owner)
	before, err := repo.History(ctx, owner, 0)
	must(err)
	if len(before.Revisions) != 1 || len(before.Releases) != 1 || owner.Version != check.Version || owner.BaseRevision != 1 {
		t.Fatal("partial upgrade")
	}
	upgrade := prepare(6)
	competing := *owner
	row, err := repo.ApplyUpgrade(ctx, owner, upgrade)
	must(err)
	if _, err = repo.ApplyUpgrade(ctx, &competing, upgrade); err == nil {
		t.Fatal("replayed an old command")
	}
	reload(owner)
	history, err = repo.History(ctx, owner, 0)
	must(err)
	if owner.Version != check.Version+1 || owner.ReleaseNumber != 2 || owner.BaseRevision != 2 || len(history.Revisions) != 2 || row.Revision != 2 || row.Digest != upgrade.Digest || history.Draft.Pins["read"].Number != 6 || history.Draft.Pins["again"].Number != 6 {
		t.Fatal("upgrade not atomic")
	}
	wrapper := create("orchestrator", "orchestration", owner.ID)
	submit(wrapper, 2)
	must(action(wrapper, "publish", 1, 1))
	must(action(owner, "publish", 2, 2))
	check = models.UpgradeCommand{Action: "check", Version: wrapper.Version, ReleaseNumber: 1, Module: "orchestrator", TaskID: owner.ID, Number: 3, Revision: 2}
	nestedPlan, err := repo.PrepareUpgrade(ctx, wrapper, 9, check)
	must(err)
	check.Action, check.Digest, check.Message = "apply", nestedPlan.Digest, "advance nested"
	nestedPlan, err = repo.PrepareUpgrade(ctx, wrapper, 9, check)
	must(err)
	_, err = repo.ApplyUpgrade(ctx, wrapper, nestedPlan)
	must(err)
	impacts, err = repo.Impacts(ctx, tenant, "orchestrator", owner.ID)
	must(err)
	if len(impacts) != 1 || impacts[0].TargetNumber != 3 || impacts[0].Version != wrapper.Version {
		t.Fatal("nested projection stale")
	}
	if !impacts[0].Upgraded {
		t.Fatal("lost upgrade provenance")
	}
	undo := models.UpgradeCommand{Action: "check_rollback", Version: wrapper.Version, ReleaseNumber: wrapper.ReleaseNumber, Module: "orchestrator", TaskID: owner.ID, Number: 3, Revision: 2}
	review, err := repo.PrepareUpgrade(ctx, wrapper, 9, undo)
	must(err)
	if review.RestoreNumber != 1 || review.RestoreRevision != 1 || len(review.Changes) != 1 || review.Changes[0].Number != 2 {
		t.Fatal("wrong predecessor")
	}
	if _, err := repo.ApplyUpgrade(ctx, wrapper, review); err == nil {
		t.Fatal("preflight published")
	}
	undo.Action = "apply_rollback"
	undo.Message = "manual rollback"
	undo.Digest = "changed"
	if _, err := repo.PrepareUpgrade(ctx, wrapper, 9, undo); err == nil {
		t.Fatal("bad rollback digest")
	}
	undo.Digest = review.Digest
	review, err = repo.PrepareUpgrade(ctx, wrapper, 9, undo)
	must(err)
	receipt, err := repo.ApplyUpgrade(ctx, wrapper, review)
	must(err)
	reload(wrapper)
	wh, err := repo.History(ctx, wrapper, 0)
	must(err)
	if receipt.Action != "rollback" || receipt.RollbackFrom != 1 || receipt.Number != 3 || receipt.Revision != 1 || wrapper.BaseRevision != 2 || len(wh.Revisions) != 2 || wh.Draft.Pins["read"].Number != 3 {
		t.Fatal("rollback rewrote draft or history")
	}
	impacts, err = repo.Impacts(ctx, tenant, "orchestrator", owner.ID)
	must(err)
	if len(impacts) != 1 || impacts[0].Upgraded || impacts[0].TargetNumber != 2 {
		t.Fatal("projection did not revert")
	}
	if _, err := repo.PrepareUpgrade(ctx, wrapper, 9, undo); err == nil {
		t.Fatal("repeated rollback")
	}
	undo = models.UpgradeCommand{Action: "check_rollback", Version: owner.Version, ReleaseNumber: owner.ReleaseNumber, Module: "develop", TaskID: 501, Number: 6, Revision: 6}
	if _, err := repo.PrepareUpgrade(ctx, owner, 9, undo); !errors.Is(err, repository.ErrRollbackUnavailable) {
		t.Fatalf("ordinary publish treated as upgrade: %v", err)
	}
	dev.ManualOnly = true
	must(change(7, false))
	check = models.UpgradeCommand{Action: "check", Version: owner.Version, ReleaseNumber: 3, Module: "develop", TaskID: 501, Number: 7, Revision: 7}
	if _, err = repo.PrepareUpgrade(ctx, owner, 9, check); !errors.Is(err, repository.ErrTargetChanged) {
		t.Fatal("manual-only upgrade allowed")
	}
}
