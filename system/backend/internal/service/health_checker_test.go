package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	engineplugin "github.com/addp/common/engine/plugin"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"gorm.io/gorm"
)

func TestWorkflowHealthObservationRecoversWithoutChangingIdentityOrLifecycle(t *testing.T) {
	var ready atomic.Bool
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		status := "unhealthy"
		if ready.Load() {
			status = "healthy"
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status": status, "service": "test-workflow", "version": "1",
			"dependencies": map[string]interface{}{"sdk": map[string]bool{"available": ready.Load(), "required": true}},
		})
	}))
	defer runtime.Close()
	u, err := url.Parse(runtime.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewEngineRepository(db)
	caps, err := engineplugin.MarshalEngineCapabilities(engineplugin.NewWorkflowCapabilities("health_test_workflow", engineplugin.WorkflowRuntimeAPIAddpV1))
	if err != nil {
		t.Fatal(err)
	}
	capabilities := commonmodels.JSONString(caps)
	engine := &models.Engine{Name: "Unready Workflow", EngineType: "health_test_workflow", EngineOrigin: "extension",
		ConnectionInfo: models.ConnectionInfo{"protocol": u.Scheme, "host": u.Hostname(), "port": port},
		Capabilities:   &capabilities, LifecycleState: models.EngineLifecycleActive, ConnectionStatus: "unknown"}
	if err := repo.Create(engine); err != nil {
		t.Fatal(err)
	}
	service := NewEngineService(repo, nil, nil)
	for _, state := range []bool{false, true, false} {
		ready.Store(state)
		if online := service.CheckAndUpdateConnectionStatus(engine.ID); online != state {
			t.Fatalf("online=%v want=%v", online, state)
		}
		stored, err := repo.GetByID(engine.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := "offline"
		if state {
			want = "online"
		}
		if stored.ConnectionStatus != want || stored.ID != engine.ID || stored.LifecycleState != models.EngineLifecycleActive {
			t.Fatalf("unexpected observation: %+v", stored)
		}
	}
}

func TestRetryConnectionCheckRecoversWithinStartupWindow(t *testing.T) {
	attempts := 0
	if !retryConnectionCheck(func() bool {
		attempts++
		return attempts == 3
	}, 50*time.Millisecond, time.Millisecond) {
		t.Fatal("retryConnectionCheck() = false, want recovery")
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
}

func TestRetryConnectionCheckStopsAfterStartupWindow(t *testing.T) {
	attempts := 0
	if retryConnectionCheck(func() bool {
		attempts++
		return false
	}, 5*time.Millisecond, time.Millisecond) {
		t.Fatal("retryConnectionCheck() = true, want timeout")
	}
	if attempts < 2 {
		t.Fatalf("attempts = %d, want more than one probe", attempts)
	}
}

func TestHealthCheckerRetriesOfflineRuntimeUntilItIsReady(t *testing.T) {
	var attempts atomic.Int32
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(runtime.Close)

	parsed, err := url.Parse(runtime.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}

	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewEngineRepository(db)
	engine := &models.Engine{
		Name:             "Jupyter",
		EngineType:       "jupyter",
		EngineOrigin:     "extension",
		ConnectionInfo:   models.ConnectionInfo{"protocol": parsed.Scheme, "host": parsed.Hostname(), "port": port},
		LifecycleState:   models.EngineLifecycleActive,
		ConnectionStatus: "unknown",
	}
	if err := repo.Create(engine); err != nil {
		t.Fatal(err)
	}

	checker := NewHealthChecker(NewEngineService(repo, nil, nil))
	checker.retryWindow = 50 * time.Millisecond
	checker.retryInterval = time.Millisecond
	checker.CheckAllResourcesOnStartup()

	stored, err := repo.GetByID(engine.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ConnectionStatus != "online" {
		t.Fatalf("connection_status = %q, want online; attempts=%d", stored.ConnectionStatus, attempts.Load())
	}
	if attempts.Load() < 2 {
		t.Fatalf("health probe attempts = %d, want at least 2", attempts.Load())
	}
}

func TestHealthCheckerIsolatesOfflineEngineFromOtherInstances(t *testing.T) {
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(runtime.Close)
	parsed, err := url.Parse(runtime.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}

	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewEngineRepository(db)
	engines := []*models.Engine{
		{
			Name: "offline postgres", EngineType: "postgresql", EngineOrigin: "general",
			ConnectionInfo: models.ConnectionInfo{"host": "127.0.0.1", "port": 1, "database": "offline", "user": "offline"},
			LifecycleState: models.EngineLifecycleActive, ConnectionStatus: "unknown",
		},
		{
			Name: "online runtime", EngineType: "jupyter", EngineOrigin: "extension",
			ConnectionInfo: models.ConnectionInfo{"protocol": parsed.Scheme, "host": parsed.Hostname(), "port": port},
			LifecycleState: models.EngineLifecycleActive, ConnectionStatus: "unknown",
		},
	}
	for _, engine := range engines {
		if err := repo.Create(engine); err != nil {
			t.Fatal(err)
		}
	}

	checker := NewHealthChecker(NewEngineService(repo, nil, nil))
	checker.retryWindow = time.Millisecond
	checker.retryInterval = time.Millisecond
	checker.CheckAllResourcesOnStartup()

	offline, err := repo.GetByID(engines[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	online, err := repo.GetByID(engines[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if offline.ConnectionStatus != "offline" || online.ConnectionStatus != "online" {
		t.Fatalf("statuses = offline:%q online:%q", offline.ConnectionStatus, online.ConnectionStatus)
	}
}

func TestHealthCheckerRunRecoversEngineStartedAfterSystem(t *testing.T) {
	var ready atomic.Bool
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(runtime.Close)

	parsed, err := url.Parse(runtime.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}
	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewEngineRepository(db)
	engine := &models.Engine{
		Name: "late runtime", EngineType: "jupyter", EngineOrigin: "extension",
		ConnectionInfo: models.ConnectionInfo{"protocol": parsed.Scheme, "host": parsed.Hostname(), "port": port},
		LifecycleState: models.EngineLifecycleActive, ConnectionStatus: models.EngineConnectionUnknown,
	}
	if err := repo.Create(engine); err != nil {
		t.Fatal(err)
	}

	checker := NewHealthChecker(NewEngineService(repo, nil, nil))
	checker.retryWindow = time.Millisecond
	checker.retryInterval = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("HealthChecker.Run did not stop after cancellation")
		}
	})
	go func() {
		defer close(done)
		checker.Run(ctx, 5*time.Millisecond)
	}()

	waitForEngineConnectionStatus(t, repo, engine.ID, models.EngineConnectionOffline)
	ready.Store(true)
	waitForEngineConnectionStatus(t, repo, engine.ID, models.EngineConnectionOnline)
}

func waitForEngineConnectionStatus(t *testing.T, repo *repository.EngineRepository, engineID uint, want string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		engine, err := repo.GetByID(engineID)
		if err != nil {
			t.Fatalf("read connection observation: %v", err)
		}
		if engine.ConnectionStatus == want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	engine, err := repo.GetByID(engineID)
	if err != nil {
		t.Fatal(err)
	}
	t.Fatalf("connection_status = %q, want %q", engine.ConnectionStatus, want)
}

func TestHealthCheckerReadDuringConnectionObservation(t *testing.T) {
	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewEngineRepository(db)
	engine := &models.Engine{
		Name: "offline", EngineType: "custom_runtime", EngineOrigin: "extension",
		LifecycleState: models.EngineLifecycleActive, ConnectionInfo: models.ConnectionInfo{},
	}
	if err := repo.Create(engine); err != nil {
		t.Fatal(err)
	}
	held, releaseWrite := make(chan struct{}), make(chan struct{})
	var holdOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseWrite) }) }
	if err := db.Callback().Update().After("gorm:update").Before("gorm:commit_or_rollback_transaction").Register("test:hold_health_observation", func(tx *gorm.DB) {
		values, ok := tx.Statement.Dest.(map[string]interface{})
		if tx.Statement.Table == "engines" && ok && values["last_check_at"] != nil && tx.Error == nil {
			holdOnce.Do(func() {
				close(held)
				<-releaseWrite
			})
		}
	}); err != nil {
		t.Fatal(err)
	}
	checker := NewHealthChecker(NewEngineService(repo, nil, nil))
	checker.retryWindow, checker.retryInterval = time.Millisecond, time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan struct{})
	t.Cleanup(func() {
		release()
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("health checker did not finish")
		}
	})
	go func() {
		defer close(done)
		checker.Run(ctx, time.Hour)
	}()
	select {
	case <-held:
	case <-ctx.Done():
		t.Fatal("health checker did not reach the uncommitted observation")
	}
	readDone := make(chan error, 1)
	readFinished := make(chan struct{})
	t.Cleanup(func() {
		release()
		cancel()
		select {
		case <-readFinished:
		case <-time.After(5 * time.Second):
			t.Error("concurrent observation reader did not finish")
		}
	})
	var stored models.Engine
	go func() {
		defer close(readFinished)
		readDone <- db.WithContext(ctx).First(&stored, engine.ID).Error
	}()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-readDone:
			if err != nil {
				t.Fatalf("read during health observation: %v", err)
			}
			if stored.LastCheckAt == nil {
				t.Fatal("reader did not see the committed health observation")
			}
			return
		case <-ticker.C:
			if sqlDB.Stats().WaitCount > 0 {
				release()
			}
		case <-ctx.Done():
			t.Fatal("concurrent health observation read did not finish")
		}
	}
}

func TestPeriodicHealthChecksReconcileOnlineRuntimesOncePerRound(t *testing.T) {
	var probes atomic.Int32
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		probes.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "healthy", "service": "test-workflow", "version": "1"})
	}))
	t.Cleanup(runtime.Close)
	u, err := url.Parse(runtime.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewEngineRepository(db)
	caps, err := engineplugin.MarshalEngineCapabilities(engineplugin.NewWorkflowCapabilities("health_test_workflow", engineplugin.WorkflowRuntimeAPIAddpV1))
	if err != nil {
		t.Fatal(err)
	}
	capabilities := commonmodels.JSONString(caps)
	for i := 0; i < 3; i++ {
		engine := &models.Engine{Name: "runtime-" + strconv.Itoa(i), EngineType: "health_test_workflow", EngineOrigin: "extension",
			ConnectionInfo: models.ConnectionInfo{"protocol": u.Scheme, "host": u.Hostname(), "port": port}, Capabilities: &capabilities,
			LifecycleState: models.EngineLifecycleActive, ConnectionStatus: models.EngineConnectionOnline}
		if i == 2 {
			engine.LifecycleState = models.EngineLifecycleDeleted
		}
		if err := repo.Create(engine); err != nil {
			t.Fatal(err)
		}
	}
	var lists, counts, reads atomic.Int32
	if err := db.Callback().Query().After("gorm:query").Register("test:engine_reads", func(tx *gorm.DB) {
		if tx.Statement.Table != "engines" || tx.DryRun {
			return
		}
		switch tx.Statement.Dest.(type) {
		case *models.Engine:
			reads.Add(1)
		case *[]models.Engine:
			lists.Add(1)
		case *int64:
			counts.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	checker := NewHealthChecker(NewEngineService(repo, nil, nil))
	ids, err := repo.ListHealthCheckIDs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for round := int32(1); round <= 2; round++ {
		ids = checker.checkAllResources(context.Background(), &probeRound{start: time.Now(), interval: 10 * time.Millisecond, previous: ids})
		t.Logf("round=%d probes=%d individual reads=%d lists=%d", round, probes.Load(), reads.Load(), lists.Load())
		if reads.Load() != round*2 {
			t.Errorf("want only one configuration read per probe, got %d reads for %d probes", reads.Load(), probes.Load())
		}
		if probes.Load() != round*2 || lists.Load() != round || counts.Load() != 0 {
			t.Fatalf("round=%d probes=%d engine lists=%d counts=%d", round, probes.Load(), lists.Load(), counts.Load())
		}
	}
}

func TestHealthProbeSchedule(t *testing.T) {
	startup := time.Unix(1800000000, 0)
	period := DefaultHealthCheckInterval
	start := startup.Add(period / 2)
	slots := make(map[time.Time]bool)
	round := probeRound{start, period, []uint{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}}
	next := probeRound{start.Add(period), period, round.previous}
	if _, immediate := round.schedule(19); !immediate {
		t.Fatal("new engine waits beyond the discovery interval")
	}
	if _, immediate := round.schedule(20); immediate {
		t.Fatal("duplicate first-slot probe")
	}
	for id := uint(1); id <= 10; id++ {
		due, immediate := round.schedule(id)
		if immediate || slots[due] || due.Before(start) || due.After(startup.Add(period)) || due.Add(engineConnectionProbeTimeout).After(start.Add(period)) {
			t.Fatalf("invalid first-round slot for %d: %v", id, due)
		}
		slots[due] = true
		if later, _ := next.schedule(id); later.Sub(due) != period {
			t.Fatalf("cadence changed for %d", id)
		}
	}
}

func TestPeriodicHealthCheckStopsBeforePendingProbe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- waitUntilProbe(ctx, time.Now().Add(time.Hour)) }()
	cancel()
	select {
	case ready := <-done:
		if ready {
			t.Fatal("canceled probe became runnable")
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation waited for slot")
	}
	if waitUntilProbe(ctx, time.Now().Add(-time.Minute)) {
		t.Fatal("overdue probe ignored cancellation")
	}
}

func TestNewEngineDoesNotWaitForFirstSlot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	round := probeRound{start: time.Now(), interval: time.Hour, previous: []uint{1, 3}}
	calls := 0
	round.probe(ctx, 2, func() bool {
		calls++
		cancel()
		return true
	})
	if calls != 1 {
		t.Fatalf("new engine probes = %d, want one immediate check", calls)
	}
}
