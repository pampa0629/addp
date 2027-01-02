package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	commonClient "github.com/addp/common/client"
	execution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/orchestrator/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func reliabilityFixture(t *testing.T, steps models.Steps) (*ExecutionService, *execution.TaskExecution, execution.Lease) {
	t.Helper()
	db := newOrchestratorExecutionServiceTestDB(t)
	definition := models.Orchestration{ID: 11, TenantID: 7, Name: "Reliability", Steps: steps, EditorLayout: commonModels.JSONMap{}}
	if err := db.Create(&definition).Error; err != nil {
		t.Fatal(err)
	}
	service := NewExecutionService(db)
	item, err := service.CreateExecutionWithContext(t.Context(), 11, 7, "manual", "orchestrator", nil, ExecutionActor{PrincipalID: 9, TenantMembershipID: 19, AuthorizationVersion: 3})
	if err != nil {
		t.Fatal(err)
	}
	_, lease, err := service.ClaimNext(t.Context(), "reliability-owner", time.Minute)
	if err != nil || lease == nil {
		t.Fatalf("claim: %v", err)
	}
	return service, item, *lease
}

func testSteps() models.Steps {
	return models.Steps{{ID: "first", Name: "First", Provider: "quality", TaskType: "check", TaskID: 41}}
}

func reliabilityExecutor(t *testing.T, service *ExecutionService, handler http.HandlerFunc) *Executor {
	return reliabilityProviderExecutor(t, service, handler, "quality", "check")
}

func reliabilityProviderExecutor(t *testing.T, service *ExecutionService, handler http.HandlerFunc, provider, taskType string) *Executor {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &Executor{executionService: service,
		taskProviderResolver: taskProviderResolverWithProvider(&commonModels.TaskProvider{ModuleName: provider, Backends: taskProviderBackendsForTest(server.URL), Available: true, TaskProviderDeclaration: commonModels.TaskProviderDeclaration{TaskExecuteEndpoint: "/tasks/{task_type}/{id}/execute", TaskStatusEndpoint: "/executions/{execution_id}", Capabilities: jsonStringPtr(taskCapabilitiesForTest(taskType, false, `{"type":"object","additionalProperties":false}`))}}, `{"type":"object","additionalProperties":false}`),
		serviceTokens:        commonClient.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "token", nil })}
}

func TestAdmissionRejectsInvalidPlanWithoutCreatingExecution(t *testing.T) {
	db := newOrchestratorExecutionServiceTestDB(t)
	if err := db.Create(&models.Orchestration{ID: 11, TenantID: 7, Name: "Invalid", Steps: models.Steps{}, EditorLayout: commonModels.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	s := NewExecutionService(db)
	if _, err := s.CreateExecutionWithContext(t.Context(), 11, 7, "manual", "orchestrator", nil, ExecutionActor{9, 19, 3}); err == nil {
		t.Fatal("invalid plan admitted")
	}
	var count int64
	if err := db.Model(&execution.TaskExecution{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("count=%d err=%v", count, err)
	}
}

func TestFrozenPlanSurvivesDefinitionDeletionAndUsesActualProgress(t *testing.T) {
	steps := append(testSteps(), models.Step{ID: "second", Name: "Second", Provider: "quality", TaskType: "check", TaskID: 42, DependsOn: []string{"first"}})
	s, item, lease := reliabilityFixture(t, steps)
	if err := s.db.Delete(&models.Orchestration{}, 11).Error; err != nil {
		t.Fatal(err)
	}
	var posts atomic.Int32
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			n := posts.Add(1)
			w.WriteHeader(202)
			fmt.Fprintf(w, `{"execution_id":"child-%d"}`, n)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/executions/")
		status := "success"
		if id == "child-2" {
			status = "failed"
		}
		fmt.Fprintf(w, `{"execution_id":%q,"status":%q,"error_details":{"message":"password=private"}}`, id, status)
	})
	for range 4 {
		if err := e.Advance(t.Context(), lease); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := s.GetExecution(t.Context(), uint(item.ID), 7)
	if err != nil {
		t.Fatal(err)
	}
	results, _ := readStepResults(stored.Metadata)
	if stored.Status != "failed" || stored.Progress != 50 || posts.Load() != 2 || extractProviderExecutionID(results["second"].Result) != "child-2" {
		t.Fatalf("status=%s progress=%d results=%+v posts=%d", stored.Status, stored.Progress, results, posts.Load())
	}
	if strings.Contains(results["second"].Error, "private") {
		t.Fatal("downstream private error leaked")
	}
}

func TestUncertainSubmissionIsNotReplayed(t *testing.T) {
	for _, response := range []string{`{}`, `invalid-json`} {
		t.Run(response, func(t *testing.T) {
			s, item, lease := reliabilityFixture(t, testSteps())
			var posts atomic.Int32
			e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
				}
				w.WriteHeader(202)
				fmt.Fprint(w, response)
			})
			if err := e.Advance(t.Context(), lease); err != nil {
				t.Fatal(err)
			}
			if err := e.Advance(t.Context(), lease); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("late advance=%v", err)
			}
			stored, _ := s.GetExecution(t.Context(), uint(item.ID), 7)
			if posts.Load() != 1 || stored.Status != "failed" || stored.Progress != 0 || stored.ErrorDetails["code"] != "orchestrator.execution.dispatch_uncertain" {
				t.Fatalf("posts=%d execution=%+v", posts.Load(), stored)
			}
		})
	}
}

func TestSubmissionRedirectCannotReplayPost(t *testing.T) {
	s, item, lease := reliabilityFixture(t, testSteps())
	var posts atomic.Int32
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.Header().Set("Location", "/redirected")
		w.WriteHeader(http.StatusTemporaryRedirect)
	})
	if err := e.Advance(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
	stored, _ := s.GetExecution(t.Context(), uint(item.ID), 7)
	if posts.Load() != 1 || stored.ErrorDetails["code"] != "orchestrator.execution.dispatch_uncertain" {
		t.Fatalf("replayed redirect: posts=%d error=%v", posts.Load(), stored.ErrorDetails)
	}
}

func TestLeaseTupleFencesProgressAndSubmission(t *testing.T) {
	s, item, lease := reliabilityFixture(t, testSteps())
	var calls atomic.Int32
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	for _, mutate := range []func(*execution.Lease){func(l *execution.Lease) { l.Token = "stale" }, func(l *execution.Lease) { l.Attempt++ }, func(l *execution.Lease) { l.Owner = "other" }, func(l *execution.Lease) { l.TenantID++ }} {
		stale := lease
		mutate(&stale)
		if err := e.Advance(t.Context(), stale); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("advance stale=%v", err)
		}
		if err := s.UpdateStepResults(t.Context(), stale, models.StepResults{"first": {Status: "success"}}, "first"); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("progress stale=%v", err)
		}
		if err := s.FinishExecution(t.Context(), stale, "success", ""); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("finish stale=%v", err)
		}
	}
	stored, _ := s.GetExecution(t.Context(), uint(item.ID), 7)
	if calls.Load() != 0 || stored.Progress != 0 || stored.Status != "running" {
		t.Fatal("stale lease changed execution or sent HTTP")
	}
}

func TestExpiredIntentFailsWithoutResubmission(t *testing.T) {
	s, item, lease := reliabilityFixture(t, testSteps())
	var calls atomic.Int32
	results := models.StepResults{"first": {Status: "running", Phase: "dispatching", StartedAt: time.Now().UTC()}}
	if err := s.UpdateStepResults(t.Context(), lease, results, "first"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Model(&execution.TaskExecution{}).Where("id=?", item.ID).Update("lease_expires_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	if err := e.Advance(t.Context(), lease); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("expired advance=%v", err)
	}
	n, err := s.RecoverExpired(t.Context(), 100)
	if err != nil || n != 1 {
		t.Fatalf("recover %d %v", n, err)
	}
	stored, _ := s.GetExecution(t.Context(), uint(item.ID), 7)
	if calls.Load() != 0 || stored.Status != "failed" || stored.ErrorDetails["code"] != "orchestrator.execution.dispatch_uncertain" || stored.Metadata["step_results"] == nil {
		t.Fatalf("stored=%+v calls=%d", stored, calls.Load())
	}
}

func TestWaitingChildIsDurableAndTimeoutDoesNotCancelIt(t *testing.T) {
	s, item, lease := reliabilityFixture(t, testSteps())
	var calls atomic.Int32
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(202)
		fmt.Fprint(w, `{"execution_id":"child"}`)
	})
	if err := e.Advance(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
	stored, _ := s.GetExecution(t.Context(), uint(item.ID), 7)
	results, _ := readStepResults(stored.Metadata)
	if results["first"].Phase != "waiting" || extractProviderExecutionID(results["first"].Result) != "child" || calls.Load() != 1 {
		t.Fatal("child identity not durable before poll")
	}
	result := results["first"]
	result.StartedAt = time.Now().Add(-time.Hour)
	results["first"] = result
	if err := s.UpdateStepResults(t.Context(), lease, results, "first"); err != nil {
		t.Fatal(err)
	}
	if err := e.Advance(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
	stored, _ = s.GetExecution(t.Context(), uint(item.ID), 7)
	if calls.Load() != 1 || stored.ErrorDetails["code"] != "orchestrator.execution.step_timeout" {
		t.Fatalf("timeout sent extra call: %d %v", calls.Load(), stored.ErrorDetails)
	}
}

func TestUnicodeStepIdentityDoesNotBreakExecutionEvents(t *testing.T) {
	steps := testSteps()
	steps[0].ID = "扫描步骤"
	s, item, lease := reliabilityFixture(t, steps)
	if err := s.UpdateStepResults(t.Context(), lease, models.StepResults{"扫描步骤": {Status: "running", Phase: "dispatching"}}, "扫描步骤"); err != nil {
		t.Fatal(err)
	}
	page, err := execution.NewTaskExecutionRepository(s.db).ListEvents(t.Context(), item.ExecutionID, 7, 0, 100)
	if err != nil || len(page.Items) != 2 || page.Items[1].StepID != "扫描步骤" {
		t.Fatalf("events=%+v err=%v", page, err)
	}
}

func TestNestedOrchestrationReleasesSingleAdvanceSlot(t *testing.T) {
	s, parent, lease := reliabilityFixture(t, models.Steps{{ID: "first", Name: "Nested", Provider: "orchestrator", TaskType: "orchestration", TaskID: 41}})
	childDef := models.Orchestration{ID: 12, TenantID: 7, Name: "Child", Steps: models.Steps{{ID: "leaf", Name: "Leaf", Provider: "orchestrator", TaskType: "orchestration", TaskID: 42}}, EditorLayout: commonModels.JSONMap{}}
	if err := s.db.Create(&childDef).Error; err != nil {
		t.Fatal(err)
	}
	var childID string
	var posts atomic.Int32
	e := reliabilityProviderExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			posts.Add(1)
			if strings.Contains(r.URL.Path, "/41/") {
				var payload struct {
					Parent string `json:"parent_execution_id"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
					w.WriteHeader(500)
					return
				}
				child, err := s.CreateExecutionWithContext(r.Context(), 12, 7, "manual", "orchestrator", &payload.Parent, ExecutionActor{})
				if err != nil {
					t.Error(err)
					w.WriteHeader(500)
					return
				}
				childID = child.ExecutionID
				w.WriteHeader(202)
				fmt.Fprintf(w, `{"execution_id":%q}`, childID)
				return
			}
			w.WriteHeader(202)
			fmt.Fprint(w, `{"execution_id":"leaf-execution"}`)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/executions/")
		status := "success"
		if id != "leaf-execution" {
			child, err := s.GetExecutionByExecutionID(r.Context(), id, 7)
			if err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			status = child.Status
		}
		fmt.Fprintf(w, `{"execution_id":%q,"status":%q}`, id, status)
	}, "orchestrator", "orchestration")
	config := DefaultExecutionSupervisorConfig()
	config.Concurrency = 1
	config.BatchSize = 1
	supervisor, err := NewExecutionSupervisor(s, e, config)
	if err != nil {
		t.Fatal(err)
	}
	supervisor.owner = lease.Owner
	for range 20 {
		supervisor.pass(t.Context())
	}
	stored, _ := s.GetExecution(t.Context(), uint(parent.ID), 7)
	child, err := s.GetExecutionByExecutionID(t.Context(), childID, 7)
	if err != nil || stored.Status != "success" || child.Status != "success" || posts.Load() != 2 {
		t.Fatalf("parent=%s child=%+v err=%v posts=%d", stored.Status, child, err, posts.Load())
	}
}

func TestSupervisorShutdownCancelsLocalWaitAndKeepsChildFact(t *testing.T) {
	s, item, lease := reliabilityFixture(t, testSteps())
	waiting := make(chan struct{})
	requestStopped := make(chan struct{})
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(202)
			fmt.Fprint(w, `{"execution_id":"child"}`)
			return
		}
		close(waiting)
		<-r.Context().Done()
		close(requestStopped)
	})
	if err := e.Advance(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
	config := DefaultExecutionSupervisorConfig()
	config.PollInterval = time.Millisecond
	supervisor, err := NewExecutionSupervisor(s, e, config)
	if err != nil {
		t.Fatal(err)
	}
	supervisor.owner = lease.Owner
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { supervisor.Run(ctx, cancel, nil); close(done) }()
	select {
	case <-waiting:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("wait did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("supervisor did not stop")
	}
	select {
	case <-requestStopped:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP wait survived shutdown")
	}
	stored, _ := s.GetExecution(t.Context(), uint(item.ID), 7)
	results, _ := readStepResults(stored.Metadata)
	if stored.Status != "failed" || stored.ErrorDetails["code"] != "orchestrator.execution.coordinator_stopped" || extractProviderExecutionID(results["first"].Result) != "child" {
		t.Fatalf("shutdown state=%+v", stored)
	}
}

func TestRenewalFailureStopsLocalAdvance(t *testing.T) {
	s, item, lease := reliabilityFixture(t, testSteps())
	waiting := make(chan struct{})
	requestStopped := make(chan struct{})
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(202)
			fmt.Fprint(w, `{"execution_id":"child"}`)
			return
		}
		close(waiting)
		<-r.Context().Done()
		close(requestStopped)
	})
	if err := e.Advance(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Callback().Update().Before("gorm:update").Register("test:reject-renewal", func(tx *gorm.DB) {
		if fields, ok := tx.Statement.Dest.(map[string]interface{}); ok {
			if _, renewing := fields["lease_expires_at"]; renewing && len(fields) == 2 {
				tx.AddError(errors.New("renewal unavailable"))
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Callback().Update().Remove("test:reject-renewal") })
	config := DefaultExecutionSupervisorConfig()
	config.PollInterval = time.Millisecond
	config.HeartbeatInterval = 100 * time.Millisecond
	supervisor, err := NewExecutionSupervisor(s, e, config)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	supervisor.logger = slog.New(slog.NewTextHandler(&logs, nil))
	supervisor.owner = lease.Owner
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { supervisor.Run(ctx, cancel, nil); close(done) }()
	select {
	case <-waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("observation did not start")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("renewal failure did not stop supervisor")
	}
	select {
	case <-requestStopped:
	case <-time.After(3 * time.Second):
		t.Fatal("request outlived ownership failure")
	}
	if ctx.Err() != context.Canceled || !strings.Contains(logs.String(), "reason=lease_renewal_failed") {
		t.Fatalf("runtime=%v logs=%s", ctx.Err(), logs.String())
	}
	stored, _ := s.GetExecution(t.Context(), uint(item.ID), 7)
	if stored.Status != "failed" || stored.ErrorDetails["code"] != "orchestrator.execution.coordinator_stopped" {
		t.Fatalf("renewal failure left active execution: %+v", stored)
	}
}

type pollCounter struct {
	logger.Interface
	statements int
}

func (c *pollCounter) Trace(context.Context, time.Time, func() (string, int64), error) {
	c.statements++
}

func TestSupervisorIdlePollAndNextPassClaim(t *testing.T) {
	db := newOrchestratorExecutionServiceTestDB(t)
	counter := &pollCounter{Interface: db.Logger}
	db.Logger = counter
	service := NewExecutionService(db)
	var posts atomic.Int32
	executor := reliabilityExecutor(t, service, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			w.WriteHeader(http.StatusAccepted)
		}
		fmt.Fprint(w, `{"execution_id":"child","status":"running"}`)
	})
	supervisor, err := NewExecutionSupervisor(service, executor, DefaultExecutionSupervisorConfig())
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	supervisor.pass(ctx)
	db.Logger = counter.Interface
	if queries := counter.statements; queries != 1 {
		t.Errorf("idle poll issued %d statements, want one", queries)
	}

	definition := models.Orchestration{TenantID: 7, Name: "after idle", Steps: testSteps(), EditorLayout: commonModels.JSONMap{}}
	if err := db.Create(&definition).Error; err != nil {
		t.Fatal(err)
	}
	item, err := service.CreateExecutionWithContext(ctx, definition.ID, 7, "manual", "orchestrator", nil,
		ExecutionActor{PrincipalID: 9, TenantMembershipID: 19, AuthorizationVersion: 3})
	if err != nil {
		t.Fatal(err)
	}
	supervisor.pass(ctx)
	stored, err := service.GetExecution(ctx, uint(item.ID), 7)
	if err != nil || stored.Status != "running" || stored.Attempt != 1 || posts.Load() != 1 {
		t.Fatalf("first pass after enqueue: err=%v posts=%d", err, posts.Load())
	}
}

func TestLeaseQueueReadFailureStopsIdleRuntimeWithClosedClaimGate(t *testing.T) {
	s := NewExecutionService(newOrchestratorExecutionServiceTestDB(t))
	cfg := DefaultExecutionSupervisorConfig()
	cfg.HeartbeatInterval = 10 * time.Millisecond
	supervisor, err := NewExecutionSupervisor(s, &Executor{}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.db.Callback().Query().Before("gorm:query").Register("test:idle-queue-outage", func(tx *gorm.DB) {
		if ctx.Err() == nil {
			tx.AddError(errors.New("queue unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	supervisor.Run(ctx, cancel, func() bool { return false })
	if ctx.Err() != context.Canceled {
		t.Fatalf("idle runtime did not stop on failed heartbeat: %v", ctx.Err())
	}
}

func TestLeaseQueueOutageStopsRuntimeBeforeFailedCleanup(t *testing.T) {
	for _, phase := range []string{"waiting", "dispatching"} {
		t.Run(phase, func(t *testing.T) {
			s, item, lease := reliabilityFixture(t, testSteps())
			var unavailable atomic.Bool
			var failedQueries, posts atomic.Int32
			cancelled := make(chan struct{}, 1)
			e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					if posts.Add(1) > 1 {
						http.Error(w, "duplicate", 409)
						return
					}
					_, _ = io.Copy(io.Discard, r.Body)
					if phase == "waiting" {
						w.WriteHeader(202)
						fmt.Fprint(w, `{"execution_id":"child"}`)
						return
					}
				}
				unavailable.Store(true)
				select {
				case <-r.Context().Done():
					cancelled <- struct{}{}
				case <-time.After(3 * time.Second):
					t.Error("provider context remained live")
				}
			})
			if phase == "waiting" {
				if err := e.Advance(t.Context(), lease); err != nil {
					t.Fatal(err)
				}
			}
			runtimeCtx, stopRuntime := context.WithTimeout(t.Context(), 3*time.Second)
			defer stopRuntime()
			if err := s.db.Callback().Query().Before("gorm:query").Register("test:queue-offline", func(tx *gorm.DB) {
				// The provider is blocked. Only the heartbeat and shutdown scan read the queue.
				if !unavailable.Load() {
					return
				}
				if failedQueries.Add(1) == 2 && (runtimeCtx.Err() == nil || tx.Statement.Context.Err() != nil) {
					t.Error("cleanup must use a live context after runtime cancellation")
				}
				tx.AddError(errors.New("queue unavailable"))
			}); err != nil {
				t.Fatal(err)
			}
			cfg := DefaultExecutionSupervisorConfig()
			cfg.HeartbeatInterval = 30 * time.Millisecond
			sup, err := NewExecutionSupervisor(s, e, cfg)
			if err != nil {
				t.Fatal(err)
			}
			sup.owner = lease.Owner
			var logs bytes.Buffer
			sup.logger = slog.New(slog.NewTextHandler(&logs, nil))
			sup.Run(runtimeCtx, stopRuntime, nil)
			if runtimeCtx.Err() != context.Canceled || !strings.Contains(logs.String(), "reason=lease_queue_read_failed") || !strings.Contains(logs.String(), "reason=cleanup_queue_read_failed") {
				t.Fatalf("runtime=%v, logs=%s", runtimeCtx.Err(), logs.String())
			}
			select {
			case <-cancelled:
			case <-time.After(time.Second):
				t.Fatal("request stayed alive")
			}
			if failedQueries.Load() != 2 {
				t.Fatalf("failed queries=%d", failedQueries.Load())
			}
			unavailable.Store(false)
			next, err := NewExecutionSupervisor(s, e, cfg)
			if err != nil {
				t.Fatal(err)
			}
			next.pass(t.Context())
			before, err := s.GetExecution(t.Context(), uint(item.ID), 7)
			if err != nil {
				t.Fatal(err)
			}
			if before.Status != "running" || before.LeaseOwner == nil || *before.LeaseOwner != lease.Owner {
				t.Fatal("unexpired lease taken over")
			}
			if err := s.db.Model(&execution.TaskExecution{}).Where("id=?", item.ID).Update("lease_expires_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
				t.Fatal(err)
			}
			next.pass(t.Context())
			next.pass(t.Context())
			stored, err := s.GetExecution(t.Context(), uint(item.ID), 7)
			if err != nil {
				t.Fatal(err)
			}
			results, err := readStepResults(stored.Metadata)
			if err != nil {
				t.Fatal(err)
			}
			expected := "orchestrator.execution.lease_expired"
			if phase == "dispatching" {
				expected = "orchestrator.execution.dispatch_uncertain"
			} else if extractProviderExecutionID(results["first"].Result) != "child" {
				t.Fatal("child fact lost")
			}
			if posts.Load() != 1 || stored.Attempt != 1 || stored.Status != "failed" || stored.ErrorDetails["code"] != expected || results["first"].Phase != phase {
				t.Fatalf("posts=%d attempt=%d status=%s code=%v step phase=%s", posts.Load(), stored.Attempt, stored.Status, stored.ErrorDetails["code"], results["first"].Phase)
			}
		})
	}
}

func TestLeaseDeadlineCancelsInFlightSubmissionWithoutReplay(t *testing.T) {
	s, item, lease := reliabilityFixture(t, testSteps())
	var posts atomic.Int32
	stopped := make(chan struct{})
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		<-r.Context().Done()
		close(stopped)
	})
	if err := s.db.Model(&execution.TaskExecution{}).Where("id=?", item.ID).Update("lease_expires_at", time.Now().UTC().Add(150*time.Millisecond)).Error; err != nil {
		t.Fatal(err)
	}
	supervisor, err := NewExecutionSupervisor(s, e, DefaultExecutionSupervisorConfig())
	if err != nil {
		t.Fatal(err)
	}
	supervisor.owner = lease.Owner
	supervisor.pass(t.Context())
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("HTTP submission outlived lease")
	}
	supervisor.pass(t.Context())
	stored, _ := s.GetExecution(t.Context(), uint(item.ID), 7)
	if posts.Load() != 1 || stored.Status != "failed" || stored.ErrorDetails["code"] != "orchestrator.execution.dispatch_uncertain" {
		t.Fatalf("expiry posts=%d state=%+v", posts.Load(), stored)
	}
}

func TestProviderFailureIsDistinguishedFromInvalidInputAndSubmission(t *testing.T) {
	s, item, lease := reliabilityFixture(t, testSteps())
	var calls atomic.Int32
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	e.taskProviderResolver.loadProvider = func(context.Context, string) (*commonModels.TaskProvider, error) {
		return nil, ErrTaskProviderUnavailable
	}
	if err := e.Advance(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
	stored, _ := s.GetExecution(t.Context(), uint(item.ID), 7)
	if calls.Load() != 0 || stored.ErrorDetails["code"] != "orchestrator.execution.provider_unavailable" || execution.FailureCategory(stored.ErrorDetails) != "owner_unavailable" {
		t.Fatalf("failure=%v calls=%d", stored.ErrorDetails, calls.Load())
	}
}

func TestDownstreamDenialHasSafePermissionCause(t *testing.T) {
	s, item, lease := reliabilityFixture(t, testSteps())
	var calls atomic.Int32
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":"password=private"}`)
	})
	if err := e.Advance(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
	stored, _ := s.GetExecution(t.Context(), uint(item.ID), 7)
	if calls.Load() != 1 || stored.ErrorDetails["code"] != "orchestrator.execution.dispatch_denied" || execution.FailureCategory(stored.ErrorDetails) != "permission_denied" || strings.Contains(stored.ErrorDetails["message"].(string), "private") {
		t.Fatalf("failure=%v calls=%d", stored.ErrorDetails, calls.Load())
	}
}

func TestFrozenTaskIdentityPreservesIntegerPrecisionAfterStorage(t *testing.T) {
	const taskID uint = 9007199254740993
	steps := testSteps()
	steps[0].TaskID = taskID
	s, _, lease := reliabilityFixture(t, steps)
	var path string
	e := reliabilityExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.WriteHeader(202)
		fmt.Fprint(w, `{"execution_id":"child"}`)
	})
	if err := e.Advance(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
	if path != "/tasks/check/9007199254740993/execute" {
		t.Fatalf("frozen reference changed: %s", path)
	}
}

func TestExecutionReadersRestrictOrchestrationOwnership(t *testing.T) {
	service, item, _ := reliabilityFixture(t, testSteps())
	for _, target := range []struct {
		module, kind string
		tenant       uint
		readable     bool
	}{
		{"orchestrator", "orchestration", 7, true},
		{"orchestrator", "cleanup_executor", 7, false},
		{"orchestrator", "scan", 7, false},
		{"meta", "scan", 7, false},
		{"orchestrator", "orchestration", 8, false},
	} {
		if err := service.db.Model(&execution.TaskExecution{}).Where("id = ?", item.ID).Updates(map[string]interface{}{"module": target.module, "task_type": target.kind, "tenant_id": target.tenant}).Error; err != nil {
			t.Fatal(err)
		}
		byID, idErr := service.GetExecution(t.Context(), uint(item.ID), 7)
		byUUID, uuidErr := service.GetExecutionByExecutionID(t.Context(), item.ExecutionID, 7)
		if target.readable {
			if idErr != nil || uuidErr != nil || byID.ExecutionID != item.ExecutionID || byUUID.ID != item.ID {
				t.Fatalf("valid history lost: %v %v", idErr, uuidErr)
			}
		} else if idErr == nil || uuidErr == nil {
			t.Fatalf("foreign Owner execution exposed (%s/%s tenant %d)", target.module, target.kind, target.tenant)
		}
	}
}

func TestTransferDispatchIsFrozenBeforePostAndBoundToReceipt(t *testing.T) {
	for _, mode := range []string{"success", "wrong receipt", "lost response"} {
		t.Run(mode, func(t *testing.T) {
			steps := models.Steps{
				{ID: "第一步.A", Name: "A", Provider: "transfer", TaskType: "sync", TaskID: 42},
				{ID: "B", Name: "B", Provider: "transfer", TaskType: "sync", TaskID: 42, DependsOn: []string{"第一步.A"}},
			}
			s, item, lease := reliabilityFixture(t, steps)
			var posts atomic.Int32
			executor := reliabilityProviderExecutor(t, s, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodGet {
					fmt.Fprintf(w, `{"execution_id":%q,"status":"success"}`, strings.TrimPrefix(r.URL.Path, "/executions/"))
					return
				}
				n := int(posts.Add(1))
				var body map[string]any
				if n > len(steps) || json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("unexpected submission")
					return
				}
				stored, err := s.OwnedExecution(t.Context(), lease)
				if err != nil {
					t.Error(err)
					return
				}
				results, err := readStepResults(stored.Metadata)
				result := results[steps[n-1].ID]
				d := result.TransferDispatch
				if err != nil || d == nil || d.TaskID != "42" || d.StepID != *stored.CurrentStep || result.Phase != "dispatching" || body["dispatch_id"] != d.ID || body["parent_execution_id"] != item.ExecutionID || len(body) != 5 {
					t.Error("POST does not match frozen dispatch")
					return
				}
				if n == 2 && results[steps[0].ID].TransferDispatch.ID == d.ID {
					t.Error("reused dispatch")
				}
				w.WriteHeader(http.StatusAccepted)
				if mode == "lost response" {
					return
				}
				child := d.ChildID
				if mode == "wrong receipt" {
					child = d.ID
				}
				fmt.Fprintf(w, `{"execution_id":%q}`, child)
			}, "transfer", "sync")
			for range 5 {
				if err := executor.Advance(t.Context(), lease); err != nil {
					t.Fatal(err)
				}
				if mode != "success" {
					break
				}
			}
			stored, err := s.GetExecution(t.Context(), uint(item.ID), 7)
			if err != nil {
				t.Fatal(err)
			}
			results, _ := readStepResults(stored.Metadata)
			if mode == "success" {
				if posts.Load() != 2 || stored.Status != "success" {
					t.Fatal("legitimate steps", posts.Load(), stored.Status)
				}
			} else {
				_ = executor.Advance(t.Context(), lease)
				if posts.Load() != 1 || stored.Status != "failed" || results[steps[0].ID].ErrorCode != "orchestrator.execution.dispatch_uncertain" {
					t.Fatal("ambiguous receipt replayed or accepted", posts.Load(), stored.Status)
				}
			}
		})
	}
}

func TestTransferDispatchCannotBeReplacedByStaleAdvance(t *testing.T) {
	s, _, lease := reliabilityFixture(t, models.Steps{{ID: "A", Name: "A", Provider: "transfer", TaskType: "sync", TaskID: 42}})
	save := func() error {
		d, err := execution.NewTransferDispatch(lease, "manual", "A", 42, nil)
		if err != nil {
			return err
		}
		return s.UpdateStepResults(t.Context(), lease, models.StepResults{"A": {Status: "running", Phase: "dispatching", TransferDispatch: d}}, "A")
	}
	if err := save(); err != nil {
		t.Fatal(err)
	}
	if err := save(); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatal("dispatch replaced", err)
	}
}
