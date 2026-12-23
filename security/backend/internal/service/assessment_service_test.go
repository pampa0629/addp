package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/resourcetree"
	"github.com/addp/security/internal/models"
	"github.com/addp/security/internal/repository"
	"gorm.io/gorm"
)

func TestFindingReviewCreatesAssessmentAndFormalCompilerRevision(t *testing.T) {
	db, enrollments, finding, dataType, grade := prepareReviewablePhoneFinding(t)
	assessments := NewAssessmentService(db, nil)
	result, err := assessments.ReviewFinding(context.Background(), 7, 21, finding.ID, models.FindingReviewRequest{
		Decision: models.FindingReviewDecisionConfirm, Rationale: "字段含义与检测证据一致",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Assessment == nil || result.Assessment.Version != 1 || result.Assessment.CurrentRevision != 1 || result.Assessment.Current.SensitiveDataTypeID != dataType.ID || result.Assessment.Current.SecurityGradeID != grade.ID || len(result.Assessment.History) != 1 {
		t.Fatalf("review result = %#v", result)
	}
	discoveries := NewDiscoveryService(db, nil)
	listed, err := discoveries.ListFindings(context.Background(), 7, FindingListFilter{EnrollmentID: finding.EnrollmentID, SourceSnapshotHash: finding.SourceSnapshotHash, DiscoveryExecutionID: finding.DiscoveryExecutionID}, 1, 20)
	if err != nil || listed.Total != 1 || listed.Data[0].Review == nil || listed.Data[0].Review.Decision != models.FindingReviewDecisionConfirm {
		t.Fatalf("review-enriched findings = %#v, err=%v", listed, err)
	}
	explanation := listed.Data[0].Explanation
	if explanation.DecisionState != models.FindingDecisionFormal || explanation.GovernanceSource != models.FindingGovernanceAssessment ||
		explanation.AssessmentID != result.Assessment.ID || explanation.EffectiveSensitiveDataTypeID == nil || *explanation.EffectiveSensitiveDataTypeID != dataType.ID ||
		explanation.EffectiveSecurityGradeID == nil || *explanation.EffectiveSecurityGradeID != grade.ID || explanation.Baseline == nil {
		t.Fatalf("formal finding explanation = %#v", explanation)
	}
	currentEnrollment, err := enrollments.Get(context.Background(), 7, finding.EnrollmentID)
	if err != nil || currentEnrollment.DiscoverySummary.FindingCount != 1 || currentEnrollment.DiscoverySummary.PendingReviewCount != 0 || currentEnrollment.DiscoverySummary.ReviewedCount != 1 {
		t.Fatalf("reviewed discovery summary = %#v, err=%v", currentEnrollment, err)
	}
	if _, err := assessments.ReviewFinding(context.Background(), 7, 21, finding.ID, models.FindingReviewRequest{Decision: models.FindingReviewDecisionConfirm, Rationale: "重复"}); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("duplicate review error = %v", err)
	}

	revised, err := assessments.Revise(context.Background(), 7, 22, result.Assessment.ID, models.AssessmentRevisionRequest{
		Version: 1, SensitiveDataTypeID: dataType.ID, SecurityGradeID: grade.ID, Rationale: "正式复核修订",
	})
	if err != nil {
		t.Fatal(err)
	}
	if revised.Version != 2 || revised.CurrentRevision != 2 || revised.Current.Revision != 2 || revised.Current.CreatedBy != 22 || len(revised.History) != 2 {
		t.Fatalf("revised assessment = %#v", revised)
	}
	if _, err := assessments.Revise(context.Background(), 7, 23, revised.ID, models.AssessmentRevisionRequest{
		Version: 1, SensitiveDataTypeID: dataType.ID, SecurityGradeID: grade.ID, Rationale: "陈旧版本不得覆盖当前修订",
	}); !errors.Is(err, repository.ErrVersionConflict) {
		t.Fatalf("stale assessment revision error = %v", err)
	}
	afterConflict, err := assessments.Get(context.Background(), 7, revised.ID)
	if err != nil || afterConflict.Version != 2 || afterConflict.CurrentRevision != 2 || len(afterConflict.History) != 2 {
		t.Fatalf("assessment changed after version conflict = %#v, err=%v", afterConflict, err)
	}
	changes, err := enrollments.ListChanges(context.Background(), 7, "manager", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes.Changes) != 4 || changes.Changes[2].Projection == nil || changes.Changes[2].Projection.State != dataprotection.ProjectionStateActive || changes.Changes[3].Projection == nil || changes.Changes[3].Projection.State != dataprotection.ProjectionStateActive {
		t.Fatalf("manager changes = %#v", changes.Changes)
	}
}

func TestFindingReviewRejectsHistoricalSnapshot(t *testing.T) {
	db, _, finding, _, _ := prepareReviewablePhoneFinding(t)
	if err := db.Model(&models.ProtectionEnrollment{}).
		Where("tenant_id = ? AND id = ?", 7, finding.EnrollmentID).
		Update("latest_source_snapshot_hash", "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa").Error; err != nil {
		t.Fatal(err)
	}
	_, err := NewAssessmentService(db, nil).ReviewFinding(context.Background(), 7, 21, finding.ID, models.FindingReviewRequest{
		Decision: models.FindingReviewDecisionConfirm, Rationale: "历史快照不应再复核",
	})
	if !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("historical finding review error = %v", err)
	}
}

func TestRevokedFindingKeepsExactAssessmentForLaterRevision(t *testing.T) {
	db, _, finding, _, _ := prepareReviewablePhoneFinding(t)
	assessments := NewAssessmentService(db, nil)
	reviewed, err := assessments.ReviewFinding(context.Background(), 7, 21, finding.ID, models.FindingReviewRequest{
		Decision: models.FindingReviewDecisionConfirm, Rationale: "确认当前字段为敏感信息",
	})
	if err != nil {
		t.Fatal(err)
	}
	revoked, err := assessments.Revoke(context.Background(), 7, 22, reviewed.Assessment.ID, models.RevokeAssessmentRequest{
		Version: reviewed.Assessment.Version, Rationale: "复核后暂时撤销敏感结论",
	})
	if err != nil {
		t.Fatal(err)
	}

	listed, err := NewDiscoveryService(db, nil).ListFindings(context.Background(), 7, FindingListFilter{
		EnrollmentID: finding.EnrollmentID, SourceSnapshotHash: finding.SourceSnapshotHash, DiscoveryExecutionID: finding.DiscoveryExecutionID,
	}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if listed.Total != 1 || listed.Data[0].Explanation.DecisionState != models.FindingDecisionRevoked || listed.Data[0].Explanation.AssessmentID != revoked.ID {
		t.Fatalf("revoked finding explanation = %#v", listed)
	}
	if listed.Data[0].Explanation.EffectiveSensitiveDataTypeID != nil || listed.Data[0].Explanation.Baseline != nil {
		t.Fatalf("revoked finding must not expose an effective protection candidate: %#v", listed.Data[0].Explanation)
	}
}

func TestRejectedFindingReturnsManagerToEnrollingDeny(t *testing.T) {
	db, enrollments, finding, _, _ := prepareReviewablePhoneFinding(t)
	assessments := NewAssessmentService(db, nil)
	result, err := assessments.ReviewFinding(context.Background(), 7, 21, finding.ID, models.FindingReviewRequest{
		Decision: models.FindingReviewDecisionReject, Rationale: "字段名与业务含义不一致",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Assessment != nil || result.Review.Decision != models.FindingReviewDecisionReject {
		t.Fatalf("reject result = %#v", result)
	}
	listed, err := assessments.List(context.Background(), 7, "", 1, 20)
	if err != nil || listed.Total != 0 {
		t.Fatalf("assessments = %#v, err=%v", listed, err)
	}
	changes, err := enrollments.ListChanges(context.Background(), 7, "manager", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes.Changes) != 3 || changes.Changes[2].Projection == nil || changes.Changes[2].Projection.State != dataprotection.ProjectionStateEnrolling || len(changes.Changes[2].Projection.Rules) != 0 {
		t.Fatalf("manager changes = %#v", changes.Changes)
	}
	findings, err := NewDiscoveryService(db, nil).ListFindings(context.Background(), 7, FindingListFilter{EnrollmentID: finding.EnrollmentID, SourceSnapshotHash: finding.SourceSnapshotHash, DiscoveryExecutionID: finding.DiscoveryExecutionID}, 1, 20)
	if err != nil || findings.Total != 1 {
		t.Fatalf("rejected findings = %#v, err=%v", findings, err)
	}
	explanation := findings.Data[0].Explanation
	if explanation.DecisionState != models.FindingDecisionRejected || explanation.Baseline != nil || explanation.AssessmentID != "" {
		t.Fatalf("rejected finding explanation = %#v", explanation)
	}
	for _, outlet := range explanation.Outlets {
		if outlet.ProjectionState != dataprotection.ProjectionStateEnrolling || len(outlet.Rules) != 0 {
			t.Fatalf("rejected outlet explanation = %#v", explanation.Outlets)
		}
	}
}

func TestManualAssessmentUsesCurrentMetaComponentAndCanBeRevoked(t *testing.T) {
	db := openSecurityTestDB(t)
	definitions := newTestDefinitionService(db)
	classification, err := definitions.CreateClassification(models.DefinitionRequest{Code: "personal", Name: "个人信息"}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	grade, err := definitions.CreateGrade(models.DefinitionRequest{Code: "l3", Name: "三级", RiskOrder: 3}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	dataType, err := definitions.createTypeWithoutBaseline(models.SensitiveDataTypeRequest{Code: "phone", Name: "手机号", SecurityClassificationID: classification.ID, DefaultSecurityGradeID: grade.ID}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := definitions.CreateDetector(models.DetectorRequest{CapabilityKey: models.FindingDetectorPhoneMetadataV2, SensitiveDataTypeID: dataType.ID, ConfidenceThreshold: 0.9}, 7, 11); err != nil {
		t.Fatal(err)
	}
	if _, err := definitions.CreateBaseline(models.ProtectionBaselineRequest{SensitiveDataTypeID: dataType.ID, SecurityGradeID: grade.ID, Effect: dataprotection.EffectMask, Algorithm: dataprotection.AlgorithmKeepPrefixSuffixV2, Parameters: map[string]any{"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"}, AllowedAlgorithms: []string{dataprotection.AlgorithmKeepPrefixSuffixV2}, InvalidValueEffect: dataprotection.EffectSuppress}, 7, 11); err != nil {
		t.Fatal(err)
	}

	enrollments := NewEnrollmentService(db, testEnrollmentIdentity)
	created, err := enrollments.Create(context.Background(), 7, 11, testDataItemEnrollmentRequest(2, resourcetree.TypeTable, "outdoor.ods_outdoor_activity_members"))
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range allRequiredProtectionOwners() {
		changes, err := enrollments.ListChanges(context.Background(), 7, owner, "", 20)
		if err != nil {
			t.Fatal(err)
		}
		if err := enrollments.Acknowledge(context.Background(), 7, owner, changes.NextCursor); err != nil {
			t.Fatal(err)
		}
	}
	fields := []datatype.FieldInfo{
		{Name: "activity_id", Type: datatype.FieldTypeString, Nullable: false},
		{Name: "members__emergency_contact", Type: datatype.FieldTypeString, Nullable: true},
	}
	hash, err := dataprotection.TableSchemaSnapshotHash(fields)
	if err != nil {
		t.Fatal(err)
	}
	facts := &dataprotection.DataItemSecurityFacts{
		SchemaVersion:      dataprotection.DataItemSecurityFactsSchemaV1,
		ItemFingerprint:    created.Target.ResourceIdentity,
		ItemType:           "table",
		Fields:             fields,
		SourceSnapshotHash: hash,
		ObservedAt:         time.Now().UTC(),
	}
	factsFor := func(uint) SecurityFactsReader { return staticSecurityFactsReader{facts: facts} }
	discoveries := NewDiscoveryService(db, factsFor)
	execution, lease, err := discoveries.ClaimNext(context.Background(), "security-manual-assessment-test", time.Minute)
	if err != nil || execution == nil || lease == nil {
		t.Fatalf("claim = %#v/%#v, err=%v", execution, lease, err)
	}
	if err := discoveries.Execute(context.Background(), execution, *lease); err != nil {
		t.Fatal(err)
	}
	listedFindings, err := discoveries.ListFindings(context.Background(), 7, FindingListFilter{EnrollmentID: created.ID, SourceSnapshotHash: hash, DiscoveryExecutionID: execution.ExecutionID}, 1, 20)
	if err != nil || listedFindings.Total != 0 {
		t.Fatalf("automatic findings = %#v, err=%v", listedFindings, err)
	}

	assessments := NewAssessmentService(db, factsFor)
	components, err := assessments.ListComponents(context.Background(), 7, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if components.SourceSnapshotHash != hash || len(components.Data) != 2 || components.Data[1].Component.Key != "members__emergency_contact" {
		t.Fatalf("component options = %#v", components)
	}
	currentEnrollment, err := enrollments.Get(context.Background(), 7, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := assessments.CreateManual(context.Background(), 7, 21, models.CreateManualAssessmentRequest{
		EnrollmentID: created.ID, EnrollmentVersion: currentEnrollment.Version + 1,
		ComponentKey: "members__emergency_contact", SensitiveDataTypeID: dataType.ID,
		SecurityGradeID: grade.ID, Rationale: "陈旧纳管版本不得创建正式结论",
	}); !errors.Is(err, repository.ErrVersionConflict) {
		t.Fatalf("stale manual assessment error = %v", err)
	}
	createdAssessment, err := assessments.CreateManual(context.Background(), 7, 21, models.CreateManualAssessmentRequest{
		EnrollmentID: created.ID, EnrollmentVersion: currentEnrollment.Version,
		ComponentKey: "members__emergency_contact", SensitiveDataTypeID: dataType.ID,
		SecurityGradeID: grade.ID, Rationale: "业务负责人确认该字段保存紧急联系电话",
	})
	if err != nil {
		t.Fatal(err)
	}
	if createdAssessment.Current.SourceKind != models.AssessmentRevisionSourceManual || createdAssessment.Current.Conclusion != models.AssessmentConclusionSensitive || createdAssessment.Current.SourceFindingID != nil || createdAssessment.Current.Component.Key != "members__emergency_contact" {
		t.Fatalf("manual assessment = %#v", createdAssessment)
	}
	components, err = assessments.ListComponents(context.Background(), 7, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(components.Data) != 1 || components.Data[0].Component.Key != "activity_id" {
		t.Fatalf("assessed component must not remain selectable: %#v", components.Data)
	}
	filtered, err := assessments.List(context.Background(), 7, created.ID, 1, 20)
	if err != nil || filtered.Total != 1 || filtered.Data[0].ID != createdAssessment.ID {
		t.Fatalf("filtered assessments = %#v, err=%v", filtered, err)
	}
	managerChanges, err := enrollments.ListChanges(context.Background(), 7, "manager", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	latest := managerChanges.Changes[len(managerChanges.Changes)-1].Projection
	if latest == nil || latest.State != dataprotection.ProjectionStateActive || managerProjectionRule(t, latest, managerPreviewAction).Component.Key != "members__emergency_contact" {
		t.Fatalf("manual manager projection = %#v", latest)
	}

	revoked, err := assessments.Revoke(context.Background(), 7, 22, createdAssessment.ID, models.RevokeAssessmentRequest{
		Version: createdAssessment.Version, Rationale: "核对源系统字典后确认该字段不是电话号码",
	})
	if err != nil {
		t.Fatal(err)
	}
	if revoked.Version != 2 || revoked.Current.Revision != 2 || revoked.Current.Conclusion != models.AssessmentConclusionNotSensitive || revoked.Current.SourceKind != models.AssessmentRevisionSourceManual || len(revoked.History) != 2 {
		t.Fatalf("revoked assessment = %#v", revoked)
	}
	components, err = assessments.ListComponents(context.Background(), 7, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(components.Data) != 1 || components.Data[0].Component.Key != "activity_id" {
		t.Fatalf("previously assessed component must not return after revoke: %#v", components.Data)
	}
	managerChanges, err = enrollments.ListChanges(context.Background(), 7, "manager", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	latest = managerChanges.Changes[len(managerChanges.Changes)-1].Projection
	if latest == nil || latest.State != dataprotection.ProjectionStateEnrolling || len(latest.Rules) != 0 {
		t.Fatalf("projection after revoke = %#v", latest)
	}
	if _, err := assessments.Revoke(context.Background(), 7, 22, createdAssessment.ID, models.RevokeAssessmentRequest{Version: revoked.Version, Rationale: "重复撤销"}); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("duplicate revoke error = %v", err)
	}
	restored, err := assessments.Revise(context.Background(), 7, 23, createdAssessment.ID, models.AssessmentRevisionRequest{
		Version: revoked.Version, SensitiveDataTypeID: dataType.ID, SecurityGradeID: grade.ID,
		Rationale: "补充核对业务字典后重新认定为敏感字段",
	})
	if err != nil {
		t.Fatal(err)
	}
	if restored.Version != 3 || restored.Current.Revision != 3 || restored.Current.Conclusion != models.AssessmentConclusionSensitive || restored.Current.CreatedBy != 23 || len(restored.History) != 3 {
		t.Fatalf("restored assessment = %#v", restored)
	}
	if _, err := assessments.Revoke(context.Background(), 7, 24, restored.ID, models.RevokeAssessmentRequest{
		Version: 2, Rationale: "陈旧版本不得撤销最新结论",
	}); !errors.Is(err, repository.ErrVersionConflict) {
		t.Fatalf("stale assessment revoke error = %v", err)
	}
	afterConflict, err := assessments.Get(context.Background(), 7, restored.ID)
	if err != nil || afterConflict.Version != 3 || afterConflict.CurrentRevision != 3 || len(afterConflict.History) != 3 {
		t.Fatalf("assessment changed after stale revoke = %#v, err=%v", afterConflict, err)
	}
	managerChanges, err = enrollments.ListChanges(context.Background(), 7, "manager", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	latest = managerChanges.Changes[len(managerChanges.Changes)-1].Projection
	if latest == nil || latest.State != dataprotection.ProjectionStateActive || managerProjectionRule(t, latest, managerPreviewAction).Component.Key != "members__emergency_contact" {
		t.Fatalf("restored manager projection = %#v", latest)
	}
}

func prepareReviewablePhoneFinding(t *testing.T) (*gorm.DB, *EnrollmentService, models.SensitiveFinding, *models.SensitiveDataType, *models.SecurityGrade) {
	t.Helper()
	return prepareReviewablePhoneFindingOnDB(t, openSecurityTestDB(t))
}

func prepareReviewablePhoneFindingOnDB(t *testing.T, db *gorm.DB) (*gorm.DB, *EnrollmentService, models.SensitiveFinding, *models.SensitiveDataType, *models.SecurityGrade) {
	t.Helper()
	enrollments, created, dataType, grade := preparePhoneEnrollment(t, db, resourcetree.TypeCollection)
	fields := []datatype.FieldInfo{
		{Name: "userInfo", Path: []string{"userInfo"}, Type: datatype.FieldTypeJSON, Nullable: true},
		{Name: "userInfo.phone", Path: []string{"userInfo", "phone"}, Type: datatype.FieldTypeString, Nullable: true},
	}
	return db, enrollments, discoverPhoneFinding(t, db, created, fields), dataType, grade
}

func preparePhoneEnrollment(t *testing.T, db *gorm.DB, itemType resourcetree.ResourceType) (*EnrollmentService, *models.ProtectionEnrollmentResponse, *models.SensitiveDataType, *models.SecurityGrade) {
	t.Helper()
	definitions := newTestDefinitionService(db)
	classification, err := definitions.CreateClassification(models.DefinitionRequest{Code: "personal", Name: "个人信息"}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	grade, err := definitions.CreateGrade(models.DefinitionRequest{Code: "l3", Name: "三级", RiskOrder: 3}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	dataType, err := definitions.createTypeWithoutBaseline(models.SensitiveDataTypeRequest{Code: "phone", Name: "手机号", SecurityClassificationID: classification.ID, DefaultSecurityGradeID: grade.ID}, 7, 11)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := definitions.CreateBaseline(models.ProtectionBaselineRequest{SensitiveDataTypeID: dataType.ID, SecurityGradeID: grade.ID, Effect: dataprotection.EffectMask, Algorithm: dataprotection.AlgorithmKeepPrefixSuffixV2, Parameters: map[string]any{"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"}, AllowedAlgorithms: []string{dataprotection.AlgorithmKeepPrefixSuffixV2}, InvalidValueEffect: dataprotection.EffectSuppress}, 7, 11); err != nil {
		t.Fatal(err)
	}
	if _, err := definitions.CreateDetector(models.DetectorRequest{CapabilityKey: models.FindingDetectorPhoneMetadataV2, SensitiveDataTypeID: dataType.ID, ConfidenceThreshold: 0.9}, 7, 11); err != nil {
		t.Fatal(err)
	}
	enrollments := NewEnrollmentService(db, testEnrollmentIdentity)
	created, err := enrollments.Create(context.Background(), 7, 11, testDataItemEnrollmentRequest(11, itemType, "Outdoor.Persons"))
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range allRequiredProtectionOwners() {
		changes, err := enrollments.ListChanges(context.Background(), 7, owner, "", 20)
		if err != nil {
			t.Fatal(err)
		}
		if err := enrollments.Acknowledge(context.Background(), 7, owner, changes.NextCursor); err != nil {
			t.Fatal(err)
		}
	}
	return enrollments, created, dataType, grade
}

func discoverPhoneFinding(t *testing.T, db *gorm.DB, created *models.ProtectionEnrollmentResponse, fields []datatype.FieldInfo) models.SensitiveFinding {
	t.Helper()
	findings, err := runPhoneDiscovery(t, db, created, fields)
	if err != nil || len(findings) != 1 {
		t.Fatalf("findings = %#v, err=%v", findings, err)
	}
	return findings[0].SensitiveFinding
}

func runPhoneDiscovery(t *testing.T, db *gorm.DB, created *models.ProtectionEnrollmentResponse, fields []datatype.FieldInfo) ([]models.SensitiveFindingResponse, error) {
	t.Helper()
	hash, err := dataprotection.TableSchemaSnapshotHash(fields)
	if err != nil {
		t.Fatal(err)
	}
	facts := &dataprotection.DataItemSecurityFacts{SchemaVersion: dataprotection.DataItemSecurityFactsSchemaV1, ItemFingerprint: created.Target.ResourceIdentity, ItemType: created.TargetSnapshot.ItemType, Fields: fields, SourceSnapshotHash: hash, ObservedAt: time.Now().UTC()}
	discoveries := NewDiscoveryService(db, func(uint) SecurityFactsReader { return staticSecurityFactsReader{facts: facts} })
	execution, lease, err := discoveries.ClaimNext(context.Background(), "security-review-test", time.Minute)
	if err != nil || execution == nil || lease == nil {
		t.Fatalf("claim = %#v/%#v, err=%v", execution, lease, err)
	}
	if err := discoveries.Execute(context.Background(), execution, *lease); err != nil {
		return nil, err
	}
	findings, err := discoveries.ListFindings(context.Background(), 7, FindingListFilter{EnrollmentID: created.ID, SourceSnapshotHash: hash, DiscoveryExecutionID: execution.ExecutionID}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	return findings.Data, nil
}

func TestIcebergDecimalRediscoveryRequiresReview(t *testing.T) {
	f := datatype.IcebergReadField{TableUUID: "03c792ad-0641-4f86-9591-96412c90a35e", FieldID: 7, Name: "amount", Type: datatype.FieldTypeDecimal, Decimal: datatype.IcebergDecimal{Precision: 19, Scale: 2}}
	component := dataprotection.Component{Key: "amount", ValueType: "decimal", Path: []dataprotection.PathSegment{{Name: "amount", Container: "scalar"}}}
	fingerprint, err := dataprotection.ComponentSchemaFingerprint([]datatype.FieldInfo{f.SourceInfo()}, component)
	if err != nil {
		t.Fatal(err)
	}
	component.SchemaFingerprint = fingerprint
	raw, err := json.Marshal(dataprotection.Projection{Rules: []dataprotection.Rule{{Action: managerPreviewAction, Component: component}}})
	if err != nil {
		t.Fatal(err)
	}
	previous := models.ProtectionProjectionRecord{ProjectionPayload: string(raw)}
	check := func() error { return checkIcebergRediscovery(previous, nil, []datatype.FieldInfo{f.SourceInfo()}) }
	if err := check(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []datatype.IcebergDecimal{{Precision: 20, Scale: 2}, {Precision: 19, Scale: 3}, {}} {
		f.Decimal = d
		if !errors.Is(check(), errIcebergPreviousFindingReview) {
			t.Fatal("previous finding accepted", d)
		}
	}
}

func assertIcebergRediscoveryRequiresReview(t *testing.T, db *gorm.DB) {
	t.Helper()
	const table = "03c792ad-0641-4f86-9591-96412c90a35e"
	field := func(name string, id int) datatype.FieldInfo {
		return datatype.FieldInfo{Name: name, Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: table, FieldID: id}}
	}
	enrollments, created, _, _ := preparePhoneEnrollment(t, db, resourcetree.TypeTable)
	first := []datatype.FieldInfo{field("phone", 1)}
	discoverPhoneFinding(t, db, created, first)
	enqueue := func() string {
		t.Helper()
		current, err := enrollments.Get(t.Context(), 7, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		execution, err := enrollments.CreateDiscoveryExecution(t.Context(), 7, 11, created.ID, models.CreateProtectionDiscoveryExecutionRequest{Version: current.Version})
		if err != nil {
			t.Fatal(err)
		}
		return execution.ExecutionID
	}
	preview := func() *dataprotection.Projection {
		t.Helper()
		changes, err := enrollments.ListChanges(t.Context(), 7, managerProtectionOwner, "", 30)
		if err != nil || len(changes.Changes) == 0 {
			t.Fatalf("preview changes: %v", err)
		}
		return changes.Changes[len(changes.Changes)-1].Projection
	}
	// Adding an unrelated column leaves the provisional rule intact.
	enqueue()
	fields := []datatype.FieldInfo{field("note", 2), field("phone", 1)}
	discoverPhoneFinding(t, db, created, fields)
	original := preview()
	otherTable := field("phone", 1)
	otherTable.Iceberg.TableUUID = "ada78de7-6a29-4ad7-b7b1-abfccaf13387"
	replaced := []datatype.FieldInfo{field("note", 2), field("phone", 3)}
	for _, changed := range [][]datatype.FieldInfo{replaced, {otherTable}, {field("note", 2)}, {field("mobile", 1), field("phone", 2)}} {
		execution := enqueue()
		if _, err := runPhoneDiscovery(t, db, created, changed); err == nil {
			t.Fatal("unexpected replacement of an unreviewed protected field")
		}
		if result := storedDiscoveryEventExecution(t, db, execution); result.ErrorDetails["error_code"] != "iceberg_previous_finding_review_required" {
			t.Fatalf("rediscovery failure: %v", result.ErrorDetails)
		}
		if got := preview(); got.Revision != original.Revision {
			t.Fatal("blocked discovery replaced the current protection projection")
		}
	}
	assessments := NewAssessmentService(db, nil)
	confirm := func(finding models.SensitiveFinding) *models.ResourceSecurityAssessmentResponse {
		t.Helper()
		result, err := assessments.ReviewFinding(t.Context(), 7, 21, finding.ID, models.FindingReviewRequest{Decision: models.FindingReviewDecisionConfirm, Rationale: "确认当前版本的敏感字段"})
		if err != nil {
			t.Fatal(err)
		}
		return result.Assessment
	}
	// A formal decision on one changed component must not discard a
	// different component's pending review, even when it has disappeared.
	enqueue()
	fields = append(fields, field("mobile", 4))
	findings, err := runPhoneDiscovery(t, db, created, fields)
	if err != nil || len(findings) != 2 {
		t.Fatalf("expected both provisional findings, got %v, %v", findings, err)
	}
	byKey := make(map[string]models.SensitiveFinding)
	for _, finding := range findings {
		byKey[finding.ComponentKey] = finding.SensitiveFinding
	}
	assessment := confirm(byKey["phone"])
	execution := enqueue()
	if _, err := runPhoneDiscovery(t, db, created, replaced); err == nil || storedDiscoveryEventExecution(t, db, execution).ErrorDetails["error_code"] != "iceberg_previous_finding_review_required" {
		t.Fatalf("missing review of the other provisional field: %v", err)
	}
	if _, err := assessments.ReviewFinding(t.Context(), 7, 21, byKey["mobile"].ID, models.FindingReviewRequest{Decision: models.FindingReviewDecisionReject, Rationale: "复核后确认不是敏感字段"}); err != nil {
		t.Fatal(err)
	}
	requests := NewAccessRequestService(db, testAccessActorResolver)
	until := time.Now().UTC().Truncate(time.Microsecond).Add(time.Hour)
	request, err := requests.Create(t.Context(), 7, 41, models.CreateProtectionAccessRequest{AssessmentID: assessment.ID, Scopes: []models.ProtectionAccessScope{{ConsumerOwner: managerProtectionOwner, Action: managerPreviewAction}}, RequestedExpiresAt: until, Rationale: "核对当前字段"})
	if err != nil {
		t.Fatal(err)
	}
	approved, err := requests.Decide(t.Context(), 7, 42, request.ID, models.DecideProtectionAccessRequest{Version: request.Version, Decision: "approve", ExpiresAt: until, Rationale: "仅原字段"})
	if err != nil || len(approved.Authorizations) != 1 {
		t.Fatalf("approve preview: %v", err)
	}
	subject := dataprotection.SubjectReference{Type: "user", ID: "41"}
	check := func(fields []datatype.FieldInfo, want string) {
		t.Helper()
		rules, err := dataprotection.ValidateTableProjection(*preview(), managerPreviewAction, fields, time.Now())
		if want == "" {
			if !errors.Is(err, dataprotection.ErrSchemaMismatch) {
				t.Fatalf("expected identity mismatch, got %v", err)
			}
			return
		}
		if err != nil || len(rules) != 1 || rules[0].EffectiveDecision(subject, time.Now()).Effect != want {
			t.Fatalf("preview decision, want %s, got %#v, %v", want, rules, err)
		}
	}
	check(fields, dataprotection.EffectAllow)
	check(replaced, "")
	enqueue()
	latest := discoverPhoneFinding(t, db, created, replaced)
	check(replaced, "")
	reviewed := confirm(latest)
	if reviewed.ID != assessment.ID || reviewed.CurrentRevision != assessment.CurrentRevision+1 {
		t.Fatal("new identity must have a new formal revision")
	}
	check(replaced, dataprotection.EffectMask)
	grant, err := NewExemptionService(db).Get(t.Context(), 7, approved.Authorizations[0].ExemptionID)
	if err != nil || grant.EffectiveState != models.ProtectionExemptionStateSuperseded {
		t.Fatalf("old plaintext exemption survived review: %#v, %v", grant, err)
	}
}
