package execution_test

import (
	"context"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestInheritOrchestratorActor(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:parent_execution_actor?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure execution store: %v", err)
	}
	by := 41
	principalID, membershipID, authorizationVersion := int64(41), int64(51), int64(6)
	token := "00000000-0000-4000-8000-000000000001"
	parent := &commonExecution.TaskExecution{
		ExecutionConfig: models.JSONMap{"private": "config"}, Metadata: models.JSONMap{"private": "detail"}, LeaseToken: &token,
		TenantID: 7, ExecutionID: "11111111-1111-4111-8111-111111111111",
		Module: commonExecution.ModuleOrchestrator, TaskType: commonExecution.TaskTypeOrchestration, Source: commonExecution.ModuleOrchestrator,
		Status: commonExecution.ExecutionStatusRunning, TriggerType: commonExecution.TriggerTypeManual,
		TriggeredBy: &by, ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID,
		IssuedAuthorizationVersion: &authorizationVersion,
	}
	if err := commonExecution.NewTaskExecutionRepository(db).Create(context.Background(), parent); err != nil {
		t.Fatalf("create parent: %v", err)
	}

	// Observe the row as read, before CopyActorOrigin discards unrelated fields.
	observed := false
	if err := db.Callback().Query().After("gorm:query").Register("test:parent-projection", func(tx *gorm.DB) {
		row, ok := tx.Statement.Dest.(*commonExecution.TaskExecution)
		if !ok || tx.RowsAffected != 1 {
			return
		}
		observed = true
		if row.LeaseToken != nil || row.ExecutionConfig != nil || row.Metadata != nil {
			t.Error("parent origin lookup loaded private execution fields")
		}
	}); err != nil {
		t.Fatal(err)
	}

	parentID := parent.ExecutionID
	child := &commonExecution.TaskExecution{TenantID: 7, Source: commonExecution.ModuleOrchestrator, ParentExecutionID: &parentID}
	if err := db.Transaction(func(tx *gorm.DB) error { return commonExecution.InheritOrchestratorActor(tx, child) }); err != nil {
		t.Fatalf("inherit actor: %v", err)
	}
	if !observed {
		t.Fatal("parent origin query was not observed")
	}
	if child.ActorPrincipalID == nil || *child.ActorPrincipalID != principalID ||
		child.ActorTenantMembershipID == nil || *child.ActorTenantMembershipID != membershipID ||
		child.IssuedAuthorizationVersion == nil || *child.IssuedAuthorizationVersion != authorizationVersion ||
		child.TriggeredBy == nil || *child.TriggeredBy != int(principalID) {
		t.Fatalf("child actor facts were not inherited: %#v", child)
	}
	t.Run("Transfer lease is checked after the lock without projecting the token", func(t *testing.T) {
		now := time.Now().UTC().Truncate(time.Microsecond)
		tx := db.Begin()
		defer tx.Rollback()
		if err := tx.Model(&commonExecution.TaskExecution{}).Where("id=?", parent.ID).Updates(map[string]any{"attempt": 1, "lease_owner": "worker", "lease_expires_at": now.Add(time.Minute)}).Error; err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name string
			at   time.Time
			want bool
		}{
			{"active", now, true},
			{"exact expiry", now.Add(time.Minute), false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				observed = false
				claim := &commonExecution.TaskExecution{TenantID: 7, Module: commonExecution.ModuleTransfer, TaskType: commonExecution.TaskTypeSync, TriggerType: commonExecution.TriggerTypeManual, Source: commonExecution.ModuleOrchestrator, ParentExecutionID: &parentID}
				err := commonExecution.InheritOrchestratorActor(tx.Session(&gorm.Session{NowFunc: func() time.Time { return tc.at }}), claim)
				if !observed {
					t.Fatal("parent projection missing")
				}
				if tc.want {
					if err != nil || claim.ActorPrincipalID == nil || *claim.ActorPrincipalID != principalID {
						t.Fatal("valid lease rejected", err)
					}
				} else if !errors.Is(err, commonapi.ErrForbidden) || claim.ActorPrincipalID != nil {
					t.Fatal("expired lease copied actor", err)
				}
			})
		}
	})
	for _, field := range []map[string]interface{}{{"triggered_by": nil}, {"triggered_by": 42}, {"task_type": "workflow"}, {"module": "transfer"}, {"status": "failed"}} {
		if err := db.Model(&commonExecution.TaskExecution{}).Where("id = ?", parent.ID).Updates(field).Error; err != nil {
			t.Fatal(err)
		}
		rejected := &commonExecution.TaskExecution{TenantID: 7, Source: commonExecution.ModuleOrchestrator, ParentExecutionID: &parentID}
		if err := db.Transaction(func(tx *gorm.DB) error { return commonExecution.InheritOrchestratorActor(tx, rejected) }); err == nil {
			t.Fatal("incomplete or conflicting parent origin accepted")
		}
		if rejected.ActorPrincipalID != nil || rejected.TriggeredBy != nil {
			t.Fatal("rejected parent copied identity")
		}
		if err := db.Save(parent).Error; err != nil {
			t.Fatal(err)
		}
	}

}

func TestInheritOrchestratorActorRejectsCrossTenantParent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:parent_execution_cross_tenant?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure execution store: %v", err)
	}
	by := 41
	principalID, membershipID, authorizationVersion := int64(41), int64(51), int64(6)
	parent := &commonExecution.TaskExecution{
		TenantID: 8, ExecutionID: "22222222-2222-4222-8222-222222222222",
		Module: commonExecution.ModuleOrchestrator, TaskType: commonExecution.TaskTypeOrchestration, Source: commonExecution.ModuleOrchestrator,
		Status: commonExecution.ExecutionStatusRunning, TriggerType: commonExecution.TriggerTypeManual,
		TriggeredBy: &by, ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID,
		IssuedAuthorizationVersion: &authorizationVersion,
	}
	if err := commonExecution.NewTaskExecutionRepository(db).Create(context.Background(), parent); err != nil {
		t.Fatalf("create parent: %v", err)
	}
	parentID := parent.ExecutionID
	child := &commonExecution.TaskExecution{TenantID: 7, Source: commonExecution.ModuleOrchestrator, ParentExecutionID: &parentID}
	if err := db.Transaction(func(tx *gorm.DB) error { return commonExecution.InheritOrchestratorActor(tx, child) }); err == nil {
		t.Fatal("cross-tenant parent inheritance unexpectedly succeeded")
	}
}

func TestNormalizeOrchestratorChildContext(t *testing.T) {
	const parentID = "33333333-3333-4333-8333-333333333333"
	got, err := commonExecution.NormalizeOrchestratorChildContext(commonExecution.ModuleOrchestrator, " "+parentID+" ")
	if err != nil || got != parentID {
		t.Fatalf("normalized parent = %q error = %v", got, err)
	}
	for _, testCase := range []struct{ source, parent string }{
		{"", parentID},
		{commonExecution.ModuleMeta, parentID},
		{commonExecution.ModuleOrchestrator, ""},
		{commonExecution.ModuleOrchestrator, "not-a-uuid"},
	} {
		if _, err := commonExecution.NormalizeOrchestratorChildContext(testCase.source, testCase.parent); err == nil {
			t.Fatalf("source=%q parent=%q unexpectedly accepted", testCase.source, testCase.parent)
		}
	}
}
