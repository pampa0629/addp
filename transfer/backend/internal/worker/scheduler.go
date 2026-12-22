package worker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"sync"
	"time"

	commonClient "github.com/addp/common/client"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
	"github.com/addp/transfer/internal/service"
	"github.com/google/uuid"
)

const schedulePollInterval = time.Second

// Scheduler 按 transfer.transfer_tasks.next_run_at 触发定时传输任务。
type Scheduler struct {
	taskRepo         *repository.TaskRepository
	executionService *service.ExecutionService
	claimGate        func() bool
	taskSubjects     *commonClient.SystemServiceClient

	// Owned by the single scheduler loop. Keep the due timestamp intact on
	// failures and bound each pass even when System cannot verify a whole page.
	after      *repository.DueSchedule
	cutoff     time.Time
	retryAfter map[uint]time.Time

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

func (s *Scheduler) SetTaskSubjectResolver(resolver *commonClient.SystemServiceClient) {
	s.taskSubjects = resolver
}

func (s *Scheduler) SetClaimGate(claimGate func() bool) {
	s.claimGate = claimGate
}

// NewScheduler 创建定时调度器。
func NewScheduler(taskRepo *repository.TaskRepository) *Scheduler {
	return &Scheduler{
		taskRepo:   taskRepo,
		retryAfter: make(map[uint]time.Time),
		stopCh:     make(chan struct{}),
	}
}

// SetExecutionService 设置执行服务（在创建后注入）。
func (s *Scheduler) SetExecutionService(executionService *service.ExecutionService) {
	s.executionService = executionService
}

// Start 启动调度器。
func (s *Scheduler) Start(ctx context.Context) error {
	if s == nil || s.taskRepo == nil {
		return nil
	}
	if err := s.ensureScheduledTaskNextRuns(ctx); err != nil {
		return fmt.Errorf("初始化定时任务 next_run_at 失败: %w", err)
	}

	s.wg.Add(1)
	go s.scheduledLoop(ctx)
	log.Println("✅ Transfer 定时调度器已启动")
	return nil
}

// Stop 停止调度器。
func (s *Scheduler) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
	s.wg.Wait()
	log.Println("🛑 Transfer 定时调度器已停止")
}

func (s *Scheduler) ensureScheduledTaskNextRuns(ctx context.Context) error {
	tasks, err := s.taskRepo.ListScheduledTasksMissingNextRun(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for i := range tasks {
		task := tasks[i]
		if !task.Enabled || task.Status == models.TaskStatusRunning || task.Schedule == "" || task.NextRunAt == nil || task.NextRunAt.After(now) {
			return nil
		}
		next, err := service.NextTransferRunAtForScheduler(task.Schedule, now)
		if err != nil {
			log.Printf("⚠️  计算定时任务下次执行时间失败 - TaskID: %d, Error: %v", task.ID, err)
			continue
		}
		if next == nil {
			continue
		}
		if err := s.taskRepo.InitializeNextRunAt(ctx, task, *next); err != nil {
			log.Printf("⚠️  初始化定时任务 next_run_at 失败 - TaskID: %d, Error: %v", task.ID, err)
		}
	}
	return nil
}

func (s *Scheduler) scheduledLoop(ctx context.Context) {
	defer s.wg.Done()

	s.runDueScheduledTasks(ctx)
	ticker := time.NewTicker(schedulePollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runDueScheduledTasks(ctx)
		}
	}
}

func (s *Scheduler) runDueScheduledTasks(ctx context.Context) {
	if s.claimGate != nil && !s.claimGate() {
		return
	}
	if s.executionService == nil {
		log.Println("⚠️  Transfer 定时调度器缺少 executionService")
		return
	}

	now := time.Now()
	const pageSize = 100
	if s.after == nil {
		s.cutoff = now
	}
	due, err := s.taskRepo.ListDueSchedules(ctx, s.cutoff, s.after, pageSize)
	if err != nil {
		log.Printf("查询到期定时任务失败: %v", err)
		return
	}
	for id, until := range s.retryAfter {
		if !until.After(now) {
			delete(s.retryAfter, id)
		}
	}
	for i, item := range due {
		if ctx.Err() != nil || (s.claimGate != nil && !s.claimGate()) {
			return
		}
		s.after = &due[i]
		if _, waiting := s.retryAfter[item.ID]; waiting {
			continue
		}
		if err := s.claimAndExecuteDueTask(ctx, item.ID, now); err != nil {
			s.retryAfter[item.ID] = time.Now().Add(10 * schedulePollInterval)
			log.Printf("触发定时任务失败 - TaskID: %d, Error: %v", item.ID, err)
		}
	}
	if len(due) < pageSize {
		s.after = nil
	}
}

func (s *Scheduler) claimAndExecuteDueTask(ctx context.Context, taskID uint, now time.Time) error {
	task, err := s.taskRepo.GetByID(taskID)
	if err != nil || task == nil {
		return err
	}
	if !task.Enabled || task.Status == models.TaskStatusRunning || task.Schedule == "" || task.NextRunAt == nil || task.NextRunAt.After(now) {
		return nil
	}
	next, err := service.NextTransferRunAtForScheduler(task.Schedule, now)
	if err != nil {
		return err
	}
	hash, err := task.DefinitionAuthorizationHash()
	if err != nil {
		return err
	}
	if s.taskSubjects == nil || task.AuthorizationSubjectID == nil || task.AuthorizationDefinitionHash == nil || *task.AuthorizationDefinitionHash != hash || task.AuthorizedAt == nil || task.AuthorizationPrincipalID == nil || task.AuthorizationMembershipID == nil || task.AuthorizationVersion == nil {
		return fmt.Errorf("scheduled task authorization is missing or stale")
	}
	subject, err := s.taskSubjects.WithTenantID(task.TenantID).ResolveTaskAuthorizationSubject(ctx, strconv.FormatInt(*task.AuthorizationSubjectID, 10), commonClient.TaskAuthorizationSubjectRequest{
		OwnerModule: "transfer", TaskType: "sync", TaskRef: task.ApplyIdentity, DefinitionHash: hash, AuthorizedAt: task.AuthorizedAt,
	})
	if err != nil {
		if errors.Is(err, commonClient.ErrTaskAuthorizationRevoked) && (s.claimGate == nil || s.claimGate()) {
			return s.taskRepo.StopRevokedSchedule(ctx, task, now)
		}
		return fmt.Errorf("scheduled task authorization resolution failed")
	}
	if subject.TenantID != strconv.FormatUint(uint64(task.TenantID), 10) || subject.PrincipalID != strconv.FormatInt(*task.AuthorizationPrincipalID, 10) || subject.TenantMembershipID != strconv.FormatInt(*task.AuthorizationMembershipID, 10) || subject.AuthorizationVersion != strconv.FormatInt(*task.AuthorizationVersion, 10) || !subject.AuthorizedAt.Equal(*task.AuthorizedAt) {
		return fmt.Errorf("scheduled task authorization origin mismatch")
	}
	executionVersion, err := strconv.ParseInt(subject.ExecutionAuthorizationVersion, 10, 64)
	if err != nil {
		return err
	}
	executionID := uuid.New().String()
	taskName := task.Name
	execution := &commonExecution.TaskExecution{
		TenantID: int(task.TenantID), ExecutionID: executionID, Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleTransfer,
		SourceTaskID: commonExecution.NewSourceTaskIDFromUint(task.ID), SourceTaskName: &taskName,
		Status: commonExecution.ExecutionStatusPending, TriggerType: commonExecution.TriggerTypeScheduled,
		ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
		ExecutionConfig:   task.Config, CreatedAt: now, UpdatedAt: now,
	}
	by := int(*task.AuthorizationPrincipalID)
	origin := commonExecution.TaskExecution{TenantID: int(task.TenantID), TriggeredBy: &by, ActorPrincipalID: task.AuthorizationPrincipalID, ActorTenantMembershipID: task.AuthorizationMembershipID, IssuedAuthorizationVersion: &executionVersion}
	if err := commonExecution.CopyActorOrigin(execution, &origin); err != nil {
		return err
	}
	if s.claimGate != nil && !s.claimGate() {
		return nil
	}
	claimed, _, err := s.taskRepo.ClaimDueScheduledExecution(ctx, task, executionVersion, now, next, execution, service.IncrementalSourceIdentityForTask(task))
	if err != nil || claimed == nil {
		return err
	}

	log.Printf("✅ 定时任务已创建 pending execution - TaskID: %d, ExecutionID: %d", claimed.ID, execution.ID)
	return nil
}
