package modulelifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/config"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/logger"
	"github.com/alicebob/miniredis/v2"
	redisserver "github.com/alicebob/miniredis/v2/server"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func TestRedisReadinessUsesInjectedClientAndRecovers(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	defer client.Close()
	check := RedisCheck(client)
	if got := check(t.Context()); got.Status != CheckReady {
		t.Fatal(got)
	}
	server.RequireAuth("changed")
	got := check(t.Context())
	if got.Status != CheckNotReady || got.Name != "redis" || got.ErrorCode != "redis_unavailable" {
		t.Fatal(got)
	}
	server.RequireAuth("")
	if got := check(t.Context()); got.Status != CheckReady {
		t.Fatal("same client did not recover", got)
	}
	if got := RedisCheck(nil)(t.Context()); got.Status != CheckNotReady {
		t.Fatal(got)
	}
}

func TestRedisPingDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{nil, "ok"}, {context.Canceled, "canceled"}, {context.DeadlineExceeded, "deadline"},
		{fmt.Errorf("wrapped: %w", redis.ErrPoolTimeout), "pool_timeout"},
		{&net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}, "io_timeout"},
		{errors.New("sensitive"), "unavailable"},
	} {
		if got := pingResult(tc.err); got != tc.want {
			t.Errorf("%v: %q", tc.err, got)
		}
	}
	var output bytes.Buffer
	logger.Init(logger.Options{Writer: &output})
	t.Cleanup(func() { logger.Init(logger.Options{}) })
	server := miniredis.RunT(t)
	server.RequireAuth("private-fixture")
	client, err := bootstrap.OpenRequiredRedis(t.Context(), config.RedisConfig{Host: server.Host(), Port: server.Port(), Password: "private-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	controller := NewStandalone("redis-gate", RedisCheck(client))
	router := NewRouter()
	router.Use(controller.RequireReady())
	calls := 0
	router.GET("/business", func(c *gin.Context) { calls++; c.Status(204) })
	request := func(want int) string {
		t.Helper()
		output.Reset()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/business", nil))
		if w.Code != want {
			t.Fatal(w.Code)
		}
		return w.Header().Get("X-Request-ID")
	}
	// The slow success is still forwarded once; the check adds no second Ping.
	server.Server().SetPreHook(func(_ *redisserver.Peer, cmd string, _ ...string) bool {
		if strings.EqualFold(cmd, "ping") {
			time.Sleep(150 * time.Millisecond)
		}
		return false
	})
	request(204)
	var pingOK, readOK bool
	for _, line := range bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n")) {
		var r map[string]any
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatal(err)
		}
		switch r["event"] {
		case "infra.redis.ping":
			pingOK = r["stage"] == "complete" && r["result"] == "ok" && r["command_ms"].(float64) >= 100
		case "infra.redis.transport":
			readOK = r["op"] == "read" && r["result"] == "ok" && r["elapsed_ms"].(float64) >= 100 && r["request_id"] == nil
		}
	}
	if !pingOK || !readOK || strings.Contains(output.String(), "private-fixture") || strings.Contains(output.String(), server.Addr()) {
		t.Fatal("missing slow Ping or exposed transport data")
	}
	server.SetError("ERR private-upstream-content")
	id := request(503)
	if id == "" || calls != 1 || strings.Contains(output.String(), "private-upstream-content") || strings.Contains(output.String(), server.Addr()) {
		t.Fatal(output.String())
	}
	var events int
	for _, line := range bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n")) {
		var record map[string]any
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		if record["event"] == "infra.redis.ping" {
			events++
			if record["request_id"] != id || record["stage"] != "command" || record["result"] != "unavailable" || record["pool_wait_count_delta"] == nil || record["started_unix_ms"] == nil || record["elapsed_ms"] == nil {
				t.Fatal(record)
			}
		}
	}
	if events != 1 {
		t.Fatal(output.String())
	}
	server.SetError("")
	before := server.CommandCount()
	request(204)
	if calls != 2 || server.CommandCount() != before+1 {
		t.Fatal(calls, server.CommandCount()-before)
	}
}

func TestRedisPingPoolAndReplyBoundaries(t *testing.T) {
	var out bytes.Buffer
	logger.Init(logger.Options{Writer: &out})
	t.Cleanup(func() { logger.Init(logger.Options{}) })
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), PoolSize: 1, PoolTimeout: 30 * time.Millisecond, MaxRetries: -1, ContextTimeoutEnabled: true})
	defer client.Close()
	check := RedisCheck(client)
	expect := func(ctx context.Context, result, stage string, encoded bool) {
		t.Helper()
		out.Reset()
		if check(ctx).Status != CheckNotReady {
			t.Fatal("unexpected readiness")
		}
		var e map[string]any
		if err := json.Unmarshal(out.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		if e["result"] != result || e["stage"] != stage || (e["command_ms"] != nil) != encoded || e["acquire_ms"] == nil {
			t.Fatal(e)
		}
		elapsed := e["acquire_ms"].(float64)
		if encoded {
			elapsed += e["command_ms"].(float64)
		}
		if math.Abs(elapsed-e["elapsed_ms"].(float64)) > 0.001 {
			t.Fatal(e)
		}
	}
	held := client.Conn()
	if err := held.Ping(t.Context()).Err(); err != nil {
		_ = held.Close()
		t.Fatal(err)
	}
	before := server.CommandCount()
	expect(t.Context(), "pool_timeout", "pool", false)
	if server.CommandCount() != before {
		t.Fatal("command sent while pool exhausted")
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	server.Server().SetPreHook(func(_ *redisserver.Peer, cmd string, _ ...string) bool {
		if strings.EqualFold(cmd, "ping") {
			time.Sleep(180 * time.Millisecond)
		}
		return false
	})
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer cancel()
	expect(ctx, "io_timeout", "read", true)
}

func TestRedisPingNetworkStage(t *testing.T) {
	for _, op := range []string{"dial", "read", "write"} {
		err := fmt.Errorf("wrapped: %w", &net.OpError{Op: op, Err: os.ErrDeadlineExceeded})
		if got := pingStage(err, op != "dial"); got != op {
			t.Fatal(got)
		}
	}
	if got := pingStage(context.Canceled, false); got != "acquire" {
		t.Fatal(got)
	}
}
