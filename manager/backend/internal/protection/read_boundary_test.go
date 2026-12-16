package protection

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/manager/internal/testfixture"
	"gorm.io/gorm"
)

type boundaryTestStore struct {
	refresh func(context.Context, int64) error
}

type boundaryTestIndex struct{ err error }

func (s boundaryTestIndex) ReadyToAcknowledge(context.Context, int64, string) error { return s.err }

func (s *boundaryTestStore) EnsureCurrent(ctx context.Context, tenant int64) error {
	if s.refresh != nil {
		return s.refresh(ctx, tenant)
	}
	return ctx.Err()
}

func TestReadBoundaryRegistersBeforeRefreshAndReleasesOnFailure(t *testing.T) {
	store := &boundaryTestStore{}
	boundary := NewReadBoundary(store, newReadBoundaryTestDB(t), "reader")
	store.refresh = func(_ context.Context, tenant int64) error {
		if boundary.RequireDrained(context.Background(), tenant) == nil {
			t.Fatal("refresh preceded registration")
		}
		return errors.New("checkpoint unavailable")
	}
	if end, err := boundary.BeginRead(t.Context(), 7); !errors.Is(err, ErrRequired) || end != nil {
		t.Fatalf("BeginRead returned end=%t, error=%v", end != nil, err)
	}
	if boundary.RequireDrained(context.Background(), 7) != nil {
		t.Fatal("failed read blocks acknowledgement forever")
	}
	store.refresh = nil
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if end, err := boundary.BeginRead(ctx, 7); !errors.Is(err, context.Canceled) || end != nil {
		t.Fatalf("canceled begin: %v", err)
	}
	if boundary.RequireDrained(context.Background(), 7) != nil {
		t.Fatal("canceled read retained")
	}
}

func TestManagerAcknowledgementWaitsForLocalAndLiveLeasedWork(t *testing.T) {
	db := newReadBoundaryTestDB(t)
	boundary := NewReadBoundary(&boundaryTestStore{}, db, "reader")
	barrier := NewAcknowledgementBarrier(db, boundary, boundaryTestIndex{})
	now := time.Now().UTC()
	past, future := now.Add(-time.Minute), now.Add(time.Minute)
	newExecution := func(id, status string, tenant int, module string, expiry *time.Time) execution.TaskExecution {
		return execution.TaskExecution{ExecutionID: id, TenantID: tenant, Module: module,
			TaskType: execution.TaskTypeDataProfiling, Source: execution.ModuleManager, Status: status,
			ExecutionBoundary: execution.ExecutionBoundaryBounded, LeaseExpiresAt: expiry}
	}
	items := []execution.TaskExecution{
		newExecution("pending", execution.ExecutionStatusPending, 7, execution.ModuleManager, &future),
		newExecution("expired", execution.ExecutionStatusRunning, 7, execution.ModuleManager, &past),
		newExecution("unleased", execution.ExecutionStatusRunning, 7, execution.ModuleManager, nil),
		newExecution("other-tenant", execution.ExecutionStatusRunning, 8, execution.ModuleManager, &future),
		newExecution("other-owner", execution.ExecutionStatusRunning, 7, execution.ModuleDevelop, &future),
	}
	if err := db.Create(&items).Error; err != nil {
		t.Fatal(err)
	}
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "cursor"); err != nil {
		t.Fatal(err)
	}
	end, err := boundary.BeginRead(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "cursor"); err == nil {
		t.Fatal("local read did not block acknowledgement")
	}
	end()
	live := newExecution("live", execution.ExecutionStatusRunning, 7, execution.ModuleManager, &future)
	if err := db.Create(&live).Error; err != nil {
		t.Fatal(err)
	}
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "cursor"); err == nil {
		t.Fatal("live worker did not block acknowledgement")
	}
	if err := db.Model(&live).Update("lease_expires_at", past).Error; err != nil {
		t.Fatal(err)
	}
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "cursor"); err != nil {
		t.Fatal(err)
	}
	if err := NewAcknowledgementBarrier(db, nil, boundaryTestIndex{}).ReadyToAcknowledge(t.Context(), 7, "cursor"); err == nil {
		t.Fatal("missing boundary was accepted")
	}
	if err := NewAcknowledgementBarrier(db, boundary, nil).ReadyToAcknowledge(t.Context(), 7, "cursor"); err == nil {
		t.Fatal("missing durable index fence was accepted")
	}
	indexFailure := errors.New("index fence unavailable")
	if err := NewAcknowledgementBarrier(db, boundary, boundaryTestIndex{err: indexFailure}).ReadyToAcknowledge(t.Context(), 7, "cursor"); !errors.Is(err, indexFailure) {
		t.Fatal("index fence failure was ignored")
	}
}

func newReadBoundaryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testfixture.ReadDatabase(t)
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestManagerAcknowledgementKeepsInstalledCursorWhileOldReadFinishes(t *testing.T) {
	db := newReadBoundaryTestDB(t)
	installer, err := projectionstore.Migrate(db, "manager", "manager", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := installer.ApplyBatch(t.Context(), 7, "", &dataprotection.ProjectionChangesResponse{SchemaVersion: dataprotection.ProjectionChangesSchemaV1}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	reader, err := projectionstore.Open(db, "manager", "manager", nil)
	if err != nil {
		t.Fatal(err)
	}
	boundary := NewReadBoundary(reader, db, "reader")
	peer := NewReadBoundary(reader, db, "peer")
	barrier := NewAcknowledgementBarrier(db, peer, boundaryTestIndex{})
	endOld, err := boundary.BeginRead(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	defer endOld()
	now := time.Now().UTC()
	target := dataprotection.ResourceReference{OwnerModule: "meta", ResourceType: "data_item", ResourceIdentity: "item"}
	projection := dataprotection.Projection{
		TargetEngineID: 1,
		SchemaVersion:  dataprotection.ProjectionSchemaV5, ProjectionID: "projection",
		Revision: "00000000000000000001", ConsumerOwner: "manager",
		State: dataprotection.ProjectionStateEnrolling, Target: target, Rules: []dataprotection.Rule{},
		ValidFrom: now.Add(-time.Minute), ExpiresAt: dataprotection.ProjectionDeadline(now.Add(time.Hour)),
	}
	if err := projection.Seal(); err != nil {
		t.Fatal(err)
	}
	if err := installer.ApplyBatch(t.Context(), 7, "", &dataprotection.ProjectionChangesResponse{
		SchemaVersion: dataprotection.ProjectionChangesSchemaV1, NextCursor: "new-cursor",
		Changes: []dataprotection.ProjectionChange{{ChangeID: "change", Operation: dataprotection.ChangeOperationUpsert, Projection: &projection}},
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "new-cursor"); err == nil {
		t.Fatal("old read allowed acknowledgement")
	}
	if cursor, err := installer.CurrentCursor(t.Context(), 7); err != nil || cursor != "new-cursor" {
		t.Fatalf("installed cursor was rolled back: %q, %v", cursor, err)
	}
	endNew, err := boundary.BeginRead(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	defer endNew()
	if gate := reader.Gate(7, target, now); !gate.Managed || gate.State != dataprotection.ProjectionStateEnrolling {
		t.Fatalf("new read did not refresh installed protection: %+v", gate)
	}
	endNew()
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "new-cursor"); err == nil {
		t.Fatal("new read completion released old read")
	}
	endOld()
	if err := barrier.ReadyToAcknowledge(t.Context(), 7, "new-cursor"); err != nil {
		t.Fatal(err)
	}
}

func TestUninitializedProjectionObservesTenantButDoesNotAdmitRead(t *testing.T) {
	store := &boundaryTestStore{}
	boundary := NewReadBoundary(store, newReadBoundaryTestDB(t), "reader")
	var observed []int64
	boundary.SetTenantWaiter(func(_ context.Context, id int64) error {
		if boundary.RequireDrained(t.Context(), id) != nil {
			t.Fatal("notified runner before releasing failed read")
		}
		observed = append(observed, id)
		return nil
	})
	for _, cause := range []error{errors.New("database unavailable"), projectionstore.ErrNotInitialized} {
		store.refresh = func(context.Context, int64) error { return cause }
		end, err := boundary.BeginRead(t.Context(), 7)
		if end != nil || !errors.Is(err, ErrRequired) || !errors.Is(err, cause) {
			t.Fatalf("unready projection admitted read or lost failure: %v", err)
		}
	}
	store.refresh = nil
	end, err := boundary.BeginRead(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	end()
	if len(observed) != 1 || observed[0] != 7 {
		t.Fatalf("unexpected tenant observations: %v", observed)
	}
}

func TestFirstReadWaitsWithoutRegistrationAndRechecksProjection(t *testing.T) {
	store := &boundaryTestStore{}
	b := NewReadBoundary(store, newReadBoundaryTestDB(t), "reader")
	checks := 0
	store.refresh = func(ctx context.Context, id int64) error {
		checks++
		if b.RequireDrained(ctx, id) == nil {
			t.Fatal("checked projection outside registered read")
		}
		if checks == 1 {
			return projectionstore.ErrNotInitialized
		}
		return nil
	}
	b.SetTenantWaiter(func(ctx context.Context, id int64) error {
		if _, ok := ctx.Deadline(); !ok || id != 7 || b.RequireDrained(ctx, id) != nil {
			t.Fatal("unbounded wait or active read")
		}
		return nil
	})
	end, err := b.BeginRead(t.Context(), 7)
	if err != nil || checks != 2 || b.RequireDrained(t.Context(), 7) == nil {
		t.Fatal("missing second registered check", err, checks)
	}
	end()
	if err := b.RequireDrained(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	checks = 0
	b.SetTenantWaiter(func(context.Context, int64) error { return context.DeadlineExceeded })
	if end, err := b.BeginRead(t.Context(), 7); end != nil || !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrRequired) || checks != 1 {
		t.Fatal("timed out sync admitted read", err)
	}
}
