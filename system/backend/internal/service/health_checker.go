package service

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/addp/common/logger"
)

const (
	startupCheckRetryWindow    = 60 * time.Second
	startupCheckRetryInterval  = 2 * time.Second
	DefaultHealthCheckInterval = 30 * time.Second
)

// HealthChecker 资源健康检查器
// 负责在 System 启动时及运行期间检测所有资源的最近连通性
type HealthChecker struct {
	resourceService *EngineService
	log             *slog.Logger
	retryWindow     time.Duration
	retryInterval   time.Duration
}

// NewHealthChecker 创建健康检查器
func NewHealthChecker(resourceService *EngineService) *HealthChecker {
	return &HealthChecker{
		resourceService: resourceService,
		log:             logger.With("component", "health_checker"),
		retryWindow:     startupCheckRetryWindow,
		retryInterval:   startupCheckRetryInterval,
	}
}

// CheckAllResourcesOnStartup 启动时检测所有资源健康状态
// 并发检测，限制并发数为10，避免同时检测过多资源导致资源耗尽
func (h *HealthChecker) CheckAllResourcesOnStartup() {
	h.checkAllResources(context.Background(), nil)
}

// Run performs the bounded startup check and then periodically refreshes the
// observation cache. A failed instance never blocks other instances or System
// readiness, and a runtime started later can recover on a subsequent pass.
func (h *HealthChecker) Run(ctx context.Context, interval time.Duration) {
	if ctx == nil {
		ctx = context.Background()
	}
	if interval <= 0 {
		interval = DefaultHealthCheckInterval
	}

	previous := h.checkAllResources(ctx, nil)
	// Start half a period early so even the last slot meets the original
	// deadline. Reserve the rest of each round for slow probes and reconciliation.
	first := time.Now().Add(interval / 2)
	if !waitUntilProbe(ctx, first) {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for start := first; ; {
		previous = h.checkAllResources(ctx, &probeRound{start, interval, previous})
		select {
		case <-ctx.Done():
			return
		case start = <-ticker.C:
		}
	}
}

type probeRound struct {
	start    time.Time
	interval time.Duration
	previous []uint // ListHealthCheckIDs returns IDs in ascending order.
}

// Keep each ID on its own tick-relative phase, independent of list changes.
// Newly active engines need an immediate observation as they may have been
// added just after the last snapshot. Retain the regular phase thereafter.
func (r *probeRound) schedule(id uint) (time.Time, bool) {
	due := r.start.Add((r.interval / 20) * time.Duration(id%10))
	_, known := slices.BinarySearch(r.previous, id)
	return due, !known && due.After(r.start)
}

func (r *probeRound) probe(ctx context.Context, id uint, check func() bool) bool {
	due, firstSeen := r.schedule(id)
	if firstSeen && time.Now().Before(due) {
		online := check()
		if !time.Now().Before(due) {
			return online
		}
	}
	return waitUntilProbe(ctx, due) && check()
}

func waitUntilProbe(ctx context.Context, at time.Time) bool {
	if delay := time.Until(at); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
		}
	}
	return ctx.Err() == nil
}

func (h *HealthChecker) checkAllResources(ctx context.Context, round *probeRound) []uint {
	retryOffline := round == nil
	h.log.Info("开始检测所有资源健康状态...",
		"retry_window", h.retryWindow,
		"retry_interval", h.retryInterval,
		"retry_offline", retryOffline)

	// 获取所有资源列表
	ids, err := h.resourceService.repo.ListHealthCheckIDs(ctx)
	if err != nil {
		h.log.Error("获取引擎列表失败", "error", err)
		if round != nil {
			return round.previous
		}
		return nil
	}

	if len(ids) == 0 {
		h.log.Info("没有资源需要检测")
		return nil
	}

	// 并发检测，限制并发数为10
	semaphore := make(chan struct{}, 10)
	var wg sync.WaitGroup
	var onlineCount atomic.Int32
	var offlineCount atomic.Int32

	var reconcile atomic.Bool
	for _, id := range ids {
		wg.Add(1)

		go func(engineID uint) {
			defer wg.Done()

			// 信号量只包围实际探测，不包围重试等待，避免前面的慢资源阻塞后续资源首次检测。
			check := func() bool {
				select {
				case semaphore <- struct{}{}:
				case <-ctx.Done():
					return false
				}
				defer func() { <-semaphore }()
				if ctx.Err() != nil {
					return false
				}
				if retryOffline {
					// Startup retries can span a full minute. Do not hold a ready runtime behind them.
					return h.resourceService.CheckAndUpdateConnectionStatus(engineID)
				}
				online, runtimeOnline := h.resourceService.probeAndRecordConnection(engineID, false)
				if runtimeOnline {
					reconcile.Store(true)
				}
				return online
			}

			var online bool
			if round == nil {
				online = check()
			} else {
				online = round.probe(ctx, engineID, check)
			}
			if online {
				onlineCount.Add(1)
				return
			}

			if !retryOffline || ctx.Err() != nil {
				offlineCount.Add(1)
				return
			}
			// unknown 不是连通失败（例如 api.* 资源不支持自动检测），不进入重试窗口。
			current, err := h.resourceService.repo.GetByID(engineID)
			if err != nil || !strings.EqualFold(strings.TrimSpace(current.ConnectionStatus), "offline") {
				offlineCount.Add(1)
				return
			}

			if retryConnectionCheckContext(ctx, check, h.retryWindow, h.retryInterval) {
				onlineCount.Add(1)
			} else {
				offlineCount.Add(1)
			}
		}(id)
	}

	wg.Wait()
	if ctx.Err() != nil {
		return nil
	}
	// Every runtime reconciles the same workspace set. Use this round's final observations once.
	if reconcile.Load() {
		if err := h.resourceService.reconcileSpatialWorkspaceRuntimeBindings(ctx); err != nil {
			h.log.Error("协调空间工作区绑定失败", "error", err)
		}
	}
	h.log.Info("资源健康检测完成",
		"total", len(ids),
		"online", onlineCount.Load(),
		"offline", offlineCount.Load())
	return ids
}

// retryConnectionCheck retries a transiently failed probe within a bounded startup window.
// The first probe is performed by the caller so that only an offline result enters this path.
func retryConnectionCheck(probe func() bool, retryWindow, retryInterval time.Duration) bool {
	return retryConnectionCheckContext(context.Background(), probe, retryWindow, retryInterval)
}

func retryConnectionCheckContext(ctx context.Context, probe func() bool, retryWindow, retryInterval time.Duration) bool {
	if probe == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if retryWindow <= 0 {
		return probe()
	}
	if retryInterval <= 0 {
		retryInterval = time.Millisecond
	}

	deadline := time.Now().Add(retryWindow)
	for {
		if probe() {
			return true
		}

		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false
		}
		if retryInterval > remaining {
			retryInterval = remaining
		}
		timer := time.NewTimer(retryInterval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return false
		case <-timer.C:
		}
	}
}
