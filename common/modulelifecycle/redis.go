package modulelifecycle

import (
	"context"
	"errors"
	"net"
	"runtime"
	"sync"
	"time"

	"github.com/addp/common/logger"
	"github.com/addp/common/middleware/requestid"
	"github.com/redis/go-redis/v9"
)

// go-redis v9.17 serializes a StatusCmd via Args after checkout, connection
// initialization and setting the write deadline. This is not pure pool wait.
type readinessPing struct {
	*redis.StatusCmd
	encoding time.Time
}

func (p *readinessPing) Args() []any {
	p.encoding = time.Now()
	return p.StatusCmd.Args()
}

func pingStage(err error, encoded bool) string {
	if errors.Is(err, redis.ErrPoolTimeout) {
		return "pool"
	}
	var op *net.OpError
	if errors.As(err, &op) {
		switch op.Op {
		case "dial", "read", "write":
			return op.Op
		}
	}
	if !encoded {
		return "acquire"
	}
	if err != nil {
		return "command"
	}
	return "complete"
}

// RedisCheck observes connectivity using the same client as actual operations.
// Successful Ping never substitutes for the operation's command/ACL checks.
func RedisCheck(client *redis.Client) CheckFunc {
	if client == nil {
		return func(context.Context) CheckResult { return redisUnavailable() }
	}
	// When the pool can accommodate all concurrent probes, dispatching
	// another goroutine can delay a burst without relieving contention.
	gate := &redisReadiness{client: client, directLimit: client.Options().PoolSize}
	return gate.check
}

func redisUnavailable() CheckResult {
	return CheckResult{Name: "redis", Status: CheckNotReady, ErrorCode: "redis_unavailable"}
}

type redisReadiness struct {
	client      *redis.Client
	mu          sync.Mutex
	active      int
	directLimit int
	pending     *redisBatch
}

type redisBatch struct {
	id     string
	done   chan struct{}
	result CheckResult
}

func (g *redisReadiness) check(ctx context.Context) CheckResult {
	if ctx.Err() != nil {
		return redisUnavailable()
	}
	started := time.Now()
	deadline := started.Add(time.Second)
	check, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	batch, start := g.join(requestid.FromContext(ctx))
	if batch == nil {
		return g.ping(check)
	}
	if start {
		go g.dispatch(batch, deadline)
	}
	return batch.wait(check, started)
}

// Count physical probes, including the pending batch. This is a scheduling
// threshold only, not a reservation or a limit on the pool.
func (g *redisReadiness) join(id string) (*redisBatch, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending != nil {
		return g.pending, false
	}
	g.active++
	if g.active <= g.directLimit {
		return nil, false
	}
	g.pending = &redisBatch{id: id, done: make(chan struct{})}
	return g.pending, true
}

func (b *redisBatch) wait(ctx context.Context, started time.Time) CheckResult {
	result := redisUnavailable()
	select {
	case <-ctx.Done():
	case <-b.done:
		if ctx.Err() == nil {
			result = b.result
		}
	}
	if elapsed := time.Since(started); result.Status != CheckReady || elapsed >= 100*time.Millisecond {
		logger.L().InfoContext(ctx, "Redis readiness wait", "event", "infra.redis.ping_wait",
			"request_id", requestid.FromContext(ctx), "ping_request_id", b.id,
			"started_unix_ms", started.UnixMilli(), "elapsed_ms", float64(elapsed)/float64(time.Millisecond),
			"status", result.Status, "canceled", ctx.Err() != nil)
	}
	return result
}

func (g *redisReadiness) dispatch(batch *redisBatch, deadline time.Time) {
	// Give runnable callers one chance to join, without a timer. Seal BEFORE
	// sending: a late arrival must never reuse an already received PONG.
	runtime.Gosched()
	g.mu.Lock()
	g.pending = nil
	g.mu.Unlock()

	// Only the diagnostic ID is shared. No caller owns another's deadline.
	ctx, cancel := context.WithDeadline(context.WithValue(context.Background(), requestid.RequestIDKey, batch.id), deadline)
	defer cancel()
	batch.result = g.ping(ctx)
	close(batch.done)
}

func (g *redisReadiness) ping(ctx context.Context) CheckResult {
	defer func() {
		g.mu.Lock()
		g.active--
		g.mu.Unlock()
	}()
	client := g.client
	before := client.PoolStats()
	started := time.Now()
	ping := &readinessPing{StatusCmd: redis.NewStatusCmd(ctx, "ping")}
	err := client.Process(ctx, ping)
	if err == nil {
		err = ctx.Err()
	}
	if elapsed := time.Since(started); err != nil || elapsed >= 100*time.Millisecond {
		// These counters cover all users of this client during the check.
		after := client.PoolStats()
		acquire := elapsed
		var commandMS any
		if !ping.encoding.IsZero() {
			acquire = ping.encoding.Sub(started)
			commandMS = float64(elapsed-acquire) / float64(time.Millisecond)
		}
		logger.L().InfoContext(ctx, "Redis readiness Ping", "event", "infra.redis.ping",
			"request_id", requestid.FromContext(ctx), "started_unix_ms", started.UnixMilli(),
			"elapsed_ms", float64(elapsed)/float64(time.Millisecond), "result", pingResult(err),
			"stage", pingStage(err, !ping.encoding.IsZero()), "acquire_ms", float64(acquire)/float64(time.Millisecond),
			"command_ms", commandMS,
			"pool_wait_count_delta", after.WaitCount-before.WaitCount,
			"pool_wait_duration_delta_ms", float64(after.WaitDurationNs-before.WaitDurationNs)/float64(time.Millisecond),
			"pool_timeouts_delta", after.Timeouts-before.Timeouts, "pool_misses_delta", after.Misses-before.Misses,
			"pool_total", after.TotalConns, "pool_idle", after.IdleConns)
	}
	if err != nil {
		return redisUnavailable()
	}
	return CheckResult{Name: "redis", Status: CheckReady}
}

func pingResult(err error) string {
	var networkError net.Error
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, redis.ErrPoolTimeout):
		return "pool_timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.As(err, &networkError) && networkError.Timeout():
		return "io_timeout"
	default:
		return "unavailable"
	}
}
