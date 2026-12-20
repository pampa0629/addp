package repository

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	commonAPI "github.com/addp/common/api"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/quality/internal/models"
	"github.com/addp/quality/internal/testsupport"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestIssueReconcileIsIdempotentAndReopensResolvedIssues(t *testing.T) {
	db := newIssueRepositoryTestDB(t)
	repo := NewIssueRepository(db)
	failed := models.IssueObservation{TargetKey: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		PlanID: 12, RuleKey: "00000000-0000-4000-8000-000000000001", RuleType: "not_null", Severity: "error", Message: "required",
		ColumnName: "email", Table: "users", SchemaName: "public", EngineID: 3,
		FailedCount: 2, TotalCount: 10, PassRate: 80,
	}
	firstSeen := time.Date(2026, 7, 16, 12, 0, 0, 0, time.UTC)
	if err := repo.Reconcile(context.Background(), 7, "execution-1", []models.IssueObservation{failed}, firstSeen); err != nil {
		t.Fatalf("first Reconcile: %v", err)
	}
	var issue models.Issue
	if err := db.Where("tenant_id = ? AND plan_id = ?", 7, failed.PlanID).First(&issue).Error; err != nil {
		t.Fatalf("load first issue: %v", err)
	}
	if issue.Status != "open" || issue.ExecutionID != "execution-1" || issue.LastExecutionID != "execution-1" {
		t.Fatalf("first issue = %#v", issue)
	}
	issueID := issue.ID

	failed.FailedCount = 3
	failed.PassRate = 70
	secondSeen := firstSeen.Add(time.Hour)
	if err := repo.Reconcile(context.Background(), 7, "execution-2", []models.IssueObservation{failed}, secondSeen); err != nil {
		t.Fatalf("second Reconcile: %v", err)
	}
	var count int64
	if err := db.Model(&models.Issue{}).Where("tenant_id = ? AND plan_id = ?", 7, failed.PlanID).Count(&count).Error; err != nil {
		t.Fatalf("count issues: %v", err)
	}
	if count != 1 {
		t.Fatalf("issue count = %d, want 1", count)
	}
	issue = models.Issue{}
	if err := db.First(&issue, issueID).Error; err != nil {
		t.Fatalf("reload updated issue: %v", err)
	}
	if issue.Status != "open" || issue.ExecutionID != "execution-1" || issue.LastExecutionID != "execution-2" || issue.FailedCount != 3 || issue.PassRate != 70 {
		t.Fatalf("updated issue = %#v", issue)
	}

	passed := failed
	passed.Passed = true
	resolvedAt := secondSeen.Add(time.Hour)
	if err := repo.Reconcile(context.Background(), 7, "execution-3", []models.IssueObservation{passed}, resolvedAt); err != nil {
		t.Fatalf("resolve Reconcile: %v", err)
	}
	issue = models.Issue{}
	if err := db.First(&issue, issueID).Error; err != nil {
		t.Fatalf("reload resolved issue: %v", err)
	}
	if issue.Status != "resolved" || issue.LastExecutionID != "execution-3" || issue.ResolvedAt == nil || issue.ResolvedBy != nil || issue.ResolutionNote != "" {
		t.Fatalf("resolved issue = %#v", issue)
	}

	if err := repo.Reconcile(context.Background(), 7, "execution-4", []models.IssueObservation{failed}, resolvedAt.Add(time.Hour)); err != nil {
		t.Fatalf("reopen Reconcile: %v", err)
	}
	issue = models.Issue{}
	if err := db.First(&issue, issueID).Error; err != nil {
		t.Fatalf("reload reopened issue: %v", err)
	}
	if issue.Status != "open" || issue.ExecutionID != "execution-1" || issue.LastExecutionID != "execution-4" || issue.ResolvedAt != nil || issue.ResolutionNote != "" {
		t.Fatalf("reopened issue = %#v", issue)
	}
}

func TestIssueReconcileKeepsRulesInOneApplicationIndependent(t *testing.T) {
	db := newIssueRepositoryTestDB(t)
	repo := NewIssueRepository(db)
	firstSeen := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	observations := []models.IssueObservation{
		{TargetKey: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", PlanID: 12, RuleKey: "00000000-0000-4000-8000-000000000001", RuleType: "format", Severity: "error", ColumnName: "email", Table: "users", SchemaName: "public", EngineID: 3, FailedCount: 2, TotalCount: 10, PassRate: 80},
		{TargetKey: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", PlanID: 12, RuleKey: "00000000-0000-4000-8000-000000000002", RuleType: "format", Severity: "warning", ColumnName: "email", Table: "users", SchemaName: "public", EngineID: 3, FailedCount: 1, TotalCount: 10, PassRate: 90},
	}
	if err := repo.Reconcile(context.Background(), 7, "execution-1", observations, firstSeen); err != nil {
		t.Fatalf("first Reconcile: %v", err)
	}

	observations[0].Passed = true
	observations[0].FailedCount = 0
	observations[0].PassRate = 100
	if err := repo.Reconcile(context.Background(), 7, "execution-2", observations, firstSeen.Add(time.Hour)); err != nil {
		t.Fatalf("second Reconcile: %v", err)
	}

	var issues []models.Issue
	if err := db.Where("tenant_id = ? AND plan_id = ?", 7, 12).Order("rule_key ASC").Find(&issues).Error; err != nil {
		t.Fatalf("load independent issues: %v", err)
	}
	if len(issues) != 2 || issues[0].Status != "resolved" || issues[1].Status != "open" {
		t.Fatalf("independent issues = %#v", issues)
	}
}

func TestIssueUpdateStatusRequiresNoteAndOpenState(t *testing.T) {
	db := newIssueRepositoryTestDB(t)
	repo := NewIssueRepository(db)
	issue := models.Issue{TenantID: 8, ExecutionID: "execution-1", LastExecutionID: "execution-1", PlanID: 13, RuleKey: "00000000-0000-4000-8000-000000000001", RuleType: "unique", Severity: "error", ColumnName: "id", Table: "users", SchemaName: "public", EngineID: 3, Status: "open"}
	if err := repo.Create(&issue); err != nil {
		t.Fatalf("create issue: %v", err)
	}
	if _, err := repo.UpdateStatus(context.Background(), issue.ID, issue.TenantID, 99, issue.Version, "resolved", "  "); !errors.Is(err, commonAPI.ErrBadRequest) {
		t.Fatalf("blank note error = %v, want bad request", err)
	}
	if _, err := repo.UpdateStatus(context.Background(), issue.ID, issue.TenantID, 99, issue.Version, "resolved", "fixed source data"); err != nil {
		t.Fatalf("resolve issue: %v", err)
	}
	issue = models.Issue{}
	if err := db.First(&issue, 1).Error; err != nil {
		t.Fatalf("reload manually resolved issue: %v", err)
	}
	if issue.ResolvedAt == nil || issue.ResolvedBy == nil || *issue.ResolvedBy != 99 || issue.ResolutionNote != "fixed source data" {
		t.Fatalf("manual resolution audit = %#v", issue)
	}
	if _, err := repo.UpdateStatus(context.Background(), issue.ID, issue.TenantID, 99, issue.Version, "accepted", "second transition"); !errors.Is(err, commonAPI.ErrConflict) {
		t.Fatalf("second transition error = %v, want conflict", err)
	}
	if _, err := repo.UpdateStatus(context.Background(), issue.ID, issue.TenantID, 99, issue.Version, "invalid", "note"); !errors.Is(err, commonAPI.ErrBadRequest) {
		t.Fatalf("invalid status error = %v, want bad request", err)
	}
}

func newIssueRepositoryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS quality").Error; err != nil {
		t.Fatalf("attach quality schema: %v", err)
	}
	if err := db.Exec(`CREATE TABLE quality.issues (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		owner_domain_id INTEGER,
		execution_id TEXT NOT NULL,
		last_execution_id TEXT NOT NULL,
			plan_id INTEGER NOT NULL,
			target_key TEXT,
			rule_key TEXT NOT NULL,
		rule_type TEXT NOT NULL,
		severity TEXT NOT NULL DEFAULT 'error',
		message TEXT,
		column_name TEXT NOT NULL,
		table_name TEXT NOT NULL,
		schema_name TEXT,
		engine_id INTEGER NOT NULL,
		failed_count INTEGER NOT NULL DEFAULT 0,
		total_count INTEGER NOT NULL DEFAULT 0,
		pass_rate REAL NOT NULL DEFAULT 100,
		detail BLOB,
		status TEXT NOT NULL DEFAULT 'open',
		resolved_at DATETIME,
		resolved_by INTEGER,
		resolution_note TEXT,
		last_observed_at DATETIME,
		created_at DATETIME,
		updated_at DATETIME,
			UNIQUE (tenant_id, plan_id, target_key, rule_key)
	)`).Error; err != nil {
		t.Fatalf("create quality issues table: %v", err)
	}
	testsupport.EnsureIssueAcceptance(t, db)
	return db
}

func TestConcurrentIssueCreationReusesWinner(t *testing.T) {
	db := newIssueRepositoryTestDB(t)
	repo := NewIssueRepository(db)
	observation := models.IssueObservation{TargetKey: strings.Repeat("a", 64), PlanID: 12, RuleKey: "00000000-0000-4000-8000-000000000001", RuleType: "not_null", Severity: "error", FailedCount: 2, TotalCount: 10}
	record := func(id string) error {
		return repo.Reconcile(t.Context(), 7, id, []models.IssueObservation{observation}, time.Now().UTC())
	}
	if err := record("first"); err != nil {
		t.Fatal(err)
	}
	db.TranslateError = true
	databasetest.ConcurrentInsert(t, db, "issues", "uq_quality_issue_rule")
	observation.FailedCount = 3
	if err := record("first"); err != nil {
		t.Fatal(err)
	}
	var issue models.Issue
	if err := db.First(&issue).Error; err != nil || issue.Version != 1 || issue.FailedCount != 2 {
		t.Fatalf("duplicate changed winner: %v %+v", err, issue)
	}
	if err := record("second"); err != nil {
		t.Fatal(err)
	}
	var rows []models.Issue
	if err := db.Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].ID != issue.ID || rows[0].Version != 2 || rows[0].FailedCount != 3 || rows[0].ExecutionID != "first" || rows[0].LastExecutionID != "second" {
		t.Fatalf("latest observation lost winner: %v %+v", err, rows)
	}
}
