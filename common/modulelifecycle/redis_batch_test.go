package modulelifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/logger"
	"github.com/addp/common/middleware/requestid"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// Hold the first successful reply after the client has read it, while Redis
// can already reject a new request. A singleflight around Ping fails here.
type holdPong struct {
	held              atomic.Bool
	received, release chan struct{}
}

func (h *holdPong) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *holdPong) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *holdPong) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err == nil && cmd.Name() == "ping" && h.held.CompareAndSwap(false, true) {
			close(h.received)
			<-h.release
		}
		return err
	}
}

func TestRedisBatchSealsBeforePing(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	defer client.Close()
	hook := &holdPong{received: make(chan struct{}), release: make(chan struct{})}
	client.AddHook(hook)
	release := sync.OnceFunc(func() { close(hook.release) })
	defer release()

	// Model one already active probe. Join deterministically before dispatch.
	g := &redisReadiness{client: client, directLimit: 1, active: 1}
	batch, start := g.join("first")
	other, extra := g.join("other")
	if !start || extra || batch == nil || batch != other {
		t.Fatal("expected one pending Ping")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	go g.dispatch(batch, deadline)
	select {
	case <-hook.received:
	case <-ctx.Done():
		t.Fatal("first Ping did not reach reply hook")
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if got := batch.wait(canceled, time.Now()); got.Status != CheckNotReady {
		t.Fatal(got)
	}
	before := server.CommandCount()
	server.RequireAuth("changed")
	if got := g.check(ctx); got.Status != CheckNotReady || got.ErrorCode != "redis_unavailable" || ctx.Err() != nil {
		t.Fatal("late check", got, ctx.Err())
	}
	if server.CommandCount() != before+1 {
		t.Fatal("late request did not issue a fresh Ping")
	}
	release()
	if got := other.wait(ctx, time.Now()); got.Status != CheckReady {
		t.Fatal("canceled caller affected another request", got)
	}
	if got := batch.wait(canceled, time.Now()); got.Status != CheckNotReady {
		t.Fatal("completed batch ignored cancellation", got)
	}
	if got := g.check(ctx); got.Status != CheckNotReady {
		t.Fatal("reused a completed Ping", got)
	}
	server.RequireAuth("")
	if got := g.check(ctx); got.Status != CheckReady {
		t.Fatal("failed to recover", got)
	}
}

func TestRedisBatchSharesFailureAndHonorsDeadline(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	defer client.Close()
	g := &redisReadiness{client: client, directLimit: 1}
	if got := g.check(t.Context()); got.Status != CheckReady {
		t.Fatal(got)
	}
	g.active = 1
	var output bytes.Buffer
	logger.Init(logger.Options{Writer: &output})
	t.Cleanup(func() { logger.Init(logger.Options{}) })
	before := server.CommandCount()
	server.RequireAuth("changed")
	first, _ := g.join("first")
	second, _ := g.join("second")
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if got := first.wait(expired, time.Now()); got.Status != CheckNotReady {
		t.Fatal(got)
	}
	g.dispatch(first, time.Now().Add(time.Second))
	for id, b := range map[string]*redisBatch{"first": first, "second": second} {
		if b != first {
			t.Fatal("did not share pending check")
		}
		ctx := context.WithValue(t.Context(), requestid.RequestIDKey, id)
		if got := b.wait(ctx, time.Now()); got.Status != CheckNotReady || got.ErrorCode != "redis_unavailable" {
			t.Fatal(got)
		}
	}
	if server.CommandCount() != before+1 {
		t.Fatal("expected one Ping for both callers")
	}
	pings, waits := 0, 0
	for _, line := range bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n")) {
		var record map[string]any
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		switch record["event"] {
		case "infra.redis.ping":
			if record["request_id"] != "first" {
				t.Fatal(record)
			}
			pings++
		case "infra.redis.ping_wait":
			if record["ping_request_id"] != "first" || record["status"] != string(CheckNotReady) {
				t.Fatal(record)
			}
			waits++
		}
	}
	if pings != 1 || waits != 3 {
		t.Fatal("expected one physical Ping and three wait outcomes", output.String())
	}
}

func TestRedisReadinessBatchesOnlyAboveDirectLimit(t *testing.T) {
	g := &redisReadiness{directLimit: 2}
	for range 2 {
		if batch, start := g.join("direct"); batch != nil || start {
			t.Fatal("unexpected batching at low concurrency")
		}
	}
	first, start := g.join("batch")
	other, extra := g.join("other")
	if first == nil || !start || first != other || extra || g.active != 3 {
		t.Fatal("expected one pending probe above threshold")
	}
}
