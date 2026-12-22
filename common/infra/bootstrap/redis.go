package bootstrap

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/config"
	"github.com/addp/common/logger"
	"github.com/redis/go-redis/v9"
)

// OpenRequiredRedis binds one deployment endpoint for the lifetime of a process.
// The caller owns Close. No client is returned when authentication or Ping fails.
func OpenRequiredRedis(ctx context.Context, cfg config.RedisConfig) (*redis.Client, error) {
	port, err := strconv.Atoi(cfg.Port)
	if strings.TrimSpace(cfg.Host) == "" || cfg.Password == "" || err != nil || port < 1 || port > 65535 || cfg.DB < 0 {
		return nil, errors.New("invalid required Redis configuration")
	}
	opt := &redis.Options{
		Addr: net.JoinHostPort(cfg.Host, cfg.Port), Password: cfg.Password, DB: cfg.DB,
		DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second,
		ContextTimeoutEnabled: true, MaxRetries: -1,
	}
	opt.Dialer = observeRedisDial(redis.NewDialer(opt))
	client := redis.NewClient(opt)
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := client.Ping(check).Err(); err != nil {
		_ = client.Close()
		return nil, errors.New("required Redis unavailable")
	}
	return client, nil
}

// go-redis dials asynchronously and pooled socket operations have no command
// context. Keep their timings independent of request IDs, including on failure.
func observeRedisDial(dial redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		start := time.Now()
		conn, err := dial(ctx, network, addr)
		observeRedisIO("dial", start, err)
		// Preserve syscall.Conn for go-redis's stale socket check.
		if tcp, ok := conn.(*net.TCPConn); ok && err == nil {
			return &redisSocket{tcp}, nil
		}
		return conn, err
	}
}

type redisSocket struct {
	*net.TCPConn
}

func (c *redisSocket) Read(b []byte) (int, error) {
	start := time.Now()
	n, err := c.TCPConn.Read(b)
	observeRedisIO("read", start, err)
	return n, err
}

func (c *redisSocket) Write(b []byte) (int, error) {
	start := time.Now()
	n, err := c.TCPConn.Write(b)
	observeRedisIO("write", start, err)
	return n, err
}

func observeRedisIO(op string, start time.Time, err error) {
	elapsed := time.Since(start)
	if err == nil && elapsed < 100*time.Millisecond {
		return
	}
	result := "ok"
	if err != nil {
		result = "error"
		var networkError net.Error
		if errors.As(err, &networkError) && networkError.Timeout() {
			result = "timeout"
		}
	}
	logger.L().Info("Redis transport timing", "event", "infra.redis.transport", "op", op,
		"started_unix_ms", start.UnixMilli(), "elapsed_ms", float64(elapsed)/float64(time.Millisecond), "result", result)
}
