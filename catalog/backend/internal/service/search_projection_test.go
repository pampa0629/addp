package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/addp/catalog/internal/models"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type projectionRecordNotFoundCaptureLogger struct {
	recordNotFoundCount int
}

func (capture *projectionRecordNotFoundCaptureLogger) LogMode(logger.LogLevel) logger.Interface {
	return capture
}
func (capture *projectionRecordNotFoundCaptureLogger) Info(context.Context, string, ...interface{}) {}
func (capture *projectionRecordNotFoundCaptureLogger) Warn(context.Context, string, ...interface{}) {}
func (capture *projectionRecordNotFoundCaptureLogger) Error(context.Context, string, ...interface{}) {
}
func (capture *projectionRecordNotFoundCaptureLogger) Trace(_ context.Context, _ time.Time, _ func() (string, int64), err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		capture.recordNotFoundCount++
	}
}

type fakeCatalogSearchProjection struct {
	document   *CatalogSearchDocument
	documents  []CatalogSearchDocument
	deleted    string
	err        error
	upsertHook func(CatalogSearchDocument) error
}

func (f *fakeCatalogSearchProjection) Upsert(_ context.Context, document CatalogSearchDocument) error {
	if f.err != nil {
		return f.err
	}
	if f.upsertHook != nil {
		if err := f.upsertHook(document); err != nil {
			return err
		}
	}
	f.document = &document
	f.documents = append(f.documents, document)
	return nil
}

func (f *fakeCatalogSearchProjection) Delete(_ context.Context, id string) error {
	if f.err != nil {
		return f.err
	}
	f.deleted = id
	return nil
}

func TestProjectionWorkerBuildsOwnerScopedSearchDocumentAndCompletesTask(t *testing.T) {
	db := openCatalogServiceTestDB(t)
	entry, component := createEditableCatalogEntry(t, db, 7)
	name, description := "Customer orders", "Trusted order facts"
	if err := db.Model(&models.Entry{}).Where("id = ?", entry.ID).Updates(map[string]interface{}{
		"business_name": name, "business_description": description, "updated_at": time.Now().UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.SemanticAssociation{
		ID: uuid.New(), TenantID: 7, CatalogEntryID: entry.ID, SemanticType: models.SemanticTypeDomain,
		SemanticID: 9007199254740993, RelationRole: models.SemanticRolePrimary, ObservedVersion: 3,
		ObservedSnapshot: map[string]interface{}{"name": "Sales"}, VerifiedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.Responsibility{
		ID: uuid.New(), TenantID: 7, CatalogEntryID: entry.ID, Role: models.ResponsibilityRoleAccountableDepartment,
		SubjectType: models.ResponsibilitySubjectDepartment, SubjectID: 9007199254740994,
		Status: models.ResponsibilityStatusActive, ObservedSnapshot: map[string]interface{}{"name": "Data Office"}, VerifiedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ProjectionTask{
		TenantID: 7, CatalogEntryID: entry.ID, Projection: "catalog_entries", Status: "pending", AvailableAt: time.Now().UTC().Add(-time.Second),
	}).Error; err != nil {
		t.Fatal(err)
	}

	projection := &fakeCatalogSearchProjection{}
	if err := NewProjectionWorker(db, projection, time.Second).ProcessNext(context.Background()); err != nil {
		t.Fatalf("process projection: %v", err)
	}
	if projection.document == nil || projection.document.ID != entry.ID.String() || projection.document.BusinessName != name ||
		projection.document.PrimaryDomainID != "9007199254740993" || projection.document.AccountableDepartmentID != "9007199254740994" ||
		len(projection.document.ComponentNames) != 1 || projection.document.ComponentNames[0] != component.DisplayName {
		t.Fatalf("document = %#v", projection.document)
	}
	var taskCount int64
	if err := db.Model(&models.ProjectionTask{}).Where("catalog_entry_id = ?", entry.ID).Count(&taskCount).Error; err != nil {
		t.Fatal(err)
	}
	if taskCount != 0 {
		t.Fatalf("completed projection tasks = %d", taskCount)
	}
}

func TestProjectionWorkerEmptyQueueDoesNotTraceRecordNotFound(t *testing.T) {
	db := openCatalogServiceTestDB(t)
	capture := &projectionRecordNotFoundCaptureLogger{}
	db = db.Session(&gorm.Session{Logger: capture})

	if err := NewProjectionWorker(db, &fakeCatalogSearchProjection{}, time.Second).ProcessNext(context.Background()); err != nil {
		t.Fatalf("process empty projection queue: %v", err)
	}
	if capture.recordNotFoundCount != 0 {
		t.Fatalf("empty projection queue traced record not found %d times", capture.recordNotFoundCount)
	}
}

func TestProjectionWorkerDrainsAvailableQueueWithoutPollingDelay(t *testing.T) {
	db := openCatalogServiceTestDB(t)
	first, _ := createEditableCatalogEntry(t, db, 7)
	second, _ := createEditableCatalogEntry(t, db, 7)
	for _, entry := range []models.Entry{first, second} {
		if err := db.Create(&models.ProjectionTask{
			TenantID: entry.TenantID, CatalogEntryID: entry.ID, Projection: "search", Status: "pending",
			AvailableAt: time.Now().UTC().Add(-time.Second),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	projection := &fakeCatalogSearchProjection{}
	worker := NewProjectionWorker(db, projection, time.Hour)
	if err := worker.drain(ctx); err != nil {
		t.Fatal(err)
	}
	if len(projection.documents) != 2 || projection.documents[0].ID != first.ID.String() || projection.documents[1].ID != second.ID.String() {
		t.Fatalf("unexpected drain order: %+v", projection.documents)
	}
	if processed, err := worker.processNext(ctx); err != nil || processed {
		t.Fatalf("empty projection queue: processed=%v err=%v", processed, err)
	}
}

func TestProjectionWorkerDeletesMergedEntryAndRetriesFailure(t *testing.T) {
	t.Run("merged entry", func(t *testing.T) {
		db := openCatalogServiceTestDB(t)
		entry, _ := createEditableCatalogEntry(t, db, 8)
		mergedInto, _ := createEditableCatalogEntry(t, db, 8)
		if err := db.Model(&models.Entry{}).Where("id = ?", entry.ID).Updates(map[string]interface{}{
			"entry_status": models.EntryStatusMerged, "merged_into_entry_id": mergedInto.ID,
		}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&models.ProjectionTask{TenantID: 8, CatalogEntryID: entry.ID, Projection: "search", Status: "pending", AvailableAt: time.Now().UTC().Add(-time.Second)}).Error; err != nil {
			t.Fatal(err)
		}
		projection := &fakeCatalogSearchProjection{}
		if err := NewProjectionWorker(db, projection, time.Second).ProcessNext(context.Background()); err != nil {
			t.Fatal(err)
		}
		if projection.deleted != entry.ID.String() {
			t.Fatalf("deleted = %q", projection.deleted)
		}
	})

	t.Run("projection failure", func(t *testing.T) {
		db := openCatalogServiceTestDB(t)
		entry, _ := createEditableCatalogEntry(t, db, 9)
		if err := db.Create(&models.ProjectionTask{TenantID: 9, CatalogEntryID: entry.ID, Projection: "search", Status: "pending", AvailableAt: time.Now().UTC().Add(-time.Second)}).Error; err != nil {
			t.Fatal(err)
		}
		err := NewProjectionWorker(db, &fakeCatalogSearchProjection{err: errors.New("index unavailable")}, time.Second).ProcessNext(context.Background())
		if err == nil {
			t.Fatal("projection failure was ignored")
		}
		var task models.ProjectionTask
		if err := db.Where("catalog_entry_id = ?", entry.ID).First(&task).Error; err != nil {
			t.Fatal(err)
		}
		if task.Status != "pending" || task.AttemptCount != 1 || !task.AvailableAt.After(time.Now()) {
			t.Fatalf("retry task = %#v", task)
		}
	})
}

func TestProjectionWorkerRequeuesStaleDocumentAndCoalescesPendingTasks(t *testing.T) {
	exerciseProjectionRefresh(t, openCatalogServiceTestDB(t))
}

func exerciseProjectionRefresh(t *testing.T, db *gorm.DB) {
	t.Helper()
	entry, _ := createEditableCatalogEntry(t, db, 7)
	now := time.Now().UTC().Add(-time.Second)
	for _, projection := range []string{"search", "catalog_entries"} {
		if err := db.Create(&models.ProjectionTask{
			TenantID: 7, CatalogEntryID: entry.ID, Projection: projection, Status: "pending", AvailableAt: now,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	changed := false
	projection := &fakeCatalogSearchProjection{}
	projection.upsertHook = func(CatalogSearchDocument) error {
		if changed {
			return nil
		}
		changed = true
		return db.Model(&models.Entry{}).Where("tenant_id = ? AND id = ?", 7, entry.ID).
			Updates(map[string]interface{}{"version": 2, "business_name": "Updated orders", "updated_at": time.Now().UTC()}).Error
	}
	worker := NewProjectionWorker(db, projection, time.Second)
	if err := worker.ProcessNext(context.Background()); err != nil {
		t.Fatal(err)
	}
	var pending int64
	if err := db.Model(&models.ProjectionTask{}).Where("catalog_entry_id = ? AND status = ?", entry.ID, "pending").Count(&pending).Error; err != nil {
		t.Fatal(err)
	}
	if pending != 2 {
		t.Fatalf("stale projection tasks = %d, want 2", pending)
	}
	if err := worker.ProcessNext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.ProjectionTask{}).Where("catalog_entry_id = ?", entry.ID).Count(&pending).Error; err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("coalesced projection tasks = %d, want 0", pending)
	}
	if len(projection.documents) != 2 || projection.documents[0].BusinessName != "" || projection.documents[1].BusinessName != "Updated orders" {
		t.Fatalf("expected rebuilt document with latest name, got %+v", projection.documents)
	}
}

func TestProjectionSkipsBusyPageAndRecoversStaleTask(t *testing.T) {
	db := openCatalogServiceTestDB(t)
	now := time.Now().UTC()
	var busy []any
	for range 32 {
		task := models.ProjectionTask{TenantID: 8, CatalogEntryID: uuid.New(), Projection: "search", Status: "pending", AvailableAt: now}
		if err := db.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
		busy = append(busy, task.ID)
	}
	future := models.ProjectionTask{TenantID: 8, CatalogEntryID: uuid.New(), Projection: "search", Status: "pending", AvailableAt: now.Add(time.Hour)}
	stale := models.ProjectionTask{TenantID: 8, CatalogEntryID: uuid.New(), Projection: "search", Status: "processing", AvailableAt: now, UpdatedAt: now.Add(-2 * projectionLeaseTimeout)}
	if err := db.Create(&future).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&stale).Error; err != nil {
		t.Fatal(err)
	}
	databasetest.SimulateOceanBaseLocks(t, db, busy...)
	worker := NewProjectionWorker(db, &fakeCatalogSearchProjection{}, time.Second)
	got, err := worker.claimNext(t.Context())
	if err != nil || got == nil || got.ID != stale.ID {
		t.Fatalf("recovered projection: %+v, %v", got, err)
	}
	if got, err := worker.claimNext(t.Context()); err != nil || got != nil {
		t.Fatalf("claimed busy, active or future task: %+v, %v", got, err)
	}
}

func TestProjectionPreservesWorkQueuedDuringUpsert(t *testing.T) {
	db := openCatalogServiceTestDB(t)
	entry, _ := createEditableCatalogEntry(t, db, 7)
	now := time.Now().UTC().Add(-time.Second)
	task := models.ProjectionTask{TenantID: 7, CatalogEntryID: entry.ID, Projection: "search", Status: "pending", AvailableAt: now}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	other, _ := createEditableCatalogEntry(t, db, 7)
	keep := []models.ProjectionTask{
		{TenantID: 7, CatalogEntryID: other.ID, Projection: "search", Status: "pending", AvailableAt: now},
		{TenantID: 8, CatalogEntryID: entry.ID, Projection: "search", Status: "pending", AvailableAt: now},
		{TenantID: 7, CatalogEntryID: entry.ID, Projection: "search", Status: "pending", AvailableAt: now.Add(time.Hour)},
		{TenantID: 7, CatalogEntryID: entry.ID, Projection: "search", Status: "processing", AvailableAt: now},
	}
	if err := db.Create(&keep).Error; err != nil {
		t.Fatal(err)
	}
	late := models.ProjectionTask{TenantID: 7, CatalogEntryID: entry.ID, Projection: "catalog_entries", Status: "pending", AvailableAt: now}
	projection := &fakeCatalogSearchProjection{upsertHook: func(CatalogSearchDocument) error {
		return db.Create(&late).Error
	}}
	if err := NewProjectionWorker(db, projection, time.Hour).ProcessNext(t.Context()); err != nil {
		t.Fatal(err)
	}
	var remaining []models.ProjectionTask
	if err := db.Order("id").Find(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	keep = append(keep, late)
	if len(remaining) != len(keep) {
		t.Fatalf("expected %d preserved tasks, got %+v", len(keep), remaining)
	}
	for i, want := range keep {
		if remaining[i].ID != want.ID || remaining[i].Status != want.Status {
			t.Fatalf("task %d changed: %+v", want.ID, remaining[i])
		}
	}
}

func TestProjectionExpiredWorkerCannotCompleteOrReleaseNewClaim(t *testing.T) {
	exerciseProjectionReclaim(t, openCatalogServiceTestDB(t))
}

func exerciseProjectionReclaim(t *testing.T, db *gorm.DB) {
	t.Helper()
	entry, _ := createEditableCatalogEntry(t, db, 7)
	task := models.ProjectionTask{TenantID: 7, CatalogEntryID: entry.ID, Projection: "search", Status: "processing", AvailableAt: time.Now().UTC(), UpdatedAt: time.Now().UTC().Add(-2 * projectionLeaseTimeout)}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	worker := NewProjectionWorker(db, &fakeCatalogSearchProjection{}, time.Hour)
	claim, err := worker.claimNext(t.Context())
	if err != nil || claim == nil || claim.ID != task.ID {
		t.Fatalf("reclaim = %+v, err=%v", claim, err)
	}
	if err := worker.releaseFailed(t.Context(), task); err != nil {
		t.Fatal(err)
	}
	if err := worker.completeTask(t.Context(), projectionClaim{ProjectionTask: task}, entry.Version, false); err != nil {
		t.Fatal(err)
	}
	var current models.ProjectionTask
	if err := db.First(&current, task.ID).Error; err != nil || current.Status != "processing" || current.AttemptCount != 0 {
		t.Fatalf("replacement claim = %+v, err=%v", current, err)
	}
	var repairs int64
	if err := db.Model(&models.ProjectionTask{}).Where("catalog_entry_id = ? AND status = ?", entry.ID, "pending").Count(&repairs).Error; err != nil || repairs != 1 {
		t.Fatalf("repair tasks = %d, err=%v", repairs, err)
	}
}
