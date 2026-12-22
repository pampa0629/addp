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
		err := client.Ping(check).Err()
		if elapsed := time.Since(started); err != nil || elapsed >= 100*time.Millisecond {
			// These counters cover all users of this client during the check.
			after := client.PoolStats()
			logger.L().InfoContext(ctx, "Redis readiness Ping", "event", "infra.redis.ping",
				"request_id", requestid.FromContext(ctx), "started_unix_ms", started.UnixMilli(),
				"elapsed_ms", float64(elapsed)/float64(time.Millisecond), "result", pingResult(err),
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
