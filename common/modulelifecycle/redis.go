package modulelifecycle

import (
	"context"
	"errors"
	"net"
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
	return func(ctx context.Context) CheckResult {
		result := CheckResult{Name: "redis", Status: CheckNotReady, ErrorCode: "redis_unavailable"}
		if client == nil {
			return result
		}
		before := client.PoolStats()
		check, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		started := time.Now()
		ping := &readinessPing{StatusCmd: redis.NewStatusCmd(check, "ping")}
		err := client.Process(check, ping)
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
			return result
		}
		return CheckResult{Name: "redis", Status: CheckReady}
	}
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
