package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/manager/internal/config"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/testfixture"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newContentDeliveryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + t.Name() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	testfixture.ContentIndexSQLite(t, db)
	return db
}

func openActiveContentIndex(t *testing.T, repo *ContentIndexDeliveryRepository) string {
	t.Helper()
	epoch, err := repo.ConfirmTarget(t.Context(), "endpoint", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.ActivateIfSettled(t.Context(), epoch); err != nil {
		t.Fatal(err)
	}
	return epoch
}

func registerContentWrite(t *testing.T, db *gorm.DB, repo *ContentIndexDeliveryRepository, epoch string, tenant int64, document string) *models.ContentIndexDelivery {
	t.Helper()
	op := &models.ContentIndexDelivery{TenantID: tenant, DocumentIDs: []string{document}, EngineIDs: []uint{9}, Kind: IndexDeliveryWrite}
	if err := db.Transaction(func(tx *gorm.DB) error { return repo.Register(t.Context(), tx, epoch, op) }); err != nil {
		t.Fatal(err)
	}
	return op
}

func TestContentBatchChecksEveryPendingMemberAndKeepsTenantBoundary(t *testing.T) {
	db := newContentDeliveryTestDB(t)
	repo := NewContentIndexDeliveryRepository(db, "content")
	epoch := openActiveContentIndex(t, repo)
	first := &models.ContentIndexDelivery{TenantID: 7, DocumentIDs: []string{"first", "last"}, EngineIDs: []uint{9}, Kind: IndexDeliveryWrite}
	if err := db.Transaction(func(tx *gorm.DB) error { return repo.Register(t.Context(), tx, epoch, first) }); err != nil {
		t.Fatal(err)
	}
	if err := repo.Receipt(t.Context(), first, 1, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tenant  int64
		ids     []string
		blocked bool
	}{
		{7, []string{"last", "new"}, true},
		{7, []string{"unrelated"}, false},
		{8, []string{"last"}, false},
	} {
		op := &models.ContentIndexDelivery{TenantID: tc.tenant, DocumentIDs: tc.ids, EngineIDs: []uint{9}, Kind: IndexDeliveryWrite}
		err := db.Transaction(func(tx *gorm.DB) error { return repo.Register(t.Context(), tx, epoch, op) })
		if tc.blocked {
			if !errors.Is(err, ErrContentIndexIsolated) {
				t.Fatalf("overlapping batch accepted: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.Receipt(t.Context(), op, int64(tc.tenant), time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	forged := *first
	forged.DocumentIDs = []string{"different"}
	if err := repo.Finish(t.Context(), &forged, IndexDeliverySucceeded); !errors.Is(err, ErrContentIndexDeliveryConflict) {
		t.Fatalf("receipt member identity changed: %v", err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return repo.QueueProtectionPurges(t.Context(), tx, 7, []string{"last"}) }); err != nil {
		t.Fatal(err)
	}
	var purge models.ContentIndexDelivery
	if err := db.Where("kind = ?", IndexDeliveryPurge).First(&purge).Error; err != nil {
		t.Fatal(err)
	}
	claimed, err := repo.ClaimMaintenance(t.Context(), epoch, &purge)
	if err != nil || claimed {
		t.Fatalf("purge overtook pending batch: claimed=%t error=%v", claimed, err)
	}
}

func TestContentDeliveryPeersShareEpochAndZeroUID(t *testing.T) {
	db := newContentDeliveryTestDB(t)
	repo := NewContentIndexDeliveryRepository(db, "content")
	epoch := openActiveContentIndex(t, repo)
	op := registerContentWrite(t, db, repo, epoch, 7, "item")
	if !errors.Is(repo.RequireActive(t.Context(), epoch), ErrContentIndexIsolated) {
		t.Fatal("uncertain submit was readable")
	}
	at := time.Date(2026, 10, 4, 0, 0, 0, 123456789, time.UTC)
	if err := repo.Receipt(t.Context(), op, 0, at); err != nil {
		t.Fatal(err)
	}
	if err := repo.RequireActive(t.Context(), epoch); err != nil {
		t.Fatal(err)
	}
	restarted := NewContentIndexDeliveryRepository(db, "content")
	next, err := restarted.JoinTarget(t.Context(), "endpoint", true)
	if err != nil {
		t.Fatal(err)
	}
	if epoch != next {
		t.Fatal("peer changed epoch")
	}
	if !errors.Is(restarted.ActivateIfSettled(t.Context(), next), ErrContentIndexIsolated) {
		t.Fatal("restart ignored pending task")
	}
	stored, err := restarted.Get(t.Context(), 7, op.ID)
	if err != nil || stored.TaskUID == nil || *stored.TaskUID != 0 || stored.TaskEnqueuedAt != at.Format(time.RFC3339Nano) {
		t.Fatalf("lost receipt: %#v, %v", stored, err)
	}
	if err := restarted.Finish(t.Context(), stored, IndexDeliverySucceeded); err != nil {
		t.Fatal(err)
	}
	if err := restarted.ActivateIfSettled(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.Get(t.Context(), 8, op.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("cross-tenant receipt readable")
	}
	if err := restarted.Receipt(t.Context(), stored, 9, at); !errors.Is(err, ErrContentIndexDeliveryConflict) {
		t.Fatal("receipt overwritten")
	}
}

func TestContentDeliveryUnknownNeverExpiresOrReplays(t *testing.T) {
	db := newContentDeliveryTestDB(t)
	repo := NewContentIndexDeliveryRepository(db, "content")
	epoch := openActiveContentIndex(t, repo)
	op := registerContentWrite(t, db, repo, epoch, 7, "item")
	if err := repo.Unknown(t.Context(), op); err != nil {
		t.Fatal(err)
	}
	// Simulate a historical submission made before correlation was available.
	if err := db.Model(op).Update("task_correlation", "").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(op).Update("updated_at", time.Now().Add(-365*24*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return repo.QueueProtectionPurges(t.Context(), tx, 7, []string{"item"}) }); err != nil {
		t.Fatal(err)
	}
	ops, err := repo.Recoverable(t.Context())
	if err != nil || len(ops) != 1 || ops[0].Kind != IndexDeliveryPurge {
		t.Fatalf("unknown task recovered for replay: %#v, %v", ops, err)
	}
	claimed, err := repo.ClaimMaintenance(t.Context(), epoch, &ops[0])
	if err != nil || claimed {
		t.Fatalf("delete preceded uncertain late write: %t, %v", claimed, err)
	}
	if !errors.Is(repo.ActivateIfSettled(t.Context(), epoch), ErrContentIndexIsolated) {
		t.Fatal("unknown aged into completion")
	}
	next, err := repo.ConfirmTarget(t.Context(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	state, err := repo.State(t.Context(), next)
	if err != nil || !state.Isolated || state.Configured {
		t.Fatal("disabled outlet not fenced")
	}
	stored, err := repo.Get(t.Context(), 7, op.ID)
	if err != nil || stored.Status != IndexDeliveryUnknown {
		t.Fatal("disable discarded unknown task")
	}
}

func TestContentDeliveryPurgeRollbackAndLateWriteOrdering(t *testing.T) {
	db := newContentDeliveryTestDB(t)
	repo := NewContentIndexDeliveryRepository(db, "content")
	epoch := openActiveContentIndex(t, repo)
	sentinel := errors.New("rollback")
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := repo.QueueProtectionPurges(t.Context(), tx, 7, []string{"item"}); err != nil {
			return err
		}
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	if err := repo.RequireActive(t.Context(), epoch); err != nil {
		t.Fatal("rolled back fence retained")
	}
	op := registerContentWrite(t, db, repo, epoch, 7, "item")
	if err := repo.Receipt(t.Context(), op, 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return repo.QueueProtectionPurges(t.Context(), tx, 7, []string{"item", "item"})
	}); err != nil {
		t.Fatal(err)
	}
	ops, err := repo.Recoverable(t.Context())
	if err != nil || len(ops) != 2 {
		t.Fatalf("duplicate purge: %#v, %v", ops, err)
	}
	var purge models.ContentIndexDelivery
	for _, item := range ops {
		if item.Kind == IndexDeliveryPurge {
			purge = item
		}
	}
	if claimed, err := repo.ClaimMaintenance(t.Context(), epoch, &purge); err != nil || claimed {
		t.Fatal("purge overtook old write")
	}
	if err := repo.Finish(t.Context(), op, IndexDeliverySucceeded); err != nil {
		t.Fatal(err)
	}
	if claimed, err := repo.ClaimMaintenance(t.Context(), epoch, &purge); err != nil || !claimed {
		t.Fatalf("purge claim: %t %v", claimed, err)
	}
	if claimed, err := repo.ClaimMaintenance(t.Context(), epoch, &purge); err != nil || claimed {
		t.Fatal("purge submitted twice")
	}
	if err := repo.Receipt(t.Context(), &purge, 2, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := repo.Finish(t.Context(), &purge, IndexDeliveryFailed); err != nil {
		t.Fatal(err)
	}
	stored, err := repo.Get(t.Context(), 7, purge.ID)
	if err != nil || stored.Status != IndexDeliveryFailed || stored.TaskUID == nil || *stored.TaskUID != 2 {
		t.Fatal("failed task evidence lost")
	}
	retries, err := repo.Recoverable(t.Context())
	if err != nil || len(retries) != 1 || retries[0].ID == purge.ID || retries[0].TaskUID != nil || retries[0].Kind != IndexDeliveryPurge {
		t.Fatal("failed delete did not create new delivery")
	}
	if !errors.Is(repo.RequireActive(t.Context(), epoch), ErrContentIndexIsolated) {
		t.Fatal("failed delete reopened search")
	}
}

func TestContentDeliveryRequiresTransactionAndValidTerminal(t *testing.T) {
	db := newContentDeliveryTestDB(t)
	repo := NewContentIndexDeliveryRepository(db, "content")
	epoch := openActiveContentIndex(t, repo)
	op := &models.ContentIndexDelivery{TenantID: 7, DocumentIDs: []string{"item"}, EngineIDs: []uint{9}, Kind: IndexDeliveryWrite}
	for _, tx := range []*gorm.DB{nil, db} {
		if err := repo.Register(context.Background(), tx, epoch, op); err == nil {
			t.Fatal("independent registration accepted")
		}
		if err := repo.QueueProtectionPurges(context.Background(), tx, 7, []string{"item"}); err == nil {
			t.Fatal("independent purge accepted")
		}
	}
	op = registerContentWrite(t, db, repo, epoch, 7, "item")
	if err := repo.Finish(t.Context(), op, IndexDeliverySucceeded); !errors.Is(err, ErrContentIndexDeliveryConflict) {
		t.Fatal("success without receipt")
	}
	if err := repo.Receipt(t.Context(), op, -1, time.Now()); !errors.Is(err, ErrContentIndexDeliveryConflict) {
		t.Fatal("negative UID accepted")
	}
	if err := repo.Receipt(t.Context(), op, 1, time.Time{}); !errors.Is(err, ErrContentIndexDeliveryConflict) {
		t.Fatal("missing enqueue identity accepted")
	}
}

func TestContentMaintenanceSerializesPurgeAndResourceDeletion(t *testing.T) {
	db := newContentDeliveryTestDB(t)
	repo := NewContentIndexDeliveryRepository(db, "content")
	epoch := openActiveContentIndex(t, repo)
	if err := db.Transaction(func(tx *gorm.DB) error { return repo.QueueProtectionPurges(t.Context(), tx, 7, []string{"item"}) }); err != nil {
		t.Fatal(err)
	}
	ops, err := repo.Recoverable(t.Context())
	if err != nil || len(ops) != 1 {
		t.Fatal(err)
	}
	purge := ops[0]
	if claimed, err := repo.ClaimMaintenance(t.Context(), epoch, &purge); err != nil || !claimed {
		t.Fatal(err)
	}
	deletion, err := repo.QueueDelete(t.Context(), epoch, 7, "tenant_id = 7 AND document_id = 'item'", commonClient.ManagerContentDeleteScope{})
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := repo.ClaimMaintenance(t.Context(), epoch, deletion); err != nil || claimed {
		t.Fatal("delete overtook in-flight purge", err)
	}
	if err := repo.Receipt(t.Context(), &purge, 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	if claimed, err := repo.ClaimMaintenance(t.Context(), epoch, deletion); err != nil || claimed {
		t.Fatal("delete overtook pending purge task", err)
	}
	if err := repo.Finish(t.Context(), &purge, IndexDeliverySucceeded); err != nil {
		t.Fatal(err)
	}
	if claimed, err := repo.ClaimMaintenance(t.Context(), epoch, deletion); err != nil || !claimed {
		t.Fatal("settled purge still blocked delete", err)
	}
}

func TestContentTargetSwitchRejectsUnsettledWritesAndFencesOldReaders(t *testing.T) {
	ctx := t.Context()
	db := newContentDeliveryTestDB(t)
	repo := NewContentIndexDeliveryRepository(db, "content")
	if _, err := repo.JoinTarget(ctx, "endpoint", true); !errors.Is(err, ErrContentIndexIsolated) {
		t.Fatal("unpublished join", err)
	}
	epoch := openActiveContentIndex(t, repo)
	op := registerContentWrite(t, db, repo, epoch, 7, "orders")
	if same, err := repo.ConfirmTarget(ctx, "endpoint", true); err != nil || same != epoch {
		t.Fatal("repeat deployment changed epoch", err)
	}
	if _, err := repo.ConfirmTarget(ctx, "other", true); !errors.Is(err, ErrContentIndexIsolated) {
		t.Fatal("switched unresolved write", err)
	}
	if _, err := repo.JoinTarget(ctx, "other", true); !errors.Is(err, ErrContentIndexIsolated) {
		t.Fatal("mismatched join", err)
	}
	if _, err := repo.ConfirmTarget(ctx, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ConfirmTarget(ctx, "other", true); !errors.Is(err, ErrContentIndexIsolated) {
		t.Fatal("disable lost pending receipt", err)
	}
	if _, err := repo.ConfirmTarget(ctx, "endpoint", true); err != nil {
		t.Fatal(err)
	}
	if err := repo.Receipt(ctx, op, 42, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.Finish(ctx, op, IndexDeliverySucceeded); err != nil {
		t.Fatal(err)
	}
	next, err := repo.ConfirmTarget(ctx, "other", true)
	if err != nil || next == epoch {
		t.Fatal("switch", err)
	}
	if err := repo.ActivateIfSettled(ctx, next); err != nil {
		t.Fatal(err)
	}
	if err := repo.RequireActive(ctx, epoch); !errors.Is(err, ErrContentIndexIsolated) {
		t.Fatal("old reader still active", err)
	}
}

func TestDeploySearchBindingAdoptionAndAtomicSwitch(t *testing.T) {
	ctx := t.Context()
	db := newContentDeliveryTestDB(t)
	if err := db.Exec("CREATE TABLE manager.content_search_binding (singleton INTEGER PRIMARY KEY, index_name TEXT NOT NULL)").Error; err != nil {
		t.Fatal(err)
	}
	repo := NewContentIndexDeliveryRepository(db, "content")
	openActiveContentIndex(t, repo)
	calls := 0
	var inject error
	reconcile := func(_ context.Context, _ *gorm.DB, _ *ContentIndexDeliveryRepository) error { calls++; return inject }
	if err := confirmDeployedSearchTarget(ctx, db, "wrong", "http://first", reconcile); err == nil {
		t.Fatal("abandoned legacy outlet")
	}
	if err := confirmDeployedSearchTarget(ctx, db, "content", "http://first", reconcile); err != nil {
		t.Fatal(err)
	}
	first, err := repo.JoinConfiguredIndex(ctx, "content", config.SearchEndpointID("http://first"), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := confirmDeployedSearchTarget(ctx, db, "content", "http://first/", reconcile); err != nil || calls != 1 {
		t.Fatal("repeat redeployed", calls, err)
	}
	if err := confirmDeployedSearchTarget(ctx, db, "wrong", "http://first", reconcile); err == nil {
		t.Fatal("changed logical binding")
	}
	inject = errors.New("projection reconciliation interrupted")
	if err := confirmDeployedSearchTarget(ctx, db, "content", "http://second", reconcile); !errors.Is(err, inject) {
		t.Fatal(err)
	}
	if actual, err := repo.JoinTarget(ctx, config.SearchEndpointID("http://first"), true); err != nil || actual != first {
		t.Fatal("rolled back switch changed target", err)
	}
	inject = nil
	if err := confirmDeployedSearchTarget(ctx, db, "content", "http://second", reconcile); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.State(ctx, first); !errors.Is(err, ErrContentIndexIsolated) {
		t.Fatal("old epoch survived switch", err)
	}
}

func TestConcurrentSearchBindingReusesWinner(t *testing.T) {
	db := newContentDeliveryTestDB(t)
	if err := db.Exec("CREATE TABLE manager.content_search_binding (singleton INTEGER PRIMARY KEY, index_name TEXT NOT NULL)").Error; err != nil {
		t.Fatal(err)
	}
	calls := 0
	confirm := func(index string) error {
		return confirmDeployedSearchTarget(t.Context(), db, index, "http://first", func(context.Context, *gorm.DB, *ContentIndexDeliveryRepository) error { calls++; return nil })
	}
	if err := confirm("content"); err != nil {
		t.Fatal(err)
	}
	databasetest.ConcurrentInsert(t, db, "content_search_binding", "PRIMARY")
	if err := confirm("content"); err != nil || calls != 1 {
		t.Fatalf("reconciled %d times: %v", calls, err)
	}
}
