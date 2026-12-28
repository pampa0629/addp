package repository

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/manager/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestReconcileUnknownGenerationRequiresPreDispatchEvidenceAndFencesLateWriter(t *testing.T) {
	db := newTileCacheExecutionRepositoryTestDB(t)
	id := uuid.NewString()
	taskID := "63"
	tokens := []CleanupTargetToken{
		{Key: CleanupTargetKey{TenantID: 7, Kind: CleanupTargetGeneration, Identity: execution.TaskTypeRasterCOGGeneration + ":task:" + taskID}},
		{Key: CleanupTargetKey{TenantID: 7, Kind: CleanupTargetGeneration, Identity: execution.TaskTypeRasterCOGGeneration + ":fingerprint"}},
	}
	raw, err := json.Marshal(tokens)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return HoldCleanupTargets(t.Context(), tx, tokens, id) }); err != nil {
		t.Fatal(err)
	}
	op := models.CleanupArtifactOperation{ID: id, TenantID: 7, Origin: "generation", ExecutionID: id, Action: "write", Snapshot: string(raw), TargetKeys: string(raw), State: "unknown", EffectAt: ptrTime(time.Now().UTC())}
	op.BindingDigest = ArtifactOperationBinding(op)
	if err := db.Create(&op).Error; err != nil {
		t.Fatal(err)
	}
	exec := execution.TaskExecution{ExecutionID: id, TenantID: 7, Module: execution.ModuleManager, TaskType: execution.TaskTypeRasterCOGGeneration, Source: execution.ModuleManager, SourceTaskID: &taskID, Status: execution.ExecutionStatusFailed, ErrorDetails: commonmodels.JSONMap{"message": "direct workflow operator raster_to_cog is unavailable for raster COG generation: direct workflow operator raster_to_cog is not available"}}
	if err := db.Create(&exec).Error; err != nil {
		t.Fatal(err)
	}
	if err := ReconcileUnknownGeneration(t.Context(), db, UnknownGenerationReconciliation{TenantID: 7, ExecutionID: id, Reason: ReconciliationReasonOperatorUnavailableBeforeDispatch}); err != nil {
		t.Fatal("bounded reconciliation rejected", err)
	}
	for _, token := range tokens {
		if _, err := ObserveCleanupTarget(t.Context(), db, token.Key); err != nil {
			t.Fatalf("target remained held: %v", err)
		}
	}
	var stored models.CleanupArtifactOperation
	if err := db.Where("id = ?", id).First(&stored).Error; err != nil || stored.State != "reconciled" || stored.Resolution != ReconciliationReasonOperatorUnavailableBeforeDispatch || stored.FinalizedAt == nil {
		t.Fatalf("resolution receipt missing: %+v %v", stored, err)
	}
	fresh := make([]CleanupTargetToken, 0, len(tokens))
	for _, token := range tokens {
		observed, _, err := ReadCleanupTargetSnapshot(t.Context(), db, token.Key)
		if err != nil {
			t.Fatal(err)
		}
		fresh = append(fresh, observed)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return HoldCleanupTargets(t.Context(), tx, tokens, uuid.NewString()) }); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatal("late writer reused the pre-reconciliation generation", err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return HoldCleanupTargets(t.Context(), tx, fresh, uuid.NewString()) }); err != nil {
		t.Fatal("fresh generation could not claim reconciled target", err)
	}
	if _, err := ObserveCleanupTarget(t.Context(), db, tokens[0].Key); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatal("reconciled target was not held by the new operation", err)
	}
}

func ptrTime(value time.Time) *time.Time { return &value }
