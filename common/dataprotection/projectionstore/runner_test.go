package projectionstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
)

type runnerChangeSource struct {
	batch            *dataprotection.ProjectionChangesResponse
	acknowledgements []string
	tenants          chan uint
}

func (s *runnerChangeSource) ListProtectionProjectionChangesForTenant(_ context.Context, id uint, _ string, _ int) (*dataprotection.ProjectionChangesResponse, error) {
	if s.tenants != nil {
		s.tenants <- id
	}
	return s.batch, nil
}

func (s *runnerChangeSource) AcknowledgeProtectionProjectionCursorForTenant(_ context.Context, _ uint, cursor string) error {
	s.acknowledgements = append(s.acknowledgements, cursor)
	return nil
}

type runnerAcknowledgementBarrier struct {
	err     error
	cursors []string
}

func (b *runnerAcknowledgementBarrier) ReadyToAcknowledge(_ context.Context, _ int64, cursor string) error {
	b.cursors = append(b.cursors, cursor)
	return b.err
}

func TestRunnerDoesNotAcknowledgeUntilPostCommitBarrierSucceeds(t *testing.T) {
	store, err := Migrate(openProjectionStoreDB(t), "manager", "manager", nil)
	if err != nil {
		t.Fatal(err)
	}
	target := dataprotection.ResourceReference{OwnerModule: "meta", ResourceType: "data_item", ResourceIdentity: "sha256:item"}
	projection := enrollingProjection(t, "manager", target)
	source := &runnerChangeSource{batch: &dataprotection.ProjectionChangesResponse{
		SchemaVersion: dataprotection.ProjectionChangesSchemaV1,
		Changes: []dataprotection.ProjectionChange{{
			ChangeID: "change-1", Operation: dataprotection.ChangeOperationUpsert, Projection: &projection,
		}},
		NextCursor: "cursor-1",
	}}
	barrier := &runnerAcknowledgementBarrier{err: errors.New("old execution still active")}
	runner := NewRunner(store, source, nil, time.Second, barrier)

	if err := runner.syncTenant(context.Background(), 7); err == nil {
		t.Fatal("syncTenant() must wait when the acknowledgement barrier is not ready")
	}
	if len(source.acknowledgements) != 0 {
		t.Fatalf("acknowledgements = %#v", source.acknowledgements)
	}
	if cursor, err := store.CurrentCursor(context.Background(), 7); err != nil || cursor != "cursor-1" {
		t.Fatalf("durable cursor = %q, err = %v", cursor, err)
	}
	if !store.Gate(7, target, time.Now().UTC()).Managed {
		t.Fatal("projection must be installed before the acknowledgement barrier runs")
	}

	barrier.err = nil
	source.batch = &dataprotection.ProjectionChangesResponse{
		SchemaVersion: dataprotection.ProjectionChangesSchemaV1,
		NextCursor:    "cursor-1",
	}
	if err := runner.syncTenant(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if len(barrier.cursors) != 2 || barrier.cursors[1] != "cursor-1" {
		t.Fatalf("barrier cursors = %#v", barrier.cursors)
	}
	if len(source.acknowledgements) != 1 || source.acknowledgements[0] != "cursor-1" {
		t.Fatalf("acknowledgements = %#v", source.acknowledgements)
	}
}

func TestWaitForTenantUsesBackgroundCheckpoint(t *testing.T) {
	store, err := Migrate(openProjectionStoreDB(t), "manager", "manager", nil)
	if err != nil {
		t.Fatal(err)
	}
	source := &runnerChangeSource{tenants: make(chan uint, 8)}
	source.batch = &dataprotection.ProjectionChangesResponse{SchemaVersion: dataprotection.ProjectionChangesSchemaV1}
	runner := NewRunner(store, source, nil, time.Hour, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	runner.Start(ctx)
	if err := runner.WaitForTenant(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureCurrent(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureCurrent(ctx, 8); !errors.Is(err, ErrNotInitialized) {
		t.Fatal("other tenant initialized", err)
	}
	if err := runner.WaitForTenant(ctx, 8); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureCurrent(ctx, 8); err != nil {
		t.Fatal(err)
	}
	if len(source.tenants) != 2 {
		t.Fatalf("unexpected sync count %d", len(source.tenants))
	}
	if first, second := <-source.tenants, <-source.tenants; first != 7 || second != 8 {
		t.Fatalf("first reads triggered sync for tenants %d, %d", first, second)
	}
}

func TestPendingFirstReadPrecedesPeriodicSweep(t *testing.T) {
	store, err := Migrate(openProjectionStoreDB(t), "manager", "manager", nil)
	if err != nil {
		t.Fatal(err)
	}
	source := &runnerChangeSource{tenants: make(chan uint, 8)}
	source.batch = &dataprotection.ProjectionChangesResponse{SchemaVersion: dataprotection.ProjectionChangesSchemaV1}
	runner := NewRunner(store, source, nil, time.Hour, nil)
	runner.tenants[1] = struct{}{}
	runner.tenants[2] = struct{}{}
	done := runner.requestTenant(3)
	if runner.requestTenant(3) != done {
		t.Fatal("concurrent first reads must share one sync")
	}
	runner.sync(t.Context())
	select {
	case <-done:
	default:
		t.Fatal("first read still waiting")
	}
	if len(source.tenants) != 3 || <-source.tenants != 3 || <-source.tenants != 1 || <-source.tenants != 2 {
		t.Fatal("expected one prioritized sync and a complete sweep without duplicates")
	}
}

type interruptedSweepSource struct {
	runnerChangeSource
	interrupt func()
}

func (s *interruptedSweepSource) ListProtectionProjectionChangesForTenant(ctx context.Context, id uint, cursor string, limit int) (*dataprotection.ProjectionChangesResponse, error) {
	if s.interrupt != nil {
		s.interrupt()
		s.interrupt = nil
		return nil, client.ErrSweepInterrupted
	}
	return s.runnerChangeSource.ListProtectionProjectionChangesForTenant(ctx, id, cursor, limit)
}

func TestPendingFirstReadInterruptsTokenWaitAndSweepResumes(t *testing.T) {
	store, err := Migrate(openProjectionStoreDB(t), "manager", "manager", nil)
	if err != nil {
		t.Fatal(err)
	}
	source := &interruptedSweepSource{}
	source.tenants = make(chan uint, 8)
	source.batch = &dataprotection.ProjectionChangesResponse{SchemaVersion: dataprotection.ProjectionChangesSchemaV1}
	runner := NewRunner(store, source, nil, time.Hour, nil)
	runner.tenants[1] = struct{}{}
	runner.tenants[2] = struct{}{}
	source.interrupt = func() {
		runner.requestTenant(2)
		<-runner.wake
	}
	runner.sync(t.Context())
	if len(source.tenants) != 2 || <-source.tenants != 2 || <-source.tenants != 1 {
		t.Fatal("first read should precede resumed sweep exactly once")
	}
	for _, id := range []int64{1, 2} {
		if err := store.EnsureCurrent(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
}
