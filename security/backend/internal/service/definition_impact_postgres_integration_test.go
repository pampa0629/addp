package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/addp/common/dataprotection"
	commonexecution "github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/security/internal/models"
	"github.com/addp/security/internal/repository"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestEnrollmentLifecycleAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("SECURITY_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("SECURITY_POSTGRES_TEST_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Exec("DROP SCHEMA IF EXISTS security CASCADE").Error; err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(tx); err != nil {
		t.Fatal(err)
	}
	if err := commonexecution.EnsureStore(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.SavePoint("graph_locator_identity").Error; err != nil {
		t.Fatal(err)
	}
	assertGraphEnrollmentUsesCanonicalCatalogIdentity(t, tx)
	if err := tx.RollbackTo("graph_locator_identity").Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.SavePoint("released_history_regression").Error; err != nil {
		t.Fatal(err)
	}
	assertStructuredReconciliationPreservesReleasedHistory(t, tx)
	if err := tx.RollbackTo("released_history_regression").Error; err != nil {
		t.Fatal(err)
	}
	assertEnrollmentEffectiveProjectionActivation(t, tx)
	assertEnrollmentSearchAndProjectionValidity(t, tx)
	assertResourceProtectionValidity(t, tx)
	assertGraphOwnerProjectionReconciliation(t, tx)
	assertEnrollmentLockOrder(t, tx)

	service := NewEnrollmentService(tx, testEnrollmentIdentity)
	created, err := service.Create(context.Background(), 7, 11, testDataItemEnrollmentRequest(2, resourcetree.TypeTable, "business.customers"))
	if err != nil {
		t.Fatal(err)
	}
	// Include sub-microsecond precision so the test does not depend on the host clock.
	releasedAt := time.Date(2026, time.September, 13, 13, 10, 47, 497390123, time.UTC)
	releaseRequestedAt := releasedAt.Add(-5 * time.Minute)
	if err := tx.Model(&models.ProtectionEnrollment{}).Where("tenant_id = ? AND id = ?", 7, created.ID).Updates(map[string]any{
		"state": models.EnrollmentStateReleased, "release_basis": models.ReleaseBasisManual,
		"release_reason": "postgres lifecycle test", "release_requested_by": 17,
		"release_requested_at": releaseRequestedAt, "released_at": releasedAt,
	}).Error; err != nil {
		t.Fatal(err)
	}
	source, err := service.Get(context.Background(), 7, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if source.ReleaseRequestedAt == nil || !source.ReleaseRequestedAt.Equal(releaseRequestedAt.Truncate(time.Microsecond)) || source.ReleasedAt == nil || !source.ReleasedAt.Equal(releasedAt.Truncate(time.Microsecond)) {
		t.Fatalf("postgres persisted audit timestamps: requested=%v, released=%v", source.ReleaseRequestedAt, source.ReleasedAt)
	}
	// Re-enrollment must preserve the persisted audit exactly, not the input's nanoseconds.
	persistedReleaseRequestedAt, persistedReleasedAt := *source.ReleaseRequestedAt, *source.ReleasedAt
	result, err := service.ReEnroll(context.Background(), 7, 21, source.ID, models.ReEnrollProtectionEnrollmentRequest{Version: source.Version})
	if err != nil {
		t.Fatal(err)
	}
	reenrolled := result.Enrollment
	if reenrolled.ID == source.ID || reenrolled.State != models.EnrollmentStateActivating || reenrolled.Target != source.Target {
		t.Fatalf("postgres re-enrollment = %#v", reenrolled)
	}
	if result.SourceEnrollmentVersion != source.Version+1 {
		t.Fatalf("postgres source enrollment version = %d", result.SourceEnrollmentVersion)
	}
	if _, err := service.ReEnroll(context.Background(), 7, 21, source.ID, models.ReEnrollProtectionEnrollmentRequest{Version: source.Version}); !errors.Is(err, repository.ErrVersionConflict) {
		t.Fatalf("postgres stale duplicate lifecycle error = %v", err)
	}
	latestSource, err := service.Get(context.Background(), 7, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ReEnroll(context.Background(), 7, 21, source.ID, models.ReEnrollProtectionEnrollmentRequest{Version: latestSource.Version}); !errors.Is(err, ErrLiveEnrollmentAlreadyExists) {
		t.Fatalf("postgres duplicate active lifecycle error = %v", err)
	}
	unchanged, err := service.Get(context.Background(), 7, source.ID)
	if err != nil || unchanged.State != models.EnrollmentStateReleased || unchanged.Version != source.Version+1 || unchanged.ReleaseBasis != models.ReleaseBasisManual || unchanged.ReleaseReason != "postgres lifecycle test" || unchanged.ReleaseRequestedBy == nil || *unchanged.ReleaseRequestedBy != 17 {
		t.Fatalf("postgres released audit = %#v, err=%v", unchanged, err)
	}
	if unchanged.ReleaseRequestedAt == nil || !unchanged.ReleaseRequestedAt.Equal(persistedReleaseRequestedAt) {
		t.Fatalf("postgres release_requested_at changed: got=%v, want=%v", unchanged.ReleaseRequestedAt, persistedReleaseRequestedAt)
	}
	if unchanged.ReleasedAt == nil || !unchanged.ReleasedAt.Equal(persistedReleasedAt) {
		t.Fatalf("postgres released_at changed: got=%v, want=%v", unchanged.ReleasedAt, persistedReleasedAt)
	}
}

func TestDefinitionImpactAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("SECURITY_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("SECURITY_POSTGRES_TEST_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Exec("DROP SCHEMA IF EXISTS security CASCADE").Error; err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(tx); err != nil {
		t.Fatal(err)
	}

	definitions := NewDefinitionService(tx)
	classification, err := definitions.CreateClassification(models.DefinitionRequest{Code: "personal", Name: "个人信息"}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	grade, err := definitions.CreateGrade(models.DefinitionRequest{Code: "l3", Name: "三级", RiskOrder: 3}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	phoneType, err := definitions.createTypeWithoutBaseline(models.SensitiveDataTypeRequest{
		Code: "phone", Name: "手机号", SecurityClassificationID: classification.ID,
		DefaultSecurityGradeID: grade.ID,
	}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	otherType, err := definitions.createTypeWithoutBaseline(models.SensitiveDataTypeRequest{
		Code: "other", Name: "其他", SecurityClassificationID: classification.ID,
		DefaultSecurityGradeID: grade.ID,
	}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := definitions.CreateBaseline(models.ProtectionBaselineRequest{
		SensitiveDataTypeID: phoneType.ID, SecurityGradeID: grade.ID,
		Effect: dataprotection.EffectMask, Algorithm: dataprotection.AlgorithmKeepPrefixSuffixV2,
		Parameters: map[string]any{"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"}, AllowedAlgorithms: []string{dataprotection.AlgorithmKeepPrefixSuffixV2}, InvalidValueEffect: dataprotection.EffectSuppress,
	}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := definitions.CreateDetector(models.DetectorRequest{CapabilityKey: models.FindingDetectorPhoneMetadataV2, SensitiveDataTypeID: phoneType.ID, ConfidenceThreshold: 0.9}, 7, 11); err != nil {
		t.Fatal(err)
	}

	phoneEnrollment := createPostgresImpactEnrollment(t, tx, phoneType.ID, "phone", "sha256:phone")
	otherEnrollment := createPostgresImpactEnrollment(t, tx, otherType.ID, "other", "sha256:other")
	queueTypeID := phoneType.ID
	queue, err := NewDiscoveryService(tx, nil).ListFindings(context.Background(), 7, FindingListFilter{
		SnapshotScope: models.FindingSnapshotScopeCurrent, ReviewState: models.FindingReviewStatePending,
		SensitiveDataTypeID: &queueTypeID, DetectorVersion: models.FindingDetectorPhoneMetadataV2,
	}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if queue.Total != 1 || queue.Data[0].EnrollmentID != phoneEnrollment.ID || queue.Data[0].Review != nil || queue.Data[0].TargetSnapshot.FullName != "public.phone" {
		t.Fatalf("postgres current pending queue = %#v", queue)
	}
	enabled := true
	updated, err := definitions.UpdateBaseline(baseline.ID, 7, 12, models.ProtectionBaselineRequest{
		SensitiveDataTypeID: phoneType.ID, SecurityGradeID: grade.ID,
		Effect: dataprotection.EffectSuppress, InvalidValueEffect: dataprotection.EffectSuppress,
		Enabled: &enabled, Version: baseline.Version,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertPostgresManagerProjection(t, tx, phoneEnrollment.ID, "00000000000000000002", dataprotection.EffectSuppress)
	assertPostgresManagerProjection(t, tx, otherEnrollment.ID, "00000000000000000001", "")

	if err := tx.Model(&models.ProtectionProjectionRecord{}).
		Where("tenant_id = ? AND enrollment_id = ? AND consumer_owner = ?", 7, phoneEnrollment.ID, "manager").
		Update("revision", "invalid").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := definitions.UpdateBaseline(updated.ID, 7, 13, models.ProtectionBaselineRequest{
		SensitiveDataTypeID: phoneType.ID, SecurityGradeID: grade.ID,
		Effect: dataprotection.EffectDeny, InvalidValueEffect: dataprotection.EffectDeny,
		Enabled: &enabled, Version: updated.Version,
	}); err == nil {
		t.Fatal("UpdateBaseline() error = nil, want projection publication failure")
	}
	stored, err := definitions.GetBaseline(updated.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Version != updated.Version || stored.Effect != dataprotection.EffectSuppress {
		t.Fatalf("baseline after failed impact publication = %#v", stored)
	}
}

func TestProtectionExemptionAssessmentRevisionAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("SECURITY_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("SECURITY_POSTGRES_TEST_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Exec("DROP SCHEMA IF EXISTS security CASCADE").Error; err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(tx); err != nil {
		t.Fatal(err)
	}

	definitions := NewDefinitionService(tx)
	classification, err := definitions.CreateClassification(models.DefinitionRequest{Code: "personal", Name: "个人信息"}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	grade, err := definitions.CreateGrade(models.DefinitionRequest{Code: "l3", Name: "三级", RiskOrder: 3}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	phoneType, err := definitions.createTypeWithoutBaseline(models.SensitiveDataTypeRequest{
		Code: "phone", Name: "手机号", SecurityClassificationID: classification.ID,
		DefaultSecurityGradeID: grade.ID,
	}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := definitions.CreateBaseline(models.ProtectionBaselineRequest{
		SensitiveDataTypeID: phoneType.ID, SecurityGradeID: grade.ID,
		Effect: dataprotection.EffectMask, Algorithm: dataprotection.AlgorithmKeepPrefixSuffixV2,
		Parameters: map[string]any{"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"}, AllowedAlgorithms: []string{dataprotection.AlgorithmKeepPrefixSuffixV2}, InvalidValueEffect: dataprotection.EffectSuppress,
	}, 7, 11); err != nil {
		t.Fatal(err)
	}

	enrollment := createPostgresImpactEnrollment(t, tx, phoneType.ID, "exemption_phone", "sha256:exemption-phone")
	var finding models.SensitiveFinding
	if err := tx.Where("tenant_id = ? AND enrollment_id = ? AND component_key = ?", 7, enrollment.ID, "userInfo.phone").First(&finding).Error; err != nil {
		t.Fatal(err)
	}
	assessments := NewAssessmentService(tx, nil)
	reviewed, err := assessments.ReviewFinding(context.Background(), 7, 21, finding.ID, models.FindingReviewRequest{
		Decision: models.FindingReviewDecisionConfirm, Rationale: "确认 PostgreSQL 手机号字段",
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	accessRequests := NewAccessRequestService(tx, testAccessActorResolver)
	accessRequests.now = func() time.Time { return now }
	created, err := accessRequests.Create(context.Background(), 7, 41, models.CreateProtectionAccessRequest{Scopes: []models.ProtectionAccessScope{{ConsumerOwner: "manager", Action: managerPreviewAction}},
		AssessmentID:       reviewed.Assessment.ID,
		RequestedExpiresAt: now.Add(time.Hour), Rationale: "按当前评估修订临时核验",
	})
	if err != nil {
		t.Fatal(err)
	}
	approved, err := accessRequests.Decide(context.Background(), 7, 42, created.ID, models.DecideProtectionAccessRequest{Version: created.Version, Decision: "approve", ExpiresAt: now.Add(time.Hour), Rationale: "复核通过"})
	if err != nil {
		t.Fatal(err)
	}
	assertAccessTargetSynchronization(t, tx, accessRequests, approved)
	assertExemptionResponseComponent(t, tx, approved, reviewed.Assessment.ComponentKey)
	createdFrom, createdTo := now.Add(-time.Minute), now.Add(time.Minute)
	history, err := accessRequests.ListReviewQueue(context.Background(), 7, 42, models.ProtectionAccessRequestReviewFilter{
		Scope: models.ProtectionAccessRequestReviewScopeHistory, State: models.ProtectionAccessRequestStateApproved,
		RequesterSearch: "用户 41", ResourceSearch: "PUBLIC.EXEMPTION_PHONE",
		CreatedFrom: &createdFrom, CreatedTo: &createdTo,
	}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if history.Total != 1 || len(history.Data) != 1 || history.Data[0].ID != approved.ID || history.Data[0].Authorizations[0].AuthorizationState != models.ProtectionExemptionStateActive || history.Data[0].Authorizations[0].AuthorizedUntil == nil || !history.Data[0].Authorizations[0].AuthorizedUntil.Equal(now.Add(time.Hour)) {
		t.Fatalf("postgres filtered access request history = %#v", history)
	}
	assertLatestPostgresManagerProjectionAuthorization(t, tx, enrollment.ID, managerPreviewAction, "41", true)

	revised, err := assessments.Revise(context.Background(), 7, 22, reviewed.Assessment.ID, models.AssessmentRevisionRequest{
		Version: reviewed.Assessment.Version, SensitiveDataTypeID: reviewed.Assessment.Current.SensitiveDataTypeID,
		SecurityGradeID: reviewed.Assessment.Current.SecurityGradeID, Rationale: "复核后形成新的正式修订",
	})
	if err != nil {
		t.Fatal(err)
	}
	exemptions := NewExemptionService(tx)
	loaded, err := exemptions.Get(context.Background(), 7, approved.Authorizations[0].ExemptionID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.EffectiveState != models.ProtectionExemptionStateSuperseded || loaded.Current.AssessmentRevision == revised.CurrentRevision {
		t.Fatalf("postgres superseded exemption = %#v, assessment = %#v", loaded, revised)
	}
	history, err = accessRequests.ListReviewQueue(context.Background(), 7, 42, models.ProtectionAccessRequestReviewFilter{
		Scope: models.ProtectionAccessRequestReviewScopeHistory, State: models.ProtectionAccessRequestStateApproved,
	}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if history.Total != 1 || history.Data[0].Authorizations[0].AuthorizationState != models.ProtectionExemptionStateSuperseded {
		t.Fatalf("postgres superseded request authorization = %#v", history)
	}
	assertLatestPostgresManagerProjectionAuthorization(t, tx, enrollment.ID, managerPreviewAction, "41", false)

	requestedAgain, err := accessRequests.Create(context.Background(), 7, 41, models.CreateProtectionAccessRequest{Scopes: []models.ProtectionAccessScope{{ConsumerOwner: "manager", Action: managerPreviewAction}},
		AssessmentID:       reviewed.Assessment.ID,
		RequestedExpiresAt: now.Add(2 * time.Hour), Rationale: "新评估修订重新申请",
	})
	if err != nil {
		t.Fatal(err)
	}
	reactivated, err := accessRequests.Decide(context.Background(), 7, 42, requestedAgain.ID, models.DecideProtectionAccessRequest{Version: requestedAgain.Version, Decision: "approve", ExpiresAt: now.Add(2 * time.Hour), Rationale: "新评估修订复核通过"})
	if err != nil {
		t.Fatal(err)
	}
	if reactivated.State != models.ProtectionAccessRequestStateApproved || reactivated.Authorizations[0].ExemptionID != approved.Authorizations[0].ExemptionID {
		t.Fatalf("postgres reactivated request = %#v, assessment = %#v", reactivated, revised)
	}
	history, err = accessRequests.ListReviewQueue(context.Background(), 7, 42, models.ProtectionAccessRequestReviewFilter{
		Scope: models.ProtectionAccessRequestReviewScopeHistory, State: models.ProtectionAccessRequestStateApproved,
	}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	authorizationStates := make(map[string]string, len(history.Data))
	for _, item := range history.Data {
		authorizationStates[item.ID] = item.Authorizations[0].AuthorizationState
	}
	if history.Total != 2 || authorizationStates[reactivated.ID] != models.ProtectionExemptionStateActive || authorizationStates[approved.ID] != models.ProtectionExemptionStateSuperseded {
		t.Fatalf("postgres reactivated request authorization history = %#v", history)
	}
	activeHistory, err := accessRequests.ListReviewQueue(context.Background(), 7, 42, models.ProtectionAccessRequestReviewFilter{
		Scope: models.ProtectionAccessRequestReviewScopeHistory, AuthorizationState: models.ProtectionExemptionStateActive,
	}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if activeHistory.Total != 1 || activeHistory.Data[0].ID != reactivated.ID {
		t.Fatalf("postgres active authorization filter = %#v", activeHistory)
	}
	supersededHistory, err := accessRequests.ListReviewQueue(context.Background(), 7, 42, models.ProtectionAccessRequestReviewFilter{
		Scope: models.ProtectionAccessRequestReviewScopeHistory, AuthorizationState: models.ProtectionExemptionStateSuperseded,
	}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if supersededHistory.Total != 1 || supersededHistory.Data[0].ID != approved.ID {
		t.Fatalf("postgres superseded authorization filter = %#v", supersededHistory)
	}
	assertLatestPostgresManagerProjectionAuthorization(t, tx, enrollment.ID, managerPreviewAction, "41", true)
}

func createPostgresImpactEnrollment(t *testing.T, db *gorm.DB, dataTypeID int64, identity, snapshotHash string) models.ProtectionEnrollment {
	t.Helper()
	enrollments := NewEnrollmentService(db, testEnrollmentIdentity)
	created, err := enrollments.Create(context.Background(), 7, 11, testDataItemEnrollmentRequest(11, resourcetree.TypeTable, "public."+identity))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	discoveryExecutionID := uuid.NewString()
	component := dataprotection.Component{
		Key: "userInfo.phone", Path: []dataprotection.PathSegment{{Name: "userInfo", Container: "object"}, {Name: "phone", Container: "scalar"}},
		ValueType: "string", SchemaFingerprint: "sha256:schema-" + identity,
	}
	finding := models.SensitiveFinding{
		ID: uuid.NewString(), TenantID: 7, EnrollmentID: created.ID, DiscoveryExecutionID: discoveryExecutionID, ComponentKey: component.Key,
		SensitiveDataTypeID: dataTypeID, DetectorCode: models.FindingDetectorPhoneMetadataV2,
		DetectorVersion: models.FindingDetectorPhoneMetadataV2, Confidence: 0.99, Evidence: commonmodels.JSONMap{"signal": "field_name"},
		Component: component, SourceSnapshotHash: snapshotHash, ObservedAt: now, CreatedAt: now,
	}
	if err := db.Create(&finding).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.ProtectionEnrollment{}).Where("tenant_id = ? AND id = ?", 7, created.ID).Updates(map[string]interface{}{
		"state": models.EnrollmentStateActive, "latest_source_snapshot_hash": snapshotHash, "latest_discovery_execution_id": discoveryExecutionID, "last_discovered_at": now,
	}).Error; err != nil {
		t.Fatal(err)
	}
	var enrollment models.ProtectionEnrollment
	if err := db.Where("tenant_id = ? AND id = ?", 7, created.ID).First(&enrollment).Error; err != nil {
		t.Fatal(err)
	}
	return enrollment
}

func assertPostgresManagerProjection(t *testing.T, db *gorm.DB, enrollmentID, revision, effect string) {
	t.Helper()
	var record models.ProtectionProjectionRecord
	if err := db.Where("tenant_id = ? AND enrollment_id = ? AND consumer_owner = ?", 7, enrollmentID, "manager").First(&record).Error; err != nil {
		t.Fatal(err)
	}
	if record.Revision != revision {
		t.Fatalf("manager projection revision = %s, want %s", record.Revision, revision)
	}
	if effect == "" {
		return
	}
	var projection dataprotection.Projection
	if err := json.Unmarshal([]byte(record.ProjectionPayload), &projection); err != nil {
		t.Fatal(err)
	}
	requireManagerProjectionEffects(t, &projection, effect)
	if err := projection.Validate(time.Now().UTC()); err != nil {
		t.Fatalf("manager projection validation: %v", err)
	}
}

func assertLatestPostgresManagerProjectionEffect(t *testing.T, db *gorm.DB, enrollmentID, action, effect string) {
	t.Helper()
	var record models.ProtectionProjectionRecord
	if err := db.Where("tenant_id = ? AND enrollment_id = ? AND consumer_owner = ?", 7, enrollmentID, "manager").First(&record).Error; err != nil {
		t.Fatal(err)
	}
	var projection dataprotection.Projection
	if err := json.Unmarshal([]byte(record.ProjectionPayload), &projection); err != nil {
		t.Fatal(err)
	}
	rule := projectionRule(t, &projection, action)
	if rule.Decision.Effect != effect {
		t.Fatalf("manager projection action %s effect = %s, want %s", action, rule.Decision.Effect, effect)
	}
	if err := projection.Validate(time.Now().UTC()); err != nil {
		t.Fatalf("manager projection validation: %v", err)
	}
}

func assertLatestPostgresManagerProjectionAuthorization(t *testing.T, db *gorm.DB, enrollmentID, action, subjectID string, expected bool) {
	t.Helper()
	var record models.ProtectionProjectionRecord
	if err := db.Where("tenant_id = ? AND enrollment_id = ? AND consumer_owner = ?", 7, enrollmentID, "manager").First(&record).Error; err != nil {
		t.Fatal(err)
	}
	var projection dataprotection.Projection
	if err := json.Unmarshal([]byte(record.ProjectionPayload), &projection); err != nil {
		t.Fatal(err)
	}
	rule := projectionRule(t, &projection, action)
	found := false
	for _, authorization := range rule.Authorizations {
		if authorization.Subject.Type == "user" && authorization.Subject.ID == subjectID {
			found = true
		}
	}
	if found != expected {
		t.Fatalf("manager projection action %s authorization for %s = %t, want %t", action, subjectID, found, expected)
	}
}
