package continuous

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/kafka"
	"github.com/addp/common/engine/plugins/postgresql"
	"github.com/addp/common/execution"
	"github.com/addp/common/schema"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/planner"
	"github.com/addp/transfer/internal/repository"
	"github.com/addp/transfer/internal/service"
	"github.com/addp/transfer/internal/testpg"
	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	postgresdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func replayCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationCDCCommitReplay(t *testing.T) {
	if os.Getenv("ADDP_CDC_COMMIT_REPLAY") != "1" {
		t.Skip("requires the disposable CDC replay gate")
	}
	for _, prefix := range []string{"ADDP_TEST_POSTGRES", "ADDP_TEST_BUSINESS_POSTGRES", "ADDP_TEST_BUSINESS_MYSQL"} {
		if os.Getenv(prefix+"_HOST") != "127.0.0.1" || os.Getenv(prefix+"_PORT") == "" {
			t.Fatal("expected disposable loopback mappings")
		}
	}
	host, _, err := net.SplitHostPort(os.Getenv("ADDP_TEST_KAFKA_BOOTSTRAP_SERVERS"))
	if err != nil || host != "127.0.0.1" ||
		os.Getenv("ADDP_TEST_POSTGRES_DATABASE") != "addp_python_disposable" || os.Getenv("ADDP_TEST_BUSINESS_POSTGRES_DATABASE") != "addp_python_disposable" {
		t.Fatal("expected an isolated broker and disposable databases")
	}
	if os.Getenv("ADDP_TEST_POSTGRES_PORT") == os.Getenv("ADDP_TEST_BUSINESS_POSTGRES_PORT") {
		t.Fatal("Infra and target must be distinct")
	}
	dsn, err := (&postgresql.PostgreSQLPlugin{}).BuildDSN(testpg.ConnInfoFromEnv(t))
	replayCheck(t, err)
	db, err := gorm.Open(postgresdriver.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	replayCheck(t, err)
	pool, err := db.DB()
	replayCheck(t, err)
	defer pool.Close()
	replayCheck(t, schema.InitializeCommon(db))
	replayCheck(t, repository.PrepareDatabase(db))
	// Replay a pre-upgrade task in the isolated platform DB. Existing tasks
	// have no gap evidence until the worker proves loss for that generation.
	legacy := models.TransferTask{TenantID: 7, Name: "before-upgrade", TaskType: execution.TaskTypeSync, Config: models.JSONMap{}, Status: models.TaskStatusIdle, DesiredState: models.TaskDesiredStateStopped}
	replayCheck(t, db.Create(&legacy).Error)
	replayCheck(t, db.Exec("ALTER TABLE transfer.transfer_tasks DROP COLUMN cdc_buffer_loss").Error)
	replayCheck(t, db.Exec("UPDATE transfer.startup_schema_revision SET version=18 WHERE singleton").Error)
	// A deployment starts a fresh installer process. Discard prepared
	// statements from the synthetic downgrade, which changed SELECT *.
	pool.SetMaxIdleConns(0)
	pool.SetMaxIdleConns(2)
	replayCheck(t, repository.PrepareDatabase(db))
	var upgraded models.TransferTask
	replayCheck(t, db.First(&upgraded, legacy.ID).Error)
	replayCheck(t, schema.Require(db, "transfer", repository.SchemaVersion))
	if upgraded.Name != legacy.Name || upgraded.CDCBufferLoss != nil || !db.Migrator().HasColumn(&models.TransferTask{}, "CDCBufferLoss") {
		t.Fatal("legacy task or buffer evidence column not preserved")
	}
	t.Logf("upgraded Transfer schema 18 -> %d, existing task has no loss", repository.SchemaVersion)
	for _, kind := range []string{"postgresql", "mysql"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			var root *sql.DB
			var info plugin.ConnectionInfo
			if kind == "mysql" {
				info = mysqlCDCConnInfo("root", os.Getenv("PYTHON_GATE_MYSQL_ROOT_PASSWORD"), "mysql")
				root = openMySQLIntegrationDB(t, info)
				defer root.Close()
			}
			for _, stage := range []string{"lost_reply", "before_first_write", "while_running", "failed_capture"} {
				t.Run(stage, func(t *testing.T) {
					target := openCDCDataE2ETarget(t, ctx, kind, fmt.Sprintf("cdc_replay_%d", time.Now().UnixNano()), "orders_cdc", info, root)
					defer target.Close()
					if stage == "lost_reply" {
						runCDCCommitReplay(t, ctx, db, target)
						return
					}
					runCDCRetentionGap(t, ctx, db, target, stage)
				})
			}
		})
	}
}

// The capture owner and approval are real Transfer rows. No source database or
// Connect is required: publish the Debezium records directly to the owned topic.
func startReplayTask(t *testing.T, ctx context.Context, db *gorm.DB, target *cdcDataE2ETarget, resolver planner.StaticEngineResolver) *models.CaptureResource {
	t.Helper()
	config := postgresqlCDCRunnerConfig()
	config["target"].(map[string]interface{})["parent_locator"] = target.ParentLocator()
	task := models.TransferTask{
		TenantID: 7, Name: "replay-" + target.Namespace, TaskType: execution.TaskTypeSync, Config: config,
		AutoScanMetadata: true, BatchSize: 2, Status: models.TaskStatusIdle, DesiredState: models.TaskDesiredStateStopped,
	}
	replayCheck(t, db.Create(&task).Error)
	digest, err := task.DefinitionAuthorizationHash()
	replayCheck(t, err)
	binding := models.CDCTargetBinding{
		TenantID: task.TenantID, TaskID: task.ID, ApplyIdentity: task.ApplyIdentity, DefinitionHash: digest,
		EngineID: target.EngineID, EngineVersion: 1, ParentLocator: target.ParentLocator(), TableName: target.Table,
	}
	replayCheck(t, db.Create(&models.CDCTargetApproval{
		CDCTargetBinding: binding, Revision: 1, ApproverID: 2, ApprovedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
	}).Error)
	replayCheck(t, target.prepareTarget(db, resolver)(ctx, &task, 1, true))
	ctx = repository.WithCDCStartAdmission(ctx, repository.CDCStartAdmission{Target: binding, StarterID: 1, CanExecute: true})
	ctx = repository.WithCDCSourceAdmission(ctx, repository.CDCSourceAdmission{
		Connection: &client.CDCCaptureSourceConnection{
			EngineID: 12, Provider: "postgresql",
			Subject: client.CDCCaptureSubject{PrincipalID: 1, MembershipID: 19, DefinitionHash: digest},
		},
	})
	captures := repository.NewCaptureRepository(db)
	database, fp := plugin.CDCSourceIdentity("postgresql", resolver[12].ConnInfo, "")
	resource, err := captures.BeginGeneration(ctx, repository.CaptureIdentity{
		TaskID: task.ID, TenantID: task.TenantID, ApplyIdentity: task.ApplyIdentity, DefinitionHash: digest,
		SourceEngineID: 12, SourceType: models.CaptureSourcePostgreSQL, SourceIdentity: "addp://engine/12/path/public/orders?type=table",
		SourceDatabase: database, SourceConnectionFingerprint: fp, SourceSchema: "public", SourceTable: "orders",
	})
	replayCheck(t, err)
	replayCheck(t, captures.Update(ctx, resource.ID, resource.ResourceVersion, map[string]interface{}{
		"status": models.CaptureStatusRunning, "topic_created": true, "connector_created": true,
	}))
	exec := continuousIntegrationExecution(task, uuid.NewString())
	exec.ExecutionBoundary = execution.ExecutionBoundaryContinuous
	principal, membership, version := int64(1), int64(19), int64(1)
	exec.ActorPrincipalID, exec.ActorTenantMembershipID, exec.IssuedAuthorizationVersion = &principal, &membership, &version
	_, err = repository.NewTaskRepository(db).StartContinuousExecution(ctx, task.ID, task.TenantID, &exec)
	replayCheck(t, err)
	return resource
}

func seedReplayTopic(t *testing.T, ctx context.Context, info plugin.ConnectionInfo, r *models.CaptureResource) {
	t.Helper()
	producer, err := newContinuousIntegrationProducer(info)
	replayCheck(t, err)
	defer producer.Close()
	created, err := kadm.NewClient(producer).CreateTopics(ctx, 1, 1, nil, r.TopicName)
	replayCheck(t, err)
	replayCheck(t, created.Error())
	record := func(key, value string) *kgo.Record {
		return &kgo.Record{Topic: r.TopicName, Partition: 0, Key: []byte(key), Value: []byte(value)}
	}
	notification := func(kind string) *kgo.Record {
		return record("n", fmt.Sprintf(`{"id":"n","type":"%s","aggregate_type":"Initial Snapshot","additional_data":{"connector_name":"%s"},"timestamp":1}`, kind, r.ConnectorName))
	}
	row := func(op string, id int) *kgo.Record {
		v := fmt.Sprintf(`{"id":%d}`, id)
		return record(v, debeziumEnvelope(op, "null", v, "business", "public", "orders"))
	}
	produceContinuousRecords(t, ctx, producer, notification("STARTED"), row("r", 1), notification("COMPLETED"), row("c", 2))
}

var errLostCommitReply = errors.New("target committed but reply lost")

type lostReplyTarget struct {
	plugin.PartitionedTableChangeApplyProvider
	target *cdcDataE2ETarget
}

func (p lostReplyTarget) PreparePartitionedTableChangeApply(ctx context.Context, conn plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.PartitionedTableChangeApplyOptions) error {
	if err := p.PartitionedTableChangeApplyProvider.PreparePartitionedTableChangeApply(ctx, conn, path, opts); err != nil {
		return err
	}
	// A duplicate upsert would leave the same final row. Observe every INSERT
	// attempt that commits, including the insert arm of a conflicting upsert.
	ns := p.target.Namespace
	statements := []string{"CREATE TABLE " + ns + ".attempts (id bigint NOT NULL)"}
	if p.target.Type == "mysql" {
		statements = append(statements, "CREATE TRIGGER count_insert BEFORE INSERT ON orders_cdc FOR EACH ROW INSERT INTO attempts VALUES (NEW.id)")
	} else {
		statements = append(statements, "CREATE FUNCTION "+ns+".count_insert() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN INSERT INTO "+ns+".attempts VALUES (NEW.id); RETURN NEW; END$$",
			"CREATE TRIGGER count_insert BEFORE INSERT ON "+ns+".orders_cdc FOR EACH ROW EXECUTE FUNCTION "+ns+".count_insert()")
	}
	for _, q := range statements {
		if _, err := p.target.DB.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func (p lostReplyTarget) ApplyPartitionedTableChanges(ctx context.Context, conn plugin.ConnectionInfo, path plugin.EngineCatalogPath, batch *plugin.PartitionedTableChangeBatch, opts plugin.PartitionedTableChangeApplyOptions) (*plugin.PartitionedTableChangeApplyResult, error) {
	result, err := p.PartitionedTableChangeApplyProvider.ApplyPartitionedTableChanges(ctx, conn, path, batch, opts)
	if err != nil {
		return nil, err
	}
	end, err := kafkaNextOffset(result.Position)
	if err != nil || end != 3 || result.AppliedRecords != 1 {
		return nil, fmt.Errorf("unexpected first target commit: %+v", result)
	}
	return nil, errLostCommitReply
}

// Poll one record at a time on takeover without changing the task definition.
type replayKafka struct {
	kafka.KafkaPlugin
	reader plugin.ChangeStreamReader
}
type replayReader struct{ plugin.ChangeStreamReader }

func (p *replayKafka) OpenChangeStream(ctx context.Context, conn plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.ChangeStreamReadOptions) (plugin.ChangeStreamReader, error) {
	reader, err := p.KafkaPlugin.OpenChangeStream(ctx, conn, path, opts)
	if err != nil {
		return nil, err
	}
	p.reader = reader
	return replayReader{reader}, nil
}

func (r replayReader) Poll(ctx context.Context, maxRecords int) (*plugin.ChangeRecordBatch, error) {
	return r.ChangeStreamReader.Poll(ctx, min(1, maxRecords))
}

type replayProgress struct {
	*repository.RuntimeLeaseRepository
	afterCommit func(repository.ContinuousProgress)
}

func (p replayProgress) RecordProgress(ctx context.Context, claim repository.RuntimeLeaseClaim, progress repository.ContinuousProgress) error {
	if err := p.RuntimeLeaseRepository.RecordProgress(ctx, claim, progress); err != nil {
		return err
	}
	p.afterCommit(progress)
	return nil
}

func newReplayRunner(t *testing.T, ctx context.Context, db *gorm.DB, target *cdcDataE2ETarget) (*DataSessionRunner, *models.CaptureResource, *repository.RuntimeLeaseClaim) {
	t.Helper()
	resolver := planner.StaticEngineResolver{
		12:              {Type: "postgresql", EngineID: 12, ConnInfo: plugin.ConnectionInfo{"host": "fixture", "database": "business"}},
		target.EngineID: {Type: target.Type, EngineID: target.EngineID, EngineVersion: 1, ConnInfo: target.ConnInfo, Capabilities: ptrEngineCapabilities(target.Plugin.Capabilities())},
	}
	r := startReplayTask(t, ctx, db, target, resolver)
	tasks := repository.NewTaskRepository(db)
	t.Cleanup(func() {
		replayCheck(t, tasks.SetContinuousDesiredState(context.Background(), r.TaskID, r.TenantID, models.TaskDesiredStateStopped, "fixture cleanup"))
	})
	kafkaInfo := plugin.ConnectionInfo{"bootstrap_servers": os.Getenv("ADDP_TEST_KAFKA_BOOTSTRAP_SERVERS"), "security_protocol": "plaintext"}
	seedReplayTopic(t, ctx, kafkaInfo, r)
	leases := repository.NewRuntimeLeaseRepository(db, repository.ContinuousRecoveryPolicy{
		InitialBackoff: time.Second, MaxBackoff: 4 * time.Second, MaxFailures: 3,
		CircuitOpenTime: 10 * time.Second, StabilityWindow: 30 * time.Second,
	})
	first, err := leases.ClaimNext(ctx, "worker-a", 30*time.Second)
	replayCheck(t, err)
	if first == nil || first.Task.ID != r.TaskID {
		t.Fatal("first worker did not claim the original task")
	}
	states := repository.NewSyncStateRepository(db)
	claimReader := service.NewTaskService(db, nil, nil)
	runner := &DataSessionRunner{
		ProtectionGate: allowSourceProtectionGate{}, Resolver: resolver, States: states, Progress: leases,
		WithCDCTargetWrite: tasks.WithCDCTargetWrite,
		ReadCDCTargetConnection: func(ctx context.Context, claim repository.RuntimeLeaseClaim) (*client.CDCTargetConnection, error) {
			_, err := claimReader.ReadClaimedCDCTarget(ctx, claim.Task.TenantID, claim.Task.ID, client.CDCApplyClaim{ExecutionID: claim.Execution.ExecutionID, ClaimProof: claim.CDCClaimProof})
			if err != nil {
				return nil, err
			}
			return fixtureCDCTargetConnection(resolver)(ctx, claim)
		},
		CheckCDCSource: checkIntegrationCDCSource(resolver), Captures: repository.NewCaptureRepository(db),
		InfraKafkaConnection: kafkaInfo, PollTimeout: time.Second,
	}
	return runner, r, first
}

func runCDCCommitReplay(t *testing.T, ctx context.Context, db *gorm.DB, target *cdcDataE2ETarget) {
	runner, r, first := newReplayRunner(t, ctx, db, target)
	states := runner.States.(*repository.SyncStateRepository)
	leases := runner.Progress.(*repository.RuntimeLeaseRepository)
	// The STARTED notification is already committed. A processes [1,3) as one batch.
	state, err := states.ClaimContinuousPartition(ctx, r.TaskID, r.SourceIdentity, "0",
		plugin.ChangeStreamPositionTypeKafkaOffset, plugin.ChangeStreamPositionVersionV1,
		first.Lease.OwnerInstanceID, first.Lease.FencingToken)
	replayCheck(t, err)
	commitAsFirst := func(version uint64, next int64) error {
		return states.CommitContinuousPosition(ctx, state.ID, r.TaskID, version,
			first.Lease.FencingToken, first.Lease.OwnerInstanceID,
			positionJSON(kafkaOffsetPosition("0", next)), first.Execution.ExecutionID)
	}
	replayCheck(t, commitAsFirst(state.StateVersion, 1))

	var scans atomic.Int32
	var scanParent atomic.Value
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		scans.Add(1)
		var body struct {
			Parent  string   `json:"parent_execution_id"`
			Targets []string `json:"targets"`
		}
		want := fmt.Sprintf("addp://engine/%d/path/%s/orders_cdc?type=table", target.EngineID, target.Namespace)
		if json.NewDecoder(req.Body).Decode(&body) != nil || !slices.Equal(body.Targets, []string{want}) || req.Method != http.MethodPost || req.URL.Path != "/api/v1/meta/scan/run/manual" {
			t.Error("unexpected scan request or target")
		}
		scanParent.Store(body.Parent)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"execution_id":"meta-run-1","status":"pending"}`))
	}))
	defer meta.Close()
	runner.MetadataScanner = &TargetMetadataScanner{
		Store: leases, ClaimTTL: 2 * time.Minute,
		Client: client.NewMetaClient(meta.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "test-token", nil })),
	}
	runner.GetPlugin = func(kind string) (plugin.EnginePlugin, error) {
		if kind == "kafka" {
			return &kafka.KafkaPlugin{}, nil
		}
		return lostReplyTarget{target.Plugin.(plugin.PartitionedTableChangeApplyProvider), target}, nil
	}

	assertDurable := func(owner *repository.RuntimeLeaseClaim, next, ledger int64, complete bool, ids ...int64) {
		t.Helper()
		persisted, err := states.GetByID(ctx, state.ID)
		replayCheck(t, err)
		if persisted.UpdatedExecutionID != owner.Execution.ExecutionID || persisted.FencingToken != owner.Lease.FencingToken {
			t.Fatal("checkpoint writer does not match the active execution and lease")
		}
		pos, ok, err := syncStatePosition(persisted)
		replayCheck(t, err)
		offset, err := kafkaNextOffset(pos)
		replayCheck(t, err)
		actual := target.LedgerOffset(t, ctx, first.Task.ApplyIdentity)
		if !ok || offset != next || actual != ledger || (pos.Values[databaseCDCInitialSnapshotCommittedKey] == "true") != complete {
			t.Fatalf("platform=%v target=%d, want %d/%d completed=%v", pos, actual, next, ledger, complete)
		}
		for _, table := range []string{target.Table, "attempts"} {
			rows, err := target.DB.QueryContext(ctx, "SELECT id FROM "+target.Namespace+"."+table+" ORDER BY id")
			replayCheck(t, err)
			defer rows.Close()
			var got []int64
			for rows.Next() {
				var id int64
				replayCheck(t, rows.Scan(&id))
				got = append(got, id)
			}
			replayCheck(t, rows.Err())
			if !slices.Equal(got, ids) {
				t.Fatalf("%s ids=%v want %v", table, got, ids)
			}
		}
		t.Logf("task=%d generation=%d platform=%d target=%d completed=%t rows=insert_attempts=%v scans=%d", r.TaskID, r.Generation, offset, actual, complete, ids, scans.Load())
	}

	if err := runner.Run(ctx, *first); !errors.Is(err, errLostCommitReply) {
		t.Fatalf("expected lost reply, got %v", err)
	}
	assertDurable(first, 1, 3, false, 1)
	if scans.Load() != 0 {
		t.Fatal("metadata scan ran before recovery")
	}
	// Simulate the lost process by expiring its lease, then exercise the real recovery path.
	replayCheck(t, db.Model(&models.RuntimeLease{}).Where("task_id = ?", r.TaskID).Updates(map[string]interface{}{
		"lease_until":  gorm.Expr("clock_timestamp() - interval '1 second'"),
		"heartbeat_at": gorm.Expr("clock_timestamp() - interval '1 second'"),
	}).Error)
	pending, err := leases.ClaimNext(ctx, "worker-b", 30*time.Second)
	replayCheck(t, err)
	if pending != nil {
		t.Fatal("lease recovery skipped backoff")
	}
	testpg.MakeContinuousRecoveryEligible(t, db, r.TaskID, r.TenantID)
	second, err := leases.ClaimNext(ctx, "worker-b", 30*time.Second)
	replayCheck(t, err)
	if second == nil || second.Task.ID != r.TaskID || second.Task.ApplyIdentity != first.Task.ApplyIdentity ||
		second.Execution.ExecutionID == first.Execution.ExecutionID ||
		second.Lease.FencingToken <= first.Lease.FencingToken || second.Lease.OwnerInstanceID != "worker-b" {
		t.Fatal("missing distinct recovery execution and lease")
	}
	if _, err := runner.ReadCDCTargetConnection(ctx, *first); !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("expected explicit rejection of the old claim, got %v", err)
	}
	t.Logf("takeover task=%d generation=%d fence=%d->%d execution_changed=true old_claim=forbidden", r.TaskID, r.Generation, first.Lease.FencingToken, second.Lease.FencingToken)

	runner.GetPlugin = func(kind string) (plugin.EnginePlugin, error) {
		if kind == "kafka" {
			return &replayKafka{}, nil
		}
		return target.Plugin, nil
	}
	recovery, cancel := context.WithCancel(ctx)
	defer cancel()
	var commits int
	runner.Progress = replayProgress{leases, func(p repository.ContinuousProgress) {
		commits++
		var wantWrites int64
		var wantScans int32
		switch commits {
		case 1:
			assertDurable(second, 2, 3, false, 1)
		case 2:
			assertDurable(second, 3, 3, true, 1)
		case 3:
			assertDurable(second, 4, 4, true, 1, 2)
			wantWrites, wantScans = 1, 1
			cancel()
		default:
			t.Fatal("unexpected extra commit")
		}
		if p.RecordsRead != int64(commits) || p.RecordsWritten != wantWrites || scans.Load() != wantScans {
			t.Fatalf("commit %d read=%d written=%d scans=%d", commits, p.RecordsRead, p.RecordsWritten, scans.Load())
		}
	}}
	if err := runner.Run(recovery, *second); !errors.Is(err, context.Canceled) || commits != 3 {
		t.Fatalf("recovery commits=%d err=%v", commits, err)
	}
	current, err := states.GetByID(ctx, state.ID)
	replayCheck(t, err)
	if err := commitAsFirst(current.StateVersion, 3); !errors.Is(err, repository.ErrSyncStateFenced) {
		t.Fatalf("stale worker commit: %v", err)
	}
	assertDurable(second, 4, 4, true, 1, 2)
	t.Log("old checkpoint commit fenced, position retained")
	latest, err := runner.Captures.GetLatest(ctx, r.TaskID, r.TenantID)
	replayCheck(t, err)
	if latest.ID != r.ID || latest.Generation != r.Generation || latest.TopicName != r.TopicName {
		t.Fatal("unexpected capture replacement")
	}
	if scanParent.Load() != second.Execution.ExecutionID {
		t.Fatal("scan does not belong to the new execution")
	}
	var task models.TransferTask
	replayCheck(t, db.First(&task, r.TaskID).Error)
	if task.InitialMetadataScanStatus != models.InitialMetadataScanSuccess || task.InitialMetadataScanAttempt != 1 ||
		task.InitialMetadataScanExecutionID != "meta-run-1" || scans.Load() != 1 {
		t.Fatalf("initial metadata scan status=%s attempts=%d requests=%d", task.InitialMetadataScanStatus, task.InitialMetadataScanAttempt, scans.Load())
	}
}

// Remove a required prefix but leave a valid insert behind. A reader that resets
// to the low watermark would apply it and advance both durable positions.
func runCDCRetentionGap(t *testing.T, ctx context.Context, db *gorm.DB, target *cdcDataE2ETarget, stage string) {
	runner, resource, claim := newReplayRunner(t, ctx, db, target)
	producer, err := newContinuousIntegrationProducer(runner.InfraKafkaConnection)
	replayCheck(t, err)
	defer producer.Close()
	admin := kadm.NewClient(producer)
	topic := resource.TopicName
	trim := func(to int64) {
		t.Helper()
		result, err := admin.DeleteRecords(ctx, kadm.OffsetsList{{Topic: topic, Partition: 0, At: to}}.Offsets())
		replayCheck(t, err)
		replayCheck(t, result.Error())
		starts, err := admin.ListStartOffsets(ctx, topic)
		replayCheck(t, err)
		if start, ok := starts.Lookup(topic, 0); !ok || start.Err != nil || start.Offset != to {
			t.Fatalf("trim to %d: start=%+v", to, start)
		}
		t.Logf("generation=%d partition=0 earliest=%d", resource.Generation, to)
	}
	source := &replayKafka{}
	runner.GetPlugin = func(kind string) (plugin.EnginePlugin, error) {
		if kind == "kafka" {
			return source, nil
		}
		return target.Plugin, nil
	}
	scanner := &fakePreparedTargetMetadataScanner{}
	runner.MetadataScanner = scanner
	var commits int
	runCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	runner.Progress = replayProgress{runner.Progress.(*repository.RuntimeLeaseRepository), func(p repository.ContinuousProgress) {
		commits++
		if stage == "before_first_write" || commits > 4 {
			cancel()
			return
		}
		if commits != 4 {
			return
		}
		// Prevent prefetch of the two new records while the broker advances
		// the low watermark past the next offset of this live session.
		partitions := []string{"0"}
		replayCheck(t, source.reader.Pause(ctx, partitions))
		for _, id := range []string{"3", "4"} {
			value := `{"id":` + id + `}`
			produceContinuousRecords(t, ctx, producer, &kgo.Record{Topic: topic, Partition: 0, Key: []byte(value), Value: []byte(debeziumEnvelope("c", "null", value, "business", "public", "orders"))})
		}
		trim(5)
		paused, err := source.reader.Poll(ctx, 1)
		replayCheck(t, err)
		if len(paused.Records) != 0 {
			t.Fatal("reader returned records while paused")
		}
		replayCheck(t, source.reader.Resume(ctx, partitions))
	}}
	verify := func() {
		t.Helper()
		states, err := runner.States.List(ctx, resource.TaskID, resource.SourceIdentity)
		replayCheck(t, err)
		ledger, ledgerErr := target.ledgerOffset(ctx, claim.Task.ApplyIdentity)
		if stage == "before_first_write" {
			var tables int
			query := "SELECT count(*) FROM information_schema.tables WHERE table_schema=? AND table_name=?"
			if target.Type == "postgresql" {
				query = "SELECT count(*) FROM information_schema.tables WHERE table_schema=$1 AND table_name=$2"
			}
			replayCheck(t, target.DB.QueryRowContext(ctx, query, target.Namespace, target.Table).Scan(&tables))
			t.Logf("commits=%d platform_states=%d ledger_absent=%t tables=%d scans=%d", commits, len(states), errors.Is(ledgerErr, sql.ErrNoRows), tables, scanner.calls)
			if commits != 0 || len(states) != 0 || !errors.Is(ledgerErr, sql.ErrNoRows) || tables != 0 || scanner.calls != 0 {
				t.Fatalf("advanced without initial prefix: ledger err=%v", ledgerErr)
			}
			return
		}
		replayCheck(t, ledgerErr)
		var count, total int
		replayCheck(t, target.DB.QueryRowContext(ctx, "SELECT count(*),sum(id) FROM "+target.Namespace+"."+target.Table).Scan(&count, &total))
		if commits != 4 || len(states) != 1 || ledger != 4 || count != 2 || total != 3 || scanner.calls != 1 {
			t.Fatalf("commits=%d platform_states=%d ledger=%d rows=%d total=%d scans=%d", commits, len(states), ledger, count, total, scanner.calls)
		}
		pos, ok, err := syncStatePosition(&states[0])
		replayCheck(t, err)
		t.Logf("commits=%d platform=%s ledger=%d rows=%d scans=%d", commits, pos.Values["next_offset"], ledger, count, scanner.calls)
		if !ok || pos.Values["next_offset"] != "4" || pos.Values[databaseCDCInitialSnapshotCommittedKey] != "true" {
			t.Fatalf("platform position=%v", pos)
		}
	}
	var liveErr error
	if stage == "before_first_write" {
		trim(2)
	} else {
		err := runner.Run(runCtx, *claim)
		liveErr = err
		t.Logf("live poll: %v", err)
		verify()
		if !errors.Is(err, kerr.OffsetOutOfRange) {
			t.Fatalf("expected Kafka fetch out of range, got %v", err)
		}
	}
	err = runner.Run(runCtx, *claim)
	t.Logf("open: %v", err)
	verify()
	if err == nil || !strings.Contains(err.Error(), "no longer retained") {
		t.Fatalf("missing retained-range refusal: %v", err)
	}
	want := models.CDCBufferLoss{Generation: resource.Generation, Partition: "0", NextOffset: 0, EarliestOffset: 2}
	if liveErr != nil {
		want.NextOffset, want.EarliestOffset = 4, 5
	}
	var gap *bufferLossError
	if !errors.As(err, &gap) || gap.loss != want {
		t.Fatalf("missing open evidence: %v", err)
	}
	if liveErr != nil {
		err = liveErr
		if !errors.As(err, &gap) || gap.loss != want {
			t.Fatalf("missing live evidence: %v", err)
		}
	}
	leases := runner.Progress.(replayProgress).RuntimeLeaseRepository
	wrong := want
	wrong.Generation++
	if !errors.Is(leases.FinishBufferLoss(ctx, *claim, wrong), repository.ErrRuntimeLeaseLost) {
		t.Fatal("stale generation accepted")
	}
	wrong = want
	if wrong.NextOffset == 0 {
		wrong.NextOffset++
	} else {
		wrong.NextOffset--
	}
	if !errors.Is(leases.FinishBufferLoss(ctx, *claim, wrong), repository.ErrRuntimeLeaseLost) {
		t.Fatal("wrong position accepted")
	}
	stale := *claim
	stale.Lease.FencingToken++
	if !errors.Is(leases.FinishBufferLoss(ctx, stale, want), repository.ErrRuntimeLeaseLost) {
		t.Fatal("stale claim accepted")
	}
	expectedStatus := models.CaptureStatusRunning
	if stage == "failed_capture" {
		// The same real Kafka prefix loss must win even if startup never opens a reader.
		runner.ReadCDCTargetConnection = func(context.Context, repository.RuntimeLeaseClaim) (*client.CDCTargetConnection, error) {
			return nil, errors.New("fixture target denied")
		}
		if err = runner.Run(ctx, *claim); !errors.As(err, &gap) || gap.loss != want {
			t.Fatalf("missing gap after target denial: %v", err)
		}
		expectedStatus = models.CaptureStatusFailed
		replayCheck(t, db.Model(&models.CaptureResource{}).Where("id = ?", resource.ID).Update("status", expectedStatus).Error)
		if err = runner.Run(ctx, *claim); !errors.As(err, &gap) || gap.loss != want {
			t.Fatalf("missing gap after capture failure: %v", err)
		}
		verify()
	}
	supervisor := &Supervisor{repo: leases, logger: slog.Default()}
	supervisor.finishSession(*claim, err)
	var task models.TransferTask
	replayCheck(t, db.First(&task, resource.TaskID).Error)
	if task.Status != models.TaskStatusBlocked || task.CDCBufferLoss == nil || *task.CDCBufferLoss != want {
		t.Fatalf("status=%s loss=%+v", task.Status, task.CDCBufferLoss)
	}
	var item execution.TaskExecution
	replayCheck(t, db.Where("execution_id=?", claim.Execution.ExecutionID).First(&item).Error)
	if item.Status != execution.ExecutionStatusFailed || item.Metadata["stop_reason"] != "buffer_position_lost" {
		t.Fatalf("execution=%s reason=%v", item.Status, item.Metadata["stop_reason"])
	}
	var lease models.RuntimeLease
	replayCheck(t, db.Where("task_id=?", task.ID).First(&lease).Error)
	if lease.OwnerInstanceID != "" || lease.FencingToken != claim.Lease.FencingToken {
		t.Fatal("gap did not release original lease")
	}
	latest, err := runner.Captures.GetLatest(ctx, resource.TaskID, resource.TenantID)
	replayCheck(t, err)
	if latest.Status != expectedStatus || latest.Generation != resource.Generation || latest.TopicName != resource.TopicName {
		t.Fatal("target gap altered capture")
	}
	var pending int64
	replayCheck(t, db.Model(&execution.TaskExecution{}).Where("source_task_id = ? AND status = ?", fmt.Sprint(task.ID), execution.ExecutionStatusPending).Count(&pending).Error)
	reclaimed, err := leases.ClaimNext(ctx, "worker-b", 30*time.Second)
	replayCheck(t, err)
	if pending != 0 || reclaimed != nil {
		t.Fatal("blocked task queued for recovery")
	}
	tasks := repository.NewTaskRepository(db)
	if _, err = tasks.StartContinuousExecution(ctx, task.ID, task.TenantID, &execution.TaskExecution{}); !errors.Is(err, repository.ErrCDCBufferPositionLost) {
		t.Fatalf("restart: %v", err)
	}
	verify()
	t.Logf("blocked generation=%d next=%d earliest=%d lease=released pending=0 reclaim=false restart=refused capture=unchanged", want.Generation, want.NextOffset, want.EarliestOffset)
	replayCheck(t, tasks.SetContinuousDesiredState(ctx, task.ID, task.TenantID, models.TaskDesiredStateStopped, "stopped"))
	var stopped models.TransferTask
	replayCheck(t, db.First(&stopped, task.ID).Error)
	if stopped.Status != models.TaskStatusBlocked || stopped.CDCBufferLoss == nil {
		t.Fatal("stop request cleared the block before capture cleanup")
	}
	replayCheck(t, tasks.FinalizeContinuousStop(ctx, task.ID, task.TenantID, "stopped", time.Now()))
	if _, err := tasks.StartContinuousExecution(ctx, task.ID, task.TenantID, &execution.TaskExecution{}); !errors.Is(err, repository.ErrCDCBufferPositionLost) {
		t.Fatalf("restart during cleanup: %v", err)
	}
	// The fixture has no Connect process. Simulate its terminal receipt.
	replayCheck(t, tasks.CompleteBufferLossStop(ctx, task.ID, task.TenantID))
	if _, err := service.NewExecutionService(db, execution.NewTaskExecutionRepository(db)).RetryExecution(ctx, uint(item.ID), task.TenantID, 9); !errors.Is(err, repository.ErrCDCBufferPositionLost) {
		t.Fatalf("retry of historical execution after cleanup: %v", err)
	}
}
