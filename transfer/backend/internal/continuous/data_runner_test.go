package continuous

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/kafka"
	"github.com/addp/common/engine/plugins/postgresql"
	pluginshared "github.com/addp/common/engine/plugins/shared"
	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	commonSpatial "github.com/addp/common/spatial"
	"github.com/addp/transfer/internal/deadletter"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/planner"
	"github.com/addp/transfer/internal/repository"
	"github.com/google/uuid"
	"github.com/twpayne/go-geom"
)

type allowSourceProtectionGate struct{}

func (allowSourceProtectionGate) RequireSourceConfig(context.Context, uint, map[string]interface{}) error {
	return nil
}

func allowTestTopic(context.Context, repository.RuntimeLeaseClaim, planner.ContinuousSourcePlan) error {
	return nil
}

func TestTopicLossDoesNotDeliverOrAdvance(t *testing.T) {
	for _, mode := range []string{"continuous", "replay"} {
		for _, stage := range []string{"before-open", "after-poll"} {
			t.Run(mode+"/"+stage, func(t *testing.T) {
				denied := errors.New("topic grant no longer effective")
				reader := &fakeChangeStreamReader{batch: &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{
					{Topic: "orders.events", Partition: "0", Offset: 4, Value: []byte(`{"id":4,"name":"a"}`), Position: kafkaOffsetPosition("0", 5)},
				}}}
				target := &fakeChangeApplyProvider{}
				states := &fakeContinuousStateStore{target: target}
				runner := continuousTestRunner(reader, target, states, &fakeContinuousProgressStore{})
				check := func(context.Context) error {
					if stage == "before-open" || reader.sent {
						return denied
					}
					return nil
				}
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				var err error
				if mode == "continuous" {
					runner.CheckTopicRead = func(ctx context.Context, _ repository.RuntimeLeaseClaim, _ planner.ContinuousSourcePlan) error {
						return check(ctx)
					}
					err = runner.Run(ctx, continuousRunnerClaim())
				} else {
					plan := replayTestPlan()
					plan.CheckTopicRead = check
					replay := BoundedReplayRunner{GetPlugin: runner.GetPlugin, AssertTargetAbsent: func(context.Context, *planner.ContinuousTargetPlan) error { return nil }}
					_, err = replay.Run(ctx, plan, []ReplayOffsetRange{{Partition: "0", StartOffset: 4, EndOffset: 5}}, uuid.NewString())
				}
				if !errors.Is(err, denied) || reader.sent != (stage == "after-poll") || target.applied || states.commitCalls != 0 || stage == "before-open" && target.prepared {
					t.Fatalf("err=%v polled=%t applied=%t commits=%d", err, reader.sent, target.applied, states.commitCalls)
				}
			})
		}
	}
}

type cancelOnAssignment struct {
	*fakeContinuousStateStore
	cancel context.CancelFunc
}

func (s cancelOnAssignment) ClaimContinuousPartition(ctx context.Context, task uint, source, partition, kind, version, owner string, token uint64) (*models.SyncState, error) {
	state, err := s.fakeContinuousStateStore.ClaimContinuousPartition(ctx, task, source, partition, kind, version, owner, token)
	s.cancel()
	return state, err
}

func TestDataSessionRunnerRejectsWriteAfterCancelledPartitionWait(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runner, target, states, _ := partitionRunnerFixture()
	runner.States = cancelOnAssignment{states, cancel}
	err := runner.Run(ctx, continuousRunnerClaim())
	if !errors.Is(err, context.Canceled) || target.applied || states.commitCalls != 0 {
		t.Fatalf("err=%v applied=%v position attempts=%d", err, target.applied, states.commitCalls)
	}
}

func TestDataSessionRunnerDoesNotReplayTargetReturningAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runner, target, states, progress := partitionRunnerFixture()
	calls := 0
	target.apply = func(batch *plugin.PartitionedTableChangeBatch, _ plugin.PartitionedTableChangeApplyOptions) (*plugin.PartitionedTableChangeApplyResult, error) {
		calls++
		cancel()
		return &plugin.PartitionedTableChangeApplyResult{AppliedRecords: 1, Position: batch.EndPosition}, nil
	}
	err := runner.Run(ctx, continuousRunnerClaim())
	if !errors.Is(err, context.Canceled) || calls != 1 || states.commitCalls != 0 || len(progress.committed) != 0 {
		t.Fatalf("error=%v target calls=%d position attempts=%d progress=%d", err, calls, states.commitCalls, len(progress.committed))
	}
}

func partitionRunnerFixture() (*DataSessionRunner, *fakeChangeApplyProvider, *fakeContinuousStateStore, *fakeContinuousProgressStore) {
	reader := &fakeChangeStreamReader{batch: &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{
		{Topic: "orders.events", Partition: "0", Offset: 4, Value: []byte(`{"id":7,"name":"first"}`), Position: kafkaOffsetPosition("0", 5)},
		{Topic: "orders.events", Partition: "0", Offset: 5, Value: []byte(`{"id":7,"name":"latest"}`), Position: kafkaOffsetPosition("0", 6)},
	}}}
	target := &fakeChangeApplyProvider{}
	states := &fakeContinuousStateStore{target: target}
	progress := &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 1)}
	return continuousTestRunner(reader, target, states, progress), target, states, progress
}

func TestDataSessionRunnerAppliesThenCommitsPartitionPosition(t *testing.T) {
	runner, target, states, progress := partitionRunnerFixture()
	claim := continuousRunnerClaim()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx, claim) }()
	select {
	case got := <-progress.committed:
		if got.RecordsRead != 2 || got.RecordsWritten != 1 {
			t.Fatalf("progress = %#v", got)
		}
		if states.committedOffset != 6 {
			t.Fatalf("committed offset = %d, want 6", states.committedOffset)
		}
		if len(target.lastBatch.Changes) != 2 || target.lastBatch.Changes[1].Row["name"] != "latest" {
			t.Fatalf("target batch = %#v", target.lastBatch)
		}
		if gotID, ok := target.lastBatch.Changes[0].Row["id"].(int32); !ok || gotID != 7 {
			t.Fatalf("mapped id = %#v, want int32(7)", target.lastBatch.Changes[0].Row["id"])
		}
	case <-time.After(time.Second):
		t.Fatal("continuous runner did not commit progress")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run() error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("continuous runner did not stop after cancellation")
	}
}

func TestDataSessionRunnerScansPreparedContinuousTargetOnce(t *testing.T) {
	reader := &fakeChangeStreamReader{}
	target := &fakeChangeApplyProvider{}
	states := &fakeContinuousStateStore{target: target}
	progress := &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 1)}
	runner := continuousTestRunner(reader, target, states, progress)
	claim := continuousRunnerClaim()
	claim.Task.AutoScanMetadata = true

	ctx, cancel := context.WithCancel(context.Background())
	scanner := &fakePreparedTargetMetadataScanner{scan: func(_ context.Context, got repository.RuntimeLeaseClaim, plan *planner.ContinuousPlan) error {
		if got.Task.ID != claim.Task.ID {
			t.Fatalf("task ID = %d, want %d", got.Task.ID, claim.Task.ID)
		}
		if plan.Target.EngineID != 8 || plan.Target.Path.StringPath() != "public/orders" {
			t.Fatalf("target = engine %d path %q", plan.Target.EngineID, plan.Target.Path.StringPath())
		}
		cancel()
		return nil
	}}
	runner.MetadataScanner = scanner

	err := runner.Run(ctx, claim)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}
	if scanner.calls != 1 {
		t.Fatalf("metadata scan calls = %d, want 1", scanner.calls)
	}
}

func TestDataSessionRunnerConsumesRegisteredPostgreSQLCDCGeneration(t *testing.T) {
	targetCaps := (&postgresql.PostgreSQLPlugin{}).Capabilities()
	resolver := planner.StaticEngineResolver{
		20: {Type: "postgresql", ConnInfo: plugin.ConnectionInfo{"host": "unused"}, Capabilities: &targetCaps},
	}
	shapeWKB, err := commonSpatial.GeomToEWKB(geom.NewPointFlat(geom.XY, []float64{1, 2}), 4549)
	if err != nil {
		t.Fatal(err)
	}
	shapeValue := `{"wkb":"` + base64.StdEncoding.EncodeToString(shapeWKB) + `","srid":4549}`
	reader := &fakeChangeStreamReader{batch: &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{
		{Topic: "__addp_cdc.7.42.1", Partition: "0", Offset: 0, Key: []byte(`{"id":1}`), Value: []byte(debeziumEnvelope("r", `null`, `{"id":1,"shape":`+shapeValue+`}`, "business", "public", "orders")), Position: kafkaOffsetPosition("0", 1)},
		{Topic: "__addp_cdc.7.42.1", Partition: "0", Offset: 1, Key: []byte(`{"id":1}`), Value: []byte(debeziumEnvelope("d", `{"id":1}`, `null`, "business", "public", "orders")), Position: kafkaOffsetPosition("0", 2)},
	}}}
	source := &fakeChangeStreamProvider{reader: reader}
	target := &fakeChangeApplyProvider{}
	states := &fakeContinuousStateStore{target: target}
	progress := &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 1)}
	runner := &DataSessionRunner{
		CheckTopicRead: allowTestTopic,
		ProtectionGate: allowSourceProtectionGate{},
		Resolver:       resolver, States: states, Progress: progress,
		WithCDCTargetWrite: allowTestCDCTarget, ReadCDCTargetConnection: fixtureCDCTargetConnection(resolver), CheckCDCSource: acceptTestCDCSource, Captures: &fakeCaptureStore{resource: &models.CaptureResource{
			TaskID: 42, TenantID: 7, Generation: 1, ConnectorName: "addp-cdc.7.42.1", SourceEngineID: 12, SourceType: models.CaptureSourcePostgreSQL, Status: models.CaptureStatusRunning,
			TopicName: "__addp_cdc.7.42.1", ConsumerGroup: "__addp_cdc_consumer.7.42.1",
			SourceIdentity: "addp://engine/12/path/public/orders?type=table",
			SourceDatabase: "business", SourceSchema: "public", SourceTable: "orders",
			SourceSpatialInfo: models.JSONMap(datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("shape", "Point", 4549, 2))),
			TopicCreated:      true, ConnectorCreated: true,
		}},
		InfraKafkaConnection: plugin.ConnectionInfo{"bootstrap_servers": "infra"},
		PollTimeout:          time.Millisecond,
		GetPlugin: func(engineType string) (plugin.EnginePlugin, error) {
			if engineType == "kafka" {
				return source, nil
			}
			return target, nil
		},
	}
	claim := continuousRunnerClaim()
	claim.Task.TenantID = 7
	claim.Task.BatchSize = 100
	claim.Task.Config = postgresqlCDCGeometryRunnerConfig()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx, claim) }()
	select {
	case got := <-progress.committed:
		if got.TargetWriteGeneration != 1 {
			t.Fatalf("missing snapshot write generation: %+v", got)
		}
		if source.options.InitialPosition != plugin.ChangeStreamInitialZero || len(source.options.CommittedPositions) != 0 {
			t.Fatal("CDC must request offset zero without manufacturing a committed position")
		}
		if source.options.ConsumerGroup != "__addp_cdc_consumer.7.42.1" {
			t.Fatalf("consumer group = %q", source.options.ConsumerGroup)
		}
		if len(target.lastBatch.Changes) != 2 || target.lastBatch.Changes[0].Operation != plugin.TableChangeOperationUpsert || target.lastBatch.Changes[1].Operation != plugin.TableChangeOperationDelete {
			t.Fatalf("CDC target batch = %#v", target.lastBatch)
		}
		if target.prepareOptions.SpatialInfo == nil || target.prepareOptions.SpatialInfo.PrimaryGeometryName() != "geometry" ||
			target.prepareOptions.SpatialInfo.PrimarySRIDValue() != 4549 {
			t.Fatalf("CDC target spatial options = %#v", target.prepareOptions.SpatialInfo)
		}
		if _, ok := target.lastBatch.Changes[0].Row["geometry"].([]byte); !ok {
			t.Fatalf("CDC geometry row = %T, want []byte EWKB", target.lastBatch.Changes[0].Row["geometry"])
		}
	case <-time.After(time.Second):
		t.Fatal("CDC runner did not commit progress")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func snapshotCompletionRecord(offset int64) plugin.ChangeRecord {
	return plugin.ChangeRecord{
		Partition: "0", Offset: offset, Position: kafkaOffsetPosition("0", offset+1),
		Value: []byte(`{"id":"n","type":"COMPLETED","aggregate_type":"Initial Snapshot","additional_data":{"connector_name":"owned"},"timestamp":1}`),
	}
}

func snapshotTestRunner(source *fakeChangeStreamProvider, target *fakeChangeApplyProvider, states *fakeContinuousStateStore, progress *fakeContinuousProgressStore, scanner *fakePreparedTargetMetadataScanner) *DataSessionRunner {
	caps := (&postgresql.PostgreSQLPlugin{}).Capabilities()
	resolver := planner.StaticEngineResolver{20: {Type: "postgresql", Capabilities: &caps, ConnInfo: plugin.ConnectionInfo{"host": "unused"}}}
	return &DataSessionRunner{
		CheckTopicRead: allowTestTopic,
		ProtectionGate: allowSourceProtectionGate{}, States: states, Progress: progress, MetadataScanner: scanner,
		Resolver: resolver, WithCDCTargetWrite: allowTestCDCTarget, ReadCDCTargetConnection: fixtureCDCTargetConnection(resolver), CheckCDCSource: acceptTestCDCSource,
		Captures: &fakeCaptureStore{resource: &models.CaptureResource{
			TaskID: 42, TenantID: 7, Generation: 1, ConnectorName: "owned", SourceEngineID: 12,
			SourceType: models.CaptureSourcePostgreSQL, Status: models.CaptureStatusRunning, TopicName: "owned", ConsumerGroup: "owned",
			SourceIdentity: "addp://engine/12/path/public/orders?type=table", SourceDatabase: "business", SourceSchema: "public", SourceTable: "orders",
			TopicCreated: true, ConnectorCreated: true,
		}},
		InfraKafkaConnection: plugin.ConnectionInfo{"bootstrap_servers": "infra"},
		GetPlugin: func(kind string) (plugin.EnginePlugin, error) {
			if kind == "kafka" {
				return source, nil
			}
			return target, nil
		},
	}
}

func TestDataSessionRunnerPersistsSnapshotPhaseAcrossBatchesAndSessions(t *testing.T) {
	for _, scan := range []bool{false, true} {
		for _, resumed := range []bool{false, true} {
			t.Run(fmt.Sprintf("scan_%t/resumed_%t", scan, resumed), func(t *testing.T) {
				target := &fakeChangeApplyProvider{}
				states := &fakeContinuousStateStore{target: target}
				if resumed {
					states.initialStates = []models.SyncState{{ID: 1, TaskID: 42, Partition: "0", PositionType: plugin.ChangeStreamPositionTypeKafkaOffset, PositionVersion: plugin.ChangeStreamPositionVersionV1, Position: positionJSON(withDatabaseCDCInitialSnapshotCommitted(kafkaOffsetPosition("0", 1)))}}
				}
				first := snapshotCompletionRecord(0)
				if resumed {
					first = plugin.ChangeRecord{Partition: "0", Offset: 1, Position: kafkaOffsetPosition("0", 2), Key: []byte(`{"id":1}`), Value: []byte(debeziumEnvelope("c", `null`, `{"id":1}`, "business", "public", "orders"))}
				}
				second := plugin.ChangeRecord{Partition: "0", Offset: 2, Position: kafkaOffsetPosition("0", 3), Key: []byte(`{"id":2}`), Value: []byte(debeziumEnvelope("c", `null`, `{"id":2}`, "business", "public", "orders"))}
				reader := &fakeChangeStreamReader{batches: []*plugin.ChangeRecordBatch{{Records: []plugin.ChangeRecord{first}}, {Records: []plugin.ChangeRecord{second}}}}
				progress := &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 2)}
				scanner := &fakePreparedTargetMetadataScanner{}
				runner := snapshotTestRunner(&fakeChangeStreamProvider{reader: reader}, target, states, progress, scanner)
				claim := continuousRunnerClaim()
				claim.Task.TenantID = 7
				claim.Task.Config = postgresqlCDCRunnerConfig()
				claim.Task.AutoScanMetadata = scan
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- runner.Run(ctx, claim) }()
				for i := 0; i < 2; i++ {
					select {
					case <-progress.committed:
					case <-time.After(2 * time.Second):
						t.Fatal("missing committed batch")
					}
				}
				cancel()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				if len(states.positions) != 2 {
					t.Fatalf("committed positions: %d", len(states.positions))
				}
				for i, position := range states.positions {
					if !databaseCDCInitialSnapshotCommitted(map[string]plugin.ChangeStreamPosition{"0": position}) {
						t.Errorf("batch %d lost initial snapshot completion (scan=%t resumed=%t)", i, scan, resumed)
					}
				}
				want := 0
				if scan {
					want = 1
				}
				if scanner.calls != want {
					t.Fatalf("scan calls=%d want=%d", scanner.calls, want)
				}
			})
		}
	}
}

func TestDataSessionRunnerRecoversAfterTargetCommitOutcomeIsUnknown(t *testing.T) {
	claim := continuousRunnerClaim()
	claim.Task.TenantID = 7
	claim.Task.Config = postgresqlCDCRunnerConfig()
	claim.Task.AutoScanMetadata = true
	claim.Lease.ExecutionID = claim.Execution.ExecutionID
	snapshot := plugin.ChangeRecord{Partition: "0", Offset: 3, Position: kafkaOffsetPosition("0", 4), Key: []byte(`{"id":1}`), Value: []byte(debeziumEnvelope("r", "null", `{"id":1}`, "business", "public", "orders"))}
	complete := snapshotCompletionRecord(4)
	next := plugin.ChangeRecord{Partition: "0", Offset: 5, Position: kafkaOffsetPosition("0", 6), Key: []byte(`{"id":2}`), Value: []byte(debeziumEnvelope("c", "null", `{"id":2}`, "business", "public", "orders"))}

	// Model a committed target transaction with a lost reply. Use the same
	// replay filter as the SQL providers, including the ledger-ahead case.
	lost := errors.New("target commit outcome unknown")
	ledger := int64(3)
	var writes []int64
	target := &fakeChangeApplyProvider{}
	target.apply = func(batch *plugin.PartitionedTableChangeBatch, opts plugin.PartitionedTableChangeApplyOptions) (*plugin.PartitionedTableChangeApplyResult, error) {
		if opts.ApplyIdentity != claim.Task.ApplyIdentity || opts.SourceIdentity != "addp://engine/12/path/public/orders?type=table" ||
			!opts.RequireExistingLedger || batch.Partition != "0" {
			t.Fatal("CDC target ledger identity changed")
		}
		start, err := kafkaNextOffset(batch.StartPosition)
		if err != nil {
			return nil, err
		}
		end, err := kafkaNextOffset(batch.EndPosition)
		if err != nil {
			return nil, err
		}
		changes, skipped, err := pluginshared.FilterAndCoalesceTableChanges(batch, opts.Keys, start, ledger, end)
		if err != nil {
			return nil, err
		}
		for _, change := range changes {
			writes = append(writes, change.NextOffset)
		}
		first := ledger == 3
		ledger = max(ledger, end)
		if first {
			return nil, lost
		}
		return &plugin.PartitionedTableChangeApplyResult{Position: kafkaOffsetPosition("0", ledger), AppliedRecords: len(changes), SkippedRecords: skipped}, nil
	}
	states := &fakeContinuousStateStore{target: target, initialStates: []models.SyncState{{
		ID: 1, TaskID: 42, Partition: "0", PositionType: plugin.ChangeStreamPositionTypeKafkaOffset, PositionVersion: plugin.ChangeStreamPositionVersionV1, Position: positionJSON(kafkaOffsetPosition("0", 3)),
	}}}
	progress := &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 4)}
	scanner := &fakePreparedTargetMetadataScanner{scan: func(_ context.Context, got repository.RuntimeLeaseClaim, _ *planner.ContinuousPlan) error {
		if states.committedOffset != 5 || got.Lease.OwnerInstanceID != "worker-b" {
			t.Errorf("scan at offset %d by %s", states.committedOffset, got.Lease.OwnerInstanceID)
		}
		return nil
	}}
	first := &fakeChangeStreamProvider{reader: &fakeChangeStreamReader{batch: &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{snapshot, complete}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := snapshotTestRunner(first, target, states, progress, scanner).Run(ctx, claim)
	if !errors.Is(err, lost) || ledger != 5 || !slices.Equal(writes, []int64{4}) || states.commitCalls != 0 || len(progress.committed) != 0 || scanner.calls != 0 {
		t.Fatalf("lost reply: err=%v ledger=%d writes=%v commits=%d progress=%d scans=%d", err, ledger, writes, states.commitCalls, len(progress.committed), scanner.calls)
	}

	// A new lease replays a shorter first poll. The target ledger already
	// covers COMPLETED, but the new session has not yet consumed it.
	claim.Lease.OwnerInstanceID = "worker-b"
	claim.Lease.FencingToken++
	claim.Execution.ExecutionID = uuid.NewString()
	claim.Lease.ExecutionID = claim.Execution.ExecutionID
	states.expectedLease = &claim.Lease
	exhausted := errors.New("replay exhausted")
	resumed := &fakeChangeStreamProvider{reader: &fakeChangeStreamReader{batches: []*plugin.ChangeRecordBatch{
		{Records: []plugin.ChangeRecord{snapshot}}, {Records: []plugin.ChangeRecord{complete}}, {Records: []plugin.ChangeRecord{next}},
	}, endErr: exhausted}}
	err = snapshotTestRunner(resumed, target, states, progress, scanner).Run(ctx, claim)
	if !errors.Is(err, exhausted) {
		t.Fatal(err)
	}
	if resumed.options.InitialPosition != plugin.ChangeStreamInitialZero {
		t.Fatal("CDC takeover must retain the no-reset policy after a checkpoint")
	}
	if got := resumed.options.CommittedPositions["0"].Values["next_offset"]; got != "3" {
		t.Fatalf("resume offset=%s, want 3", got)
	}
	if ledger != 6 || !slices.Equal(writes, []int64{4, 6}) || len(states.positions) != 3 || scanner.calls != 1 {
		t.Fatalf("after takeover: ledger=%d writes=%v positions=%v scans=%d", ledger, writes, states.positions, scanner.calls)
	}
	if len(progress.committed) != 3 {
		t.Fatalf("expected 3 progress records, got %d", len(progress.committed))
	}
	for i, pos := range states.positions {
		got := <-progress.committed
		if (got.TargetWriteGeneration == 1) != (i == 2) {
			t.Fatalf("only new DML proves a write: batch %d progress %+v", i, got)
		}
		if pos.Values["next_offset"] != fmt.Sprint(i+4) || (pos.Values[databaseCDCInitialSnapshotCommittedKey] == "true") != (i >= 1) {
			t.Fatalf("replayed position %d = %+v", i, pos)
		}
	}
}

func TestDataSessionRunnerRejectsUnconfirmedCDCCompletion(t *testing.T) {
	for name, position := range map[string]plugin.ChangeStreamPosition{
		"behind":          kafkaOffsetPosition("0", 0),
		"wrong_partition": kafkaOffsetPosition("1", 1),
	} {
		t.Run(name, func(t *testing.T) {
			claim := continuousRunnerClaim()
			claim.Task.TenantID = 7
			claim.Task.Config = postgresqlCDCRunnerConfig()
			claim.Task.AutoScanMetadata = true
			source := &fakeChangeStreamProvider{reader: &fakeChangeStreamReader{
				batch:  &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{snapshotCompletionRecord(0)}},
				endErr: context.Canceled,
			}}
			target := &fakeChangeApplyProvider{apply: func(*plugin.PartitionedTableChangeBatch, plugin.PartitionedTableChangeApplyOptions) (*plugin.PartitionedTableChangeApplyResult, error) {
				return &plugin.PartitionedTableChangeApplyResult{Position: position}, nil
			}}
			states := &fakeContinuousStateStore{target: target}
			progress := &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 1)}
			scanner := &fakePreparedTargetMetadataScanner{}
			err := snapshotTestRunner(source, target, states, progress, scanner).Run(context.Background(), claim)
			if !target.applied || err == nil || !strings.Contains(err.Error(), "CDC target") || states.commitCalls != 0 || len(progress.committed) != 0 || scanner.calls != 0 {
				t.Fatalf("unconfirmed completion: err=%v commits=%d progress=%d scans=%d", err, states.commitCalls, len(progress.committed), scanner.calls)
			}
		})
	}
}

func TestDataSessionRunnerConsumesRegisteredMySQLCDCGeneration(t *testing.T) {
	targetCaps := (&postgresql.PostgreSQLPlugin{}).Capabilities()
	resolver := planner.StaticEngineResolver{
		12: {Type: "mysql"},
		20: {Type: "postgresql", ConnInfo: plugin.ConnectionInfo{"host": "unused"}, Capabilities: &targetCaps},
	}
	reader := &fakeChangeStreamReader{batch: &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{{
		Topic: "__addp_cdc.7.42.1", Partition: "0", Offset: 0, Key: []byte(`{"id":2}`),
		Value:    []byte(mysqlDebeziumEnvelope("r", `null`, `{"id":2,"payload":""}`, "business", "orders")),
		Position: kafkaOffsetPosition("0", 1),
	}}}}
	source := &fakeChangeStreamProvider{reader: reader}
	target := &fakeChangeApplyProvider{}
	progress := &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 1)}
	runner := &DataSessionRunner{
		CheckTopicRead: allowTestTopic,
		ProtectionGate: allowSourceProtectionGate{},
		Resolver:       resolver, States: &fakeContinuousStateStore{target: target}, Progress: progress,
		WithCDCTargetWrite: allowTestCDCTarget, ReadCDCTargetConnection: fixtureCDCTargetConnection(resolver), CheckCDCSource: acceptTestCDCSource, Captures: &fakeCaptureStore{resource: &models.CaptureResource{
			TaskID: 42, TenantID: 7, ConnectorName: "addp-cdc.7.42.1", SourceEngineID: 12, SourceType: models.CaptureSourceMySQL, Status: models.CaptureStatusRunning,
			TopicName: "__addp_cdc.7.42.1", ConsumerGroup: "__addp_cdc_consumer.7.42.1",
			SourceIdentity: "addp://engine/12/path/business/orders?type=table",
			SourceDatabase: "business", SourceTable: "orders", TopicCreated: true, ConnectorCreated: true,
		}},
		InfraKafkaConnection: plugin.ConnectionInfo{"bootstrap_servers": "infra"}, PollTimeout: time.Millisecond,
		GetPlugin: func(engineType string) (plugin.EnginePlugin, error) {
			if engineType == "kafka" {
				return source, nil
			}
			return target, nil
		},
	}
	claim := continuousRunnerClaim()
	claim.Task.TenantID = 7
	claim.Task.BatchSize = 100
	claim.Task.Config = mysqlCDCRunnerConfig()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx, claim) }()
	select {
	case <-progress.committed:
		if len(target.lastBatch.Changes) != 1 || target.lastBatch.Changes[0].Operation != plugin.TableChangeOperationUpsert {
			t.Fatalf("MySQL CDC target batch = %#v", target.lastBatch)
		}
		payload, ok := target.lastBatch.Changes[0].Row["payload"].([]byte)
		if !ok || len(payload) != 0 {
			t.Fatalf("MySQL CDC empty BLOB = %#v", target.lastBatch.Changes[0].Row["payload"])
		}
	case <-time.After(time.Second):
		t.Fatal("MySQL CDC runner did not commit progress")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestDataSessionRunnerRecordsIncompatiblePostgreSQLCDCSchemaField(t *testing.T) {
	targetCaps := (&postgresql.PostgreSQLPlugin{}).Capabilities()
	resolver := planner.StaticEngineResolver{
		12: {Type: "postgresql", ConnInfo: plugin.ConnectionInfo{"database": "business"}},
		20: {Type: "postgresql", ConnInfo: plugin.ConnectionInfo{"host": "unused"}, Capabilities: &targetCaps},
	}
	reader := &fakeChangeStreamReader{batch: &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{{
		Topic: "__addp_cdc.7.42.1", Partition: "0", Offset: 0,
		Key: []byte(`{"id":1}`), Value: []byte(debeziumEnvelope("c", `null`, `{"id":"bad"}`, "business", "public", "orders")),
		Position: kafkaOffsetPosition("0", 1),
	}}}}
	target := &fakeChangeApplyProvider{}
	progress := &fakeContinuousProgressStore{schemaChange: make(chan repository.ContinuousSchemaChange, 1)}
	runner := &DataSessionRunner{
		CheckTopicRead: allowTestTopic,
		ProtectionGate: allowSourceProtectionGate{},
		Resolver:       resolver, States: &fakeContinuousStateStore{target: target}, Progress: progress,
		WithCDCTargetWrite: allowTestCDCTarget, ReadCDCTargetConnection: fixtureCDCTargetConnection(resolver), CheckCDCSource: acceptTestCDCSource, Captures: &fakeCaptureStore{resource: &models.CaptureResource{
			TaskID: 42, TenantID: 7, ConnectorName: "addp-cdc.7.42.1", SourceEngineID: 12, SourceType: models.CaptureSourcePostgreSQL, Status: models.CaptureStatusRunning,
			TopicName: "__addp_cdc.7.42.1", ConsumerGroup: "__addp_cdc_consumer.7.42.1",
			SourceIdentity: "addp://engine/12/path/public/orders?type=table",
			SourceDatabase: "business", SourceSchema: "public", SourceTable: "orders",
			TopicCreated: true, ConnectorCreated: true,
		}},
		InfraKafkaConnection: plugin.ConnectionInfo{"bootstrap_servers": "infra"}, PollTimeout: time.Millisecond,
		GetPlugin: func(engineType string) (plugin.EnginePlugin, error) {
			if engineType == "kafka" {
				return &fakeChangeStreamProvider{reader: reader}, nil
			}
			return target, nil
		},
	}
	claim := continuousRunnerClaim()
	claim.Task.TenantID = 7
	claim.Task.Config = postgresqlCDCRunnerConfig()
	err := runner.Run(context.Background(), claim)
	var schemaErr *SchemaChangeError
	if !errors.As(err, &schemaErr) {
		t.Fatalf("Run() error = %v, want SchemaChangeError", err)
	}
	select {
	case change := <-progress.schemaChange:
		if change.Scope != "Debezium after" || len(change.IncompatibleFields) != 1 || change.IncompatibleFields[0] != "id" {
			t.Fatalf("recorded schema change = %#v", change)
		}
	default:
		t.Fatal("schema change was not recorded")
	}
	if target.applied {
		t.Fatal("target applied an incompatible CDC event")
	}
}

func TestDecodeAndMapRecordRejectsUnknownAndMissingRequiredFields(t *testing.T) {
	plan := &planner.ContinuousPlan{
		Mappings: []planner.ContinuousFieldPlan{
			{Source: "id", Target: "id", Type: "int", Nullable: false},
			{Source: "name", Target: "name", Type: "string", Nullable: false},
		},
		SourceKeys: []string{"id"}, Target: planner.ContinuousTargetPlan{Keys: []string{"id"}},
	}
	for _, value := range [][]byte{
		[]byte(`{"id":1,"name":"ok","extra":true}`),
		[]byte(`{"id":1}`),
		[]byte(`{"id":null,"name":"bad"}`),
		[]byte(`{"id":"not-an-int","name":"bad"}`),
	} {
		if _, err := decodeAndMapRecord(plugin.ChangeRecord{Value: value}, plan); err == nil {
			t.Fatalf("decodeAndMapRecord(%s) error = nil", value)
		}
	}
}

func TestDecodeAndMapRecordUsesStableUnknownFieldError(t *testing.T) {
	plan := &planner.ContinuousPlan{
		Mappings:   []planner.ContinuousFieldPlan{{Source: "id", Target: "id", Type: "int", Nullable: false}},
		SourceKeys: []string{"id"}, Target: planner.ContinuousTargetPlan{Keys: []string{"id"}},
	}
	for index := 0; index < 20; index++ {
		_, err := decodeAndMapRecord(plugin.ChangeRecord{Value: []byte(`{"id":1,"z":true,"a":true}`)}, plan)
		var dataErr *RecordDataError
		if !errors.As(err, &dataErr) || dataErr.Message != `unknown source field "a"` {
			t.Fatalf("stable unknown-field error = %#v", dataErr)
		}
	}
}

func TestDataSessionRunnerDeadLettersThenSkipsThenCommits(t *testing.T) {
	events := []string{}
	reader := &fakeChangeStreamReader{batch: &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{
		{Topic: "orders.events", Partition: "0", Offset: 4, Value: []byte(`{"id":"bad","name":"invalid"}`), Position: kafkaOffsetPosition("0", 5)},
		{Topic: "orders.events", Partition: "0", Offset: 5, Value: []byte(`{"id":7,"name":"valid"}`), Position: kafkaOffsetPosition("0", 6)},
	}}}
	target := &fakeChangeApplyProvider{events: &events}
	states := &fakeContinuousStateStore{target: target, events: &events}
	progress := &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 1)}
	recorder := &fakeDeadLetterRecorder{events: &events}
	runner := continuousTestRunner(reader, target, states, progress)
	runner.DeadLetters = recorder
	claim := continuousRunnerClaim()
	claim.Task.Config["runtime"].(map[string]interface{})["record_failure"] = map[string]interface{}{"mode": "dead_letter"}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx, claim) }()
	select {
	case <-progress.committed:
		if len(target.lastBatch.Changes) != 2 || target.lastBatch.Changes[0].Operation != plugin.TableChangeOperationSkip ||
			target.lastBatch.Changes[0].Row != nil || target.lastBatch.Changes[1].Operation != plugin.TableChangeOperationUpsert {
			t.Fatalf("dead-letter target batch = %#v", target.lastBatch)
		}
		if got := recorder.request.Error; got.Code != "incompatible_field_type" || got.Category != recordErrorCategoryTypeConversion {
			t.Fatalf("dead-letter error = %#v", got)
		}
		if want := []string{"dead_letter", "apply", "commit"}; fmt.Sprint(events) != fmt.Sprint(want) {
			t.Fatalf("operation order = %v, want %v", events, want)
		}
	case <-time.After(time.Second):
		t.Fatal("dead-letter runner did not commit progress")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestDataSessionRunnerDeadLetterFailureDoesNotApplyOrCommit(t *testing.T) {
	events := []string{}
	reader := &fakeChangeStreamReader{batch: &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{{
		Topic: "orders.events", Partition: "0", Offset: 4, Value: []byte(`not-json`), Position: kafkaOffsetPosition("0", 5),
	}}}}
	target := &fakeChangeApplyProvider{events: &events}
	states := &fakeContinuousStateStore{target: target, events: &events}
	runner := continuousTestRunner(reader, target, states, &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 1)})
	runner.DeadLetters = &fakeDeadLetterRecorder{events: &events, err: errors.New("DLQ unavailable")}
	claim := continuousRunnerClaim()
	claim.Task.Config["runtime"].(map[string]interface{})["record_failure"] = map[string]interface{}{"mode": "dead_letter"}

	err := runner.Run(context.Background(), claim)
	if err == nil || target.applied || states.commitCalls != 0 {
		t.Fatalf("Run() error=%v applied=%v commits=%d", err, target.applied, states.commitCalls)
	}
	if want := []string{"dead_letter"}; fmt.Sprint(events) != fmt.Sprint(want) {
		t.Fatalf("operation order = %v, want %v", events, want)
	}
}

func TestDataSessionRunnerTargetFailureAfterDeadLetterDoesNotCommit(t *testing.T) {
	events := []string{}
	reader := &fakeChangeStreamReader{batch: &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{{
		Topic: "orders.events", Partition: "0", Offset: 4, Value: []byte(`not-json`), Position: kafkaOffsetPosition("0", 5),
	}}}}
	target := &fakeChangeApplyProvider{events: &events, applyErr: errors.New("target unavailable")}
	states := &fakeContinuousStateStore{target: target, events: &events}
	runner := continuousTestRunner(reader, target, states, &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 1)})
	runner.DeadLetters = &fakeDeadLetterRecorder{events: &events}
	claim := continuousRunnerClaim()
	claim.Task.Config["runtime"].(map[string]interface{})["record_failure"] = map[string]interface{}{"mode": "dead_letter"}

	err := runner.Run(context.Background(), claim)
	if err == nil || states.commitCalls != 0 {
		t.Fatalf("Run() error=%v commits=%d", err, states.commitCalls)
	}
	if want := []string{"dead_letter", "apply"}; fmt.Sprint(events) != fmt.Sprint(want) {
		t.Fatalf("operation order = %v, want %v", events, want)
	}
}

func TestDataSessionRunnerCASFailureOccursAfterDeadLetterAndSkip(t *testing.T) {
	events := []string{}
	reader := &fakeChangeStreamReader{batch: &plugin.ChangeRecordBatch{Records: []plugin.ChangeRecord{{
		Topic: "orders.events", Partition: "0", Offset: 4, Value: []byte(`not-json`), Position: kafkaOffsetPosition("0", 5),
	}}}}
	target := &fakeChangeApplyProvider{events: &events}
	states := &fakeContinuousStateStore{target: target, events: &events, commitErr: errors.New("fenced")}
	runner := continuousTestRunner(reader, target, states, &fakeContinuousProgressStore{committed: make(chan repository.ContinuousProgress, 1)})
	runner.DeadLetters = &fakeDeadLetterRecorder{events: &events}
	claim := continuousRunnerClaim()
	claim.Task.Config["runtime"].(map[string]interface{})["record_failure"] = map[string]interface{}{"mode": "dead_letter"}

	err := runner.Run(context.Background(), claim)
	if err == nil || states.commitCalls != 1 {
		t.Fatalf("Run() error=%v commits=%d", err, states.commitCalls)
	}
	if want := []string{"dead_letter", "apply", "commit"}; fmt.Sprint(events) != fmt.Sprint(want) {
		t.Fatalf("operation order = %v, want %v", events, want)
	}
}

func continuousTestRunner(reader *fakeChangeStreamReader, target *fakeChangeApplyProvider, states *fakeContinuousStateStore, progress *fakeContinuousProgressStore) *DataSessionRunner {
	sourceCaps := (&kafka.KafkaPlugin{}).Capabilities()
	targetCaps := (&postgresql.PostgreSQLPlugin{}).Capabilities()
	return &DataSessionRunner{
		CheckTopicRead: allowTestTopic,
		ProtectionGate: allowSourceProtectionGate{},
		Resolver: planner.StaticEngineResolver{
			30: {Type: "kafka", ConnInfo: plugin.ConnectionInfo{"bootstrap_servers": "unused"}, Capabilities: &sourceCaps},
			8:  {Type: "postgresql", ConnInfo: plugin.ConnectionInfo{"host": "unused"}, Capabilities: &targetCaps},
		},
		States: states, Progress: progress, PollTimeout: time.Millisecond,
		GetPlugin: func(engineType string) (plugin.EnginePlugin, error) {
			if engineType == "kafka" {
				return &fakeChangeStreamProvider{reader: reader}, nil
			}
			return target, nil
		},
	}
}

func continuousRunnerClaim() repository.RuntimeLeaseClaim {
	return repository.RuntimeLeaseClaim{
		Task: models.TransferTask{
			ID: 42, ApplyIdentity: uuid.NewString(), TaskType: "sync", Config: continuousRunnerConfig(),
		},
		Execution: commonExecution.TaskExecution{ExecutionID: "exec-continuous"},
		Lease:     models.RuntimeLease{TaskID: 42, OwnerInstanceID: "worker-a", FencingToken: 3},
	}
}

type fakePreparedTargetMetadataScanner struct {
	calls int
	scan  func(context.Context, repository.RuntimeLeaseClaim, *planner.ContinuousPlan) error
}

func (s *fakePreparedTargetMetadataScanner) ScanPreparedTarget(ctx context.Context, claim repository.RuntimeLeaseClaim, plan *planner.ContinuousPlan) error {
	s.calls++
	if s.scan == nil {
		return nil
	}
	return s.scan(ctx, claim, plan)
}

func continuousRunnerConfig() models.JSONMap {
	return models.JSONMap{
		"runtime": map[string]interface{}{"boundary": "continuous", "record_failure": map[string]interface{}{"mode": "block"}},
		"load":    map[string]interface{}{"mode": "incremental", "change_detection": map[string]interface{}{"type": "kafka"}},
		"source": map[string]interface{}{
			"locator": "addp://engine/30/path/orders.events?type=topic", "representation": "native",
			"change_stream": map[string]interface{}{
				"envelope": "record", "encoding": "json", "key": map[string]interface{}{"source": "value", "fields": []interface{}{"id"}},
				"start": map[string]interface{}{"mode": "committed", "initial": "earliest"}, "poll_batch_size": 100,
			},
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/8/path/public?type=schema", "name": "orders", "data_type": "table", "representation": "native",
			"policy": map[string]interface{}{"apply_mode": "upsert", "keys": []interface{}{"id"}},
		},
		"transforms": []interface{}{map[string]interface{}{
			"type": "field_mapping", "version": "v1", "mode": "project",
			"fields": []interface{}{
				map[string]interface{}{"source": "id", "target": "id", "target_type": "int", "nullable": false},
				map[string]interface{}{"source": "name", "target": "name", "target_type": "string", "nullable": false},
			},
		}},
	}
}

func postgresqlCDCRunnerConfig() models.JSONMap {
	return models.JSONMap{
		"runtime": map[string]interface{}{"boundary": "continuous", "record_failure": map[string]interface{}{"mode": "block"}},
		"load": map[string]interface{}{
			"mode": "incremental", "change_detection": map[string]interface{}{"type": "cdc", "bootstrap": "initial_snapshot"},
		},
		"source": map[string]interface{}{
			"locator": "addp://engine/12/path/public/orders?type=table", "data_type": "table", "representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/20/path/public?type=schema", "name": "orders_cdc", "data_type": "table", "representation": "native",
			"policy": map[string]interface{}{"apply_mode": "upsert_delete", "keys": []interface{}{"id"}},
		},
		"transforms": []interface{}{map[string]interface{}{
			"type": "field_mapping", "version": "v1", "mode": "project",
			"fields": []interface{}{map[string]interface{}{
				"source": "id", "target": "id", "target_type": "bigint", "nullable": false,
			}},
		}},
	}
}

func postgresqlCDCGeometryRunnerConfig() models.JSONMap {
	config := postgresqlCDCRunnerConfig()
	transform := config["transforms"].([]interface{})[0].(map[string]interface{})
	transform["fields"] = append(transform["fields"].([]interface{}), map[string]interface{}{
		"source": "shape", "target": "geometry", "target_type": "geometry", "nullable": true,
	})
	return config
}

func mysqlCDCRunnerConfig() models.JSONMap {
	config := postgresqlCDCRunnerConfig()
	config["source"].(map[string]interface{})["locator"] = "addp://engine/12/path/business/orders?type=table"
	transform := config["transforms"].([]interface{})[0].(map[string]interface{})
	transform["fields"] = append(transform["fields"].([]interface{}), map[string]interface{}{
		"source": "payload", "target": "payload", "target_type": "bytes", "nullable": true,
	})
	return config
}

type fakeChangeStreamProvider struct {
	reader  plugin.ChangeStreamReader
	options plugin.ChangeStreamReadOptions
}

func (p *fakeChangeStreamProvider) Type() string                                       { return "kafka" }
func (p *fakeChangeStreamProvider) DisplayName() string                                { return "fake kafka" }
func (p *fakeChangeStreamProvider) EngineOrigin() string                               { return "general" }
func (p *fakeChangeStreamProvider) DefaultPort() int                                   { return 9092 }
func (p *fakeChangeStreamProvider) RequiredFields() []string                           { return nil }
func (p *fakeChangeStreamProvider) SensitiveFields() []string                          { return nil }
func (p *fakeChangeStreamProvider) ValidateConnectionInfo(plugin.ConnectionInfo) error { return nil }
func (p *fakeChangeStreamProvider) TestConnection(context.Context, plugin.ConnectionInfo) error {
	return nil
}
func (p *fakeChangeStreamProvider) Capabilities() plugin.EngineCapabilities {
	return (&kafka.KafkaPlugin{}).Capabilities()
}
func (p *fakeChangeStreamProvider) StoreSemantics() plugin.StoreSemantics {
	return plugin.StoreSemanticsFromCapabilities(p.Capabilities())
}
func (p *fakeChangeStreamProvider) OpenChangeStream(_ context.Context, _ plugin.ConnectionInfo, _ plugin.EngineCatalogPath, options plugin.ChangeStreamReadOptions) (plugin.ChangeStreamReader, error) {
	p.options = options
	p.options.CommittedPositions = maps.Clone(options.CommittedPositions)
	return p.reader, nil
}

type fakeCaptureStore struct {
	committed   *int64
	positionErr error
	resource    *models.CaptureResource
	calls       int
}

func (s *fakeCaptureStore) ClaimedBufferPosition(context.Context, repository.RuntimeLeaseClaim, *models.CaptureResource) (*int64, error) {
	return s.committed, s.positionErr
}

func (s *fakeCaptureStore) GetLatest(context.Context, uint, uint) (*models.CaptureResource, error) {
	s.calls++
	return s.resource, nil
}

func TestDataSessionRunnerProjectsTypedDatabaseCDCCaptureFacts(t *testing.T) {
	store := &fakeCaptureStore{resource: &models.CaptureResource{
		Generation: 3,
		SourceRecovery: models.JSONMap{
			"schema_version": "capture.source_recovery/v1", "provider": "oracle", "health": "healthy",
			"capture_position": "6240469", "private_error": "must-not-leak",
		},
		SourceTransactions: models.JSONMap{
			"schema_version": "capture.source_transactions/v1", "provider": "oracle", "status": "available",
			"active_count": 1, "used_undo_blocks": "1", "private_error": "must-not-leak",
		},
	}}
	runner := &DataSessionRunner{Captures: store}
	facts, err := runner.captureFacts(context.Background(), continuousRunnerClaim(), &planner.ContinuousPlan{CDC: &planner.DatabaseCDCSourcePlan{}})
	if err != nil {
		t.Fatalf("captureFacts() error = %v", err)
	}
	if facts == nil || facts.Generation != 3 || facts.SourceRecovery == nil || facts.SourceRecovery.CapturePosition != "6240469" || facts.SourceTransactions == nil || facts.SourceTransactions.ActiveCount != 1 {
		t.Fatalf("capture facts = %#v", facts)
	}
	data, err := json.Marshal(facts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "must-not-leak") || strings.Contains(string(data), "private_error") {
		t.Fatalf("capture facts leaked private fields: %s", data)
	}
}

func TestDataSessionRunnerOmitsCaptureFactsForBusinessKafka(t *testing.T) {
	store := &fakeCaptureStore{resource: &models.CaptureResource{Generation: 3}}
	runner := &DataSessionRunner{Captures: store}
	facts, err := runner.captureFacts(context.Background(), continuousRunnerClaim(), &planner.ContinuousPlan{})
	if err != nil || facts != nil || store.calls != 0 {
		t.Fatalf("captureFacts() facts=%#v calls=%d error=%v", facts, store.calls, err)
	}
}

type fakeChangeStreamReader struct {
	endErr  error
	batch   *plugin.ChangeRecordBatch
	batches []*plugin.ChangeRecordBatch
	sent    bool
}

func (r *fakeChangeStreamReader) PositionRanges(context.Context) ([]plugin.ChangeStreamPositionRange, error) {
	return []plugin.ChangeStreamPositionRange{{
		Partition: "0", Earliest: kafkaOffsetPosition("0", 0), Latest: kafkaOffsetPosition("0", 6),
	}}, nil
}

func (r *fakeChangeStreamReader) Poll(ctx context.Context, _ int) (*plugin.ChangeRecordBatch, error) {
	if len(r.batches) > 0 {
		batch := r.batches[0]
		r.batches = r.batches[1:]
		r.sent = true
		return batch, nil
	}
	if !r.sent {
		r.sent = true
		return r.batch, nil
	}
	if r.endErr != nil {
		return nil, r.endErr
	}
	<-ctx.Done()
	return nil, ctx.Err()
}
func (r *fakeChangeStreamReader) Assignments() []string                  { return []string{"0"} }
func (r *fakeChangeStreamReader) Pause(context.Context, []string) error  { return nil }
func (r *fakeChangeStreamReader) Resume(context.Context, []string) error { return nil }
func (r *fakeChangeStreamReader) Close(context.Context) error            { return nil }

type fakeChangeApplyProvider struct {
	apply          func(*plugin.PartitionedTableChangeBatch, plugin.PartitionedTableChangeApplyOptions) (*plugin.PartitionedTableChangeApplyResult, error)
	prepared       bool
	applied        bool
	prepareOptions plugin.PartitionedTableChangeApplyOptions
	lastBatch      *plugin.PartitionedTableChangeBatch
	events         *[]string
	applyErr       error
}

func (p *fakeChangeApplyProvider) Type() string                                       { return "postgresql" }
func (p *fakeChangeApplyProvider) DisplayName() string                                { return "fake postgresql" }
func (p *fakeChangeApplyProvider) EngineOrigin() string                               { return "general" }
func (p *fakeChangeApplyProvider) DefaultPort() int                                   { return 5432 }
func (p *fakeChangeApplyProvider) RequiredFields() []string                           { return nil }
func (p *fakeChangeApplyProvider) SensitiveFields() []string                          { return nil }
func (p *fakeChangeApplyProvider) ValidateConnectionInfo(plugin.ConnectionInfo) error { return nil }
func (p *fakeChangeApplyProvider) TestConnection(context.Context, plugin.ConnectionInfo) error {
	return nil
}
func (p *fakeChangeApplyProvider) Capabilities() plugin.EngineCapabilities {
	return (&postgresql.PostgreSQLPlugin{}).Capabilities()
}
func (p *fakeChangeApplyProvider) StoreSemantics() plugin.StoreSemantics {
	return plugin.StoreSemanticsFromCapabilities(p.Capabilities())
}
func (p *fakeChangeApplyProvider) PreparePartitionedTableChangeApply(_ context.Context, _ plugin.ConnectionInfo, _ plugin.EngineCatalogPath, options plugin.PartitionedTableChangeApplyOptions) error {
	p.prepared = true
	p.prepareOptions = options
	return nil
}
func (p *fakeChangeApplyProvider) ApplyPartitionedTableChanges(_ context.Context, _ plugin.ConnectionInfo, _ plugin.EngineCatalogPath, batch *plugin.PartitionedTableChangeBatch, opts plugin.PartitionedTableChangeApplyOptions) (*plugin.PartitionedTableChangeApplyResult, error) {
	if p.events != nil {
		*p.events = append(*p.events, "apply")
	}
	p.applied = true
	p.lastBatch = batch
	if p.apply != nil {
		return p.apply(batch, opts)
	}
	if p.applyErr != nil {
		return nil, p.applyErr
	}
	return &plugin.PartitionedTableChangeApplyResult{AppliedRecords: 1, SkippedRecords: 1, Position: batch.EndPosition}, nil
}

type fakeContinuousStateStore struct {
	expectedLease   *models.RuntimeLease
	target          *fakeChangeApplyProvider
	committedOffset int64
	events          *[]string
	commitErr       error
	commitCalls     int
	initialStates   []models.SyncState
	positions       []plugin.ChangeStreamPosition
}

func (s *fakeContinuousStateStore) List(context.Context, uint, string) ([]models.SyncState, error) {
	return s.initialStates, nil
}
func (s *fakeContinuousStateStore) ClaimContinuousPartition(context.Context, uint, string, string, string, string, string, uint64) (*models.SyncState, error) {
	if len(s.initialStates) > 0 {
		state := s.initialStates[0]
		return &state, nil
	}
	return &models.SyncState{ID: 1, TaskID: 42, Partition: "0", PositionType: plugin.ChangeStreamPositionTypeKafkaOffset, PositionVersion: plugin.ChangeStreamPositionVersionV1}, nil
}
func (s *fakeContinuousStateStore) CommitContinuousPosition(_ context.Context, _, _ uint, _ uint64, token uint64, owner string, position models.JSONMap, executionID string) error {
	s.commitCalls++
	if lease := s.expectedLease; lease != nil && (token != lease.FencingToken || owner != lease.OwnerInstanceID || executionID != lease.ExecutionID) {
		return errors.New("position committed with wrong lease")
	}
	if s.events != nil {
		*s.events = append(*s.events, "commit")
	}
	if !s.target.applied {
		return errors.New("position committed before target apply")
	}
	if s.commitErr != nil {
		return s.commitErr
	}
	state := &models.SyncState{Partition: "0", Position: position}
	parsed, _, err := syncStatePosition(state)
	if err != nil {
		return err
	}
	s.positions = append(s.positions, parsed)
	s.committedOffset, err = kafkaNextOffset(parsed)
	return err
}

type fakeDeadLetterRecorder struct {
	events  *[]string
	err     error
	request deadletter.RecordRequest
}

func (r *fakeDeadLetterRecorder) Record(_ context.Context, request deadletter.RecordRequest) (*models.DeadLetter, error) {
	if r.events != nil {
		*r.events = append(*r.events, "dead_letter")
	}
	r.request = request
	if r.err != nil {
		return nil, r.err
	}
	return &models.DeadLetter{Identity: "dead-letter"}, nil
}

type fakeContinuousProgressStore struct {
	committed    chan repository.ContinuousProgress
	schemaChange chan repository.ContinuousSchemaChange
	diagnostics  chan recordedContinuousDiagnostics
}

type recordedContinuousDiagnostics struct {
	diagnostics repository.ContinuousDiagnostics
	capture     *repository.ContinuousCaptureFacts
}

func (s *fakeContinuousProgressStore) RecordProgress(_ context.Context, _ repository.RuntimeLeaseClaim, progress repository.ContinuousProgress) error {
	s.committed <- progress
	return nil
}

func (s *fakeContinuousProgressStore) RecordDiagnostics(_ context.Context, _ repository.RuntimeLeaseClaim, diagnostics repository.ContinuousDiagnostics, capture *repository.ContinuousCaptureFacts) error {
	if s.diagnostics != nil {
		s.diagnostics <- recordedContinuousDiagnostics{diagnostics: diagnostics, capture: capture}
	}
	return nil
}

func (s *fakeContinuousProgressStore) RecordSchemaChange(_ context.Context, _ repository.RuntimeLeaseClaim, change repository.ContinuousSchemaChange) error {
	if s.schemaChange != nil {
		s.schemaChange <- change
	}
	return nil
}

func TestCollectContinuousDiagnosticsCalculatesLagAndRetentionHealth(t *testing.T) {
	sampledAt := time.Date(2026, 7, 13, 10, 0, 0, 0, time.UTC)
	reader := &diagnosticsChangeStreamReader{ranges: []plugin.ChangeStreamPositionRange{{
		Partition: "0", Earliest: kafkaOffsetPosition("0", 0), Latest: kafkaOffsetPosition("0", 100),
	}}}
	committed := map[string]plugin.ChangeStreamPosition{"0": kafkaOffsetPosition("0", 50)}
	previous := map[string]sourceLatestSample{"0": {Latest: 80, SampledAt: sampledAt.Add(-10 * time.Second)}}

	diagnostics, _ := collectContinuousDiagnostics(
		context.Background(), reader, committed,
		map[string]time.Time{"0": sampledAt.Add(-5 * time.Second)}, previous, sampledAt,
		time.Minute, 10*time.Second, 30*time.Second,
	)
	partition := diagnostics.Partitions["0"]
	if diagnostics.Health != continuousHealthDegraded || partition.Health != continuousHealthDegraded {
		t.Fatalf("health = %q/%q, want degraded", diagnostics.Health, partition.Health)
	}
	if partition.LagRecords == nil || *partition.LagRecords != 50 {
		t.Fatalf("lag = %#v, want 50", partition.LagRecords)
	}
	if partition.RecoveryHeadroomRecords == nil || *partition.RecoveryHeadroomRecords != 50 {
		t.Fatalf("headroom = %#v, want 50", partition.RecoveryHeadroomRecords)
	}
	if partition.SourceRateRecordsPerSecond == nil || *partition.SourceRateRecordsPerSecond != 2 {
		t.Fatalf("source rate = %#v, want 2", partition.SourceRateRecordsPerSecond)
	}
	if partition.RetentionHorizonSeconds == nil || *partition.RetentionHorizonSeconds != 25 {
		t.Fatalf("retention horizon = %#v, want 25", partition.RetentionHorizonSeconds)
	}
}

func TestCollectContinuousDiagnosticsMarksLostRetentionCritical(t *testing.T) {
	reader := &diagnosticsChangeStreamReader{ranges: []plugin.ChangeStreamPositionRange{{
		Partition: "0", Earliest: kafkaOffsetPosition("0", 20), Latest: kafkaOffsetPosition("0", 100),
	}}}
	diagnostics, _ := collectContinuousDiagnostics(
		context.Background(), reader,
		map[string]plugin.ChangeStreamPosition{"0": kafkaOffsetPosition("0", 10)}, nil, nil, time.Now(),
		6*time.Hour, time.Hour, 5*time.Minute,
	)
	partition := diagnostics.Partitions["0"]
	if diagnostics.Health != continuousHealthCritical || partition.Health != continuousHealthCritical {
		t.Fatalf("health = %q/%q, want critical", diagnostics.Health, partition.Health)
	}
	if partition.RecoveryHeadroomRecords == nil || *partition.RecoveryHeadroomRecords != -10 {
		t.Fatalf("headroom = %#v, want -10", partition.RecoveryHeadroomRecords)
	}
}

func TestCollectContinuousDiagnosticsKeepsColdLagUnknownAndCaughtUpHealthy(t *testing.T) {
	reader := &diagnosticsChangeStreamReader{ranges: []plugin.ChangeStreamPositionRange{
		{Partition: "0", Earliest: kafkaOffsetPosition("0", 0), Latest: kafkaOffsetPosition("0", 100)},
		{Partition: "1", Earliest: kafkaOffsetPosition("1", 0), Latest: kafkaOffsetPosition("1", 50)},
	}}
	diagnostics, _ := collectContinuousDiagnostics(
		context.Background(), reader, map[string]plugin.ChangeStreamPosition{
			"0": kafkaOffsetPosition("0", 90), "1": kafkaOffsetPosition("1", 50),
		}, nil, nil, time.Now(), 6*time.Hour, time.Hour, 5*time.Minute,
	)
	if diagnostics.Partitions["0"].Health != continuousHealthUnknown {
		t.Fatalf("cold lagging health = %q, want unknown", diagnostics.Partitions["0"].Health)
	}
	if diagnostics.Partitions["1"].Health != continuousHealthHealthy {
		t.Fatalf("caught up health = %q, want healthy", diagnostics.Partitions["1"].Health)
	}
	if diagnostics.Health != continuousHealthUnknown {
		t.Fatalf("overall health = %q, want unknown", diagnostics.Health)
	}
}

func TestCollectContinuousDiagnosticsMarksOnlyLaggingStaleCheckpointDegraded(t *testing.T) {
	sampledAt := time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC)
	reader := &diagnosticsChangeStreamReader{ranges: []plugin.ChangeStreamPositionRange{
		{Partition: "0", Earliest: kafkaOffsetPosition("0", 0), Latest: kafkaOffsetPosition("0", 100)},
		{Partition: "1", Earliest: kafkaOffsetPosition("1", 0), Latest: kafkaOffsetPosition("1", 50)},
	}}
	diagnostics, _ := collectContinuousDiagnostics(
		context.Background(), reader,
		map[string]plugin.ChangeStreamPosition{
			"0": kafkaOffsetPosition("0", 80), "1": kafkaOffsetPosition("1", 50),
		},
		map[string]time.Time{
			"0": sampledAt.Add(-6 * time.Minute), "1": sampledAt.Add(-24 * time.Hour),
		}, nil, sampledAt, 6*time.Hour, time.Hour, 5*time.Minute,
	)
	if diagnostics.CheckpointHealth != continuousHealthDegraded {
		t.Fatalf("checkpoint health = %q, want degraded", diagnostics.CheckpointHealth)
	}
	stale := diagnostics.Partitions["0"]
	if stale.CheckpointHealth != continuousHealthDegraded || stale.CheckpointAgeSeconds == nil || *stale.CheckpointAgeSeconds != 360 {
		t.Fatalf("stale checkpoint diagnostics = %#v", stale)
	}
	if caughtUp := diagnostics.Partitions["1"]; caughtUp.CheckpointHealth != continuousHealthHealthy || caughtUp.CheckpointAgeSeconds != nil {
		t.Fatalf("caught-up checkpoint diagnostics = %#v", caughtUp)
	}
}

type diagnosticsChangeStreamReader struct {
	fakeChangeStreamReader
	ranges []plugin.ChangeStreamPositionRange
	err    error
}

func (r *diagnosticsChangeStreamReader) PositionRanges(context.Context) ([]plugin.ChangeStreamPositionRange, error) {
	return r.ranges, r.err
}

// Data-plane translator fixtures use a static resolver. Admission and revocation
// against persisted approvals are exercised by the Transfer authorization tests.
func allowTestCDCTarget(ctx context.Context, _ *models.TransferTask, _ uint, operation func(context.Context, int64) error) error {
	return operation(ctx, 1)
}
func acceptTestCDCSource(context.Context, uint, uint, client.CDCSourceCheck) error { return nil }

func fixtureCDCTargetConnection(resolver planner.StaticEngineResolver) func(context.Context, repository.RuntimeLeaseClaim) (*client.CDCTargetConnection, error) {
	return func(_ context.Context, claim repository.RuntimeLeaseClaim) (*client.CDCTargetConnection, error) {
		spec, err := planner.ParseDatabaseCDCTaskSpec(claim.Task.Config)
		if err != nil {
			return nil, err
		}
		parent, err := spec.Target.ParentResourceLocator()
		if err != nil {
			return nil, err
		}
		engine := resolver[parent.EngineID]
		version := engine.EngineVersion
		if version == 0 {
			version = 1
		}
		return &client.CDCTargetConnection{
			EngineID: parent.EngineID, EngineType: engine.Type, EngineVersion: version,
			Namespace: parent.Path[0], Table: spec.Target.Name,
			ConnectionInfo: commonModels.ConnectionInfo(engine.ConnInfo),
		}, nil
	}
}

func checkIntegrationCDCSource(engines planner.StaticEngineResolver) func(context.Context, uint, uint, client.CDCSourceCheck) error {
	return func(_ context.Context, _ uint, engine uint, expected client.CDCSourceCheck) error {
		binding := engines[engine]
		database, fingerprint := plugin.CDCSourceIdentity(binding.Type, binding.ConnInfo, expected.Database)
		if binding.Type != expected.Provider || database != expected.Database || fingerprint != expected.Fingerprint {
			return fmt.Errorf("fixture capture source changed")
		}
		return nil
	}
}

func TestCDCSourceMismatchStopsBeforeResolvingTarget(t *testing.T) {
	claim := continuousRunnerClaim()
	claim.Task.TenantID = 7
	claim.Task.Config = postgresqlCDCRunnerConfig()
	changed := errors.New("source no longer matches")
	runner := DataSessionRunner{
		InfraKafkaConnection: plugin.ConnectionInfo{"bootstrap_servers": "infra"},
		Captures:             &fakeCaptureStore{resource: &models.CaptureResource{Status: models.CaptureStatusRunning, TopicCreated: true, ConnectorCreated: true, SourceType: models.CaptureSourcePostgreSQL, SourceEngineID: 12, SourceDatabase: "business", SourceConnectionFingerprint: "frozen", SourceIdentity: "addp://engine/12/path/public/orders?type=table"}},
		WithCDCTargetWrite:   allowTestCDCTarget, CheckCDCSource: func(_ context.Context, tenant, engine uint, expected client.CDCSourceCheck) error {
			if tenant != 7 || engine != 12 || expected.Database != "business" || expected.Fingerprint != "frozen" || expected.Provider != "postgresql" {
				t.Fatal("wrong capture identity")
			}
			return changed
		},
	}
	if _, err := runner.buildPlan(context.Background(), claim); !errors.Is(err, changed) {
		t.Fatalf("expected identity mismatch before target lookup, got %v", err)
	}
}

func TestCDCRequiresExactClaimedTargetBeforeOpeningProvider(t *testing.T) {
	claim := continuousRunnerClaim()
	claim.Task.TenantID = 7
	claim.Task.Config = postgresqlCDCRunnerConfig()
	claim.CDCClaimProof = uuid.NewString()
	for _, name := range []string{"denied", "unavailable", "changed", "wrong table", "wrong engine"} {
		t.Run(name, func(t *testing.T) {
			lookupCalled := false
			runner := DataSessionRunner{
				ProtectionGate:       allowSourceProtectionGate{},
				Resolver:             planner.StaticEngineResolver{20: {Type: "postgresql", ConnInfo: plugin.ConnectionInfo{"host": "not a CDC connection"}}},
				States:               &fakeContinuousStateStore{},
				Progress:             &fakeContinuousProgressStore{},
				InfraKafkaConnection: plugin.ConnectionInfo{"bootstrap_servers": "infra"},
				Captures: &fakeCaptureStore{resource: &models.CaptureResource{
					Status: models.CaptureStatusRunning, TopicCreated: true, ConnectorCreated: true,
					SourceType: models.CaptureSourcePostgreSQL, SourceEngineID: 12, SourceDatabase: "business",
					SourceIdentity: "addp://engine/12/path/public/orders?type=table",
				}},
				CheckCDCSource: acceptTestCDCSource,
				ReadCDCTargetConnection: func(_ context.Context, got repository.RuntimeLeaseClaim) (*client.CDCTargetConnection, error) {
					lookupCalled = true
					if got.Task.ID != claim.Task.ID || got.CDCClaimProof != claim.CDCClaimProof || got.Execution.ExecutionID != claim.Execution.ExecutionID {
						t.Fatal("target lookup did not carry the current claim")
					}
					if name == "unavailable" {
						return nil, &client.TenantAPIError{StatusCode: 503}
					}
					if name == "changed" {
						return nil, &client.TenantAPIError{StatusCode: 409}
					}
					if name == "denied" {
						return nil, errors.New("target approval denied")
					}
					read := fixtureCDCTargetConnection(planner.StaticEngineResolver{20: {Type: "postgresql", ConnInfo: plugin.ConnectionInfo{"host": "fixture"}}})
					result, err := read(t.Context(), got)
					if err != nil {
						t.Fatal(err)
					}
					if name == "wrong table" {
						result.Table += "_other"
					} else {
						result.EngineID++
					}
					return result, nil
				},
				WithCDCTargetWrite: func(context.Context, *models.TransferTask, uint, func(context.Context, int64) error) error {
					t.Fatal("unverified target reached the write gate")
					return nil
				},
				GetPlugin: func(string) (plugin.EnginePlugin, error) {
					t.Fatal("unverified target reached a provider")
					return nil, nil
				},
			}
			err := runner.Run(t.Context(), claim)
			if err == nil || !lookupCalled {
				t.Fatalf("expected rejection from target lookup, called=%v err=%v", lookupCalled, err)
			}
			store := &fakeLeaseStore{desiredState: models.TaskDesiredStateRunning, finished: make(chan finishCall, 1)}
			(&Supervisor{repo: store}).finishSession(claim, err)
			want := "cdc_target_changed"
			if name == "denied" {
				want = "cdc_target_unverified"
			}
			if name == "unavailable" {
				want = "cdc_target_connection_unavailable"
			}
			if got := <-store.finished; got.code != want {
				t.Fatalf("failure code = %q, want %q", got.code, want)
			}
		})
	}
}

func TestCDCBufferLossRequiresVerifiedPrefixLoss(t *testing.T) {
	plan := &planner.ContinuousPlan{CDC: &planner.DatabaseCDCSourcePlan{Generation: 3}}
	for _, err := range []error{context.DeadlineExceeded, errors.New("Kafka required position is no longer retained"),
		&kafka.PositionLostError{Partition: "0", Next: 7, Earliest: 7}, &kafka.PositionLostError{Partition: "0", Next: 9, Earliest: 7},
		&kafka.PositionLostError{Partition: "1", Next: 2, Earliest: 7}} {
		if classifySourceError(plan, err) != err {
			t.Fatalf("incorrect permanent refusal: %v", err)
		}
	}
	err := fmt.Errorf("open: %w", &kafka.PositionLostError{Partition: "0", Next: 2, Earliest: 7})
	if classifySourceError(&planner.ContinuousPlan{}, err) != err {
		t.Fatal("business stream classified as CDC")
	}
	var gap *bufferLossError
	if !errors.As(classifySourceError(plan, err), &gap) || gap.loss.Generation != 3 {
		t.Fatal("missing verified CDC gap")
	}
}

func TestCDCStartupFailureChecksCurrentBuffer(t *testing.T) {
	next := int64(14)
	denied := errors.New("target denied")
	for _, tc := range []struct {
		name             string
		failed           bool
		next             *int64
		earliest, latest int64
		probeErr         error
		wantLoss         bool
	}{
		{"capture failed", true, &next, 23, 29, nil, true},
		{"target denied", false, &next, 23, 29, nil, true},
		{"before first commit", true, nil, 1, 1, nil, true},
		{"first offset retained", false, nil, 0, 29, nil, false},
		{"exact boundary", false, &next, 14, 29, nil, false},
		{"capture failed but retained", true, &next, 0, 29, nil, false},
		{"broker unavailable", false, &next, 23, 29, errors.New("offline"), false},
		{"inverted range", false, &next, 23, 22, nil, false},
		{"ahead", false, &next, 0, 13, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claim := continuousRunnerClaim()
			claim.Task.TenantID = 7
			claim.Task.Config = postgresqlCDCRunnerConfig()
			runner := snapshotTestRunner(nil, nil, &fakeContinuousStateStore{}, &fakeContinuousProgressStore{}, nil)
			store := runner.Captures.(*fakeCaptureStore)
			store.committed = tc.next
			store.resource.BufferObservation = models.JSONMap{"status": "available", "recovery_state": "lost", "earliest_offset": "99"}
			if tc.failed {
				store.resource.Status = models.CaptureStatusFailed
			}
			runner.ReadCDCTargetConnection = func(context.Context, repository.RuntimeLeaseClaim) (*client.CDCTargetConnection, error) {
				if tc.failed {
					t.Fatal("failed capture resolved target")
				}
				return nil, denied
			}
			runner.GetPlugin = func(string) (plugin.EnginePlugin, error) {
				t.Fatal("opened provider on startup failure")
				return nil, nil
			}
			probes := 0
			runner.readBufferOffsets = func(ctx context.Context, info plugin.ConnectionInfo, topic string) (int64, int64, error) {
				probes++
				if _, ok := ctx.Deadline(); !ok || topic != store.resource.TopicName || info["bootstrap_servers"] != "infra" {
					t.Fatal("wrong probe scope")
				}
				return tc.earliest, tc.latest, tc.probeErr
			}
			err := runner.Run(t.Context(), claim)
			var gap *bufferLossError
			if probes != 1 || errors.As(err, &gap) != tc.wantLoss {
				t.Fatalf("probes=%d loss=%t", probes, gap != nil)
			}
			if tc.wantLoss {
				var required int64
				if tc.next != nil {
					required = *tc.next
				}
				if gap.loss != (models.CDCBufferLoss{Generation: 1, Partition: "0", NextOffset: required, EarliestOffset: tc.earliest}) {
					t.Fatal("wrong gap evidence")
				}
			} else if (!tc.failed && !errors.Is(err, denied)) || (tc.failed && (err == nil || !strings.Contains(err.Error(), "not running"))) {
				t.Fatal("lost startup failure")
			}
		})
	}
}

func TestCDCStartupFailureDoesNotProbeUnverifiedGeneration(t *testing.T) {
	for _, reason := range []string{"cancelled", "source", "topic", "connector", "lease", "position"} {
		t.Run(reason, func(t *testing.T) {
			claim := continuousRunnerClaim()
			claim.Task.TenantID = 7
			claim.Task.Config = postgresqlCDCRunnerConfig()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			runner := snapshotTestRunner(nil, nil, &fakeContinuousStateStore{}, &fakeContinuousProgressStore{}, nil)
			store := runner.Captures.(*fakeCaptureStore)
			store.resource.Status = models.CaptureStatusFailed
			switch reason {
			case "cancelled":
				cancel()
			case "source":
				store.resource.SourceEngineID++
			case "topic":
				store.resource.TopicCreated = false
			case "connector":
				store.resource.ConnectorCreated = false
			case "lease":
				store.positionErr = repository.ErrRuntimeLeaseLost
			case "position":
				store.positionErr = errors.New("unreadable checkpoint")
			}
			runner.readBufferOffsets = func(context.Context, plugin.ConnectionInfo, string) (int64, int64, error) {
				t.Fatal("unexpected Kafka probe")
				return 0, 0, nil
			}
			var gap *bufferLossError
			if err := runner.Run(ctx, claim); err == nil || errors.As(err, &gap) {
				t.Fatal("unverified generation classified as lost")
			}
		})
	}
}

func TestSyncStatePositionDatabasePrecision(t *testing.T) {
	for _, next := range []int64{0, 1<<53 + 1, math.MaxInt64} {
		position := positionJSON(kafkaOffsetPosition("0", next))
		value, err := position.Value()
		if err != nil {
			t.Fatal(err)
		}
		state := models.SyncState{Partition: "0"}
		if err := state.Position.Scan(value); err != nil {
			t.Fatal(err)
		}
		got, present, err := syncStatePosition(&state)
		if err != nil || !present || got.Values["next_offset"] != strconv.FormatInt(next, 10) {
			t.Fatalf("next_offset %d after storage = %v, present=%v: %v", next, got.Values, present, err)
		}
	}
	for _, raw := range []string{`"9223372036854775808"`, `"-1"`, `"1.5"`, `9007199254740993`, `null`} {
		state := models.SyncState{Partition: "0"}
		position := kafkaOffsetPosition("0", 1)
		payload := fmt.Sprintf(`{"type":%q,"version":%q,"partition":"0","values":{"next_offset":%s}}`, position.Type, position.Version, raw)
		if err := state.Position.Scan([]byte(payload)); err != nil {
			t.Fatal(err)
		}
		if _, present, err := syncStatePosition(&state); err == nil || present {
			t.Fatalf("accepted invalid next_offset %s", raw)
		}
	}
}
