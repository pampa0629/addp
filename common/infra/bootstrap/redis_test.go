package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/addp/common/config"
	"github.com/addp/common/logger"
	"github.com/alicebob/miniredis/v2"
)

func TestRequiredRedisConfigurationAndAuthentication(t *testing.T) {
	for _, cfg := range []config.RedisConfig{{}, {Host: "127.0.0.1", Port: "bad"}, {Host: "127.0.0.1", Port: "0"}, {Host: "127.0.0.1", Port: "6379", DB: -1}} {
		if client, err := OpenRequiredRedis(t.Context(), cfg); err == nil || client != nil {
			t.Fatal("invalid config returned client")
		}
	}
	server := miniredis.RunT(t)
	server.RequireAuth("secret")
	cfg := config.RedisConfig{Host: server.Host(), Port: server.Port(), Password: "wrong"}
	if client, err := OpenRequiredRedis(t.Context(), cfg); err == nil || client != nil {
		t.Fatal("wrong authentication accepted")
	}
	cfg.Password = "secret"
	client, err := OpenRequiredRedis(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	started := time.Now()
	if c, err := OpenRequiredRedis(ctx, cfg); err == nil || c != nil || time.Since(started) > time.Second {
		t.Fatal("cancelled startup accepted or exceeded bound")
	}
}

func TestRequiredRedisRespectsCallerDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan struct{})
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		<-done
	}()
	defer close(done)
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	started := time.Now()
	client, err := OpenRequiredRedis(ctx, config.RedisConfig{Host: host, Port: port, Password: "fixture"})
	if err == nil || client != nil || time.Since(started) > time.Second {
		t.Fatal("startup ignored caller deadline")
	}
}

func TestRedisTransportTimings(t *testing.T) {
	var out bytes.Buffer
	logger.Init(logger.Options{Writer: &out})
	t.Cleanup(func() { logger.Init(logger.Options{}) })
	readEvent := func(op, result string) {
		t.Helper()
		var event map[string]any
		if err := json.Unmarshal(out.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
		if event["event"] != "infra.redis.transport" || event["op"] != op || event["result"] != result ||
			event["elapsed_ms"] == nil || event["started_unix_ms"] == nil || event["request_id"] != nil ||
			strings.Contains(out.String(), "private") || strings.Contains(out.String(), "127.0.0.1") {
			t.Fatal("unexpected transport fields")
		}
		out.Reset()
	}
	observeRedisIO("write", time.Now(), nil)
	if out.Len() != 0 {
		t.Fatal("fast success logged")
	}
	want := errors.New("private")
	_, err := observeRedisDial(func(context.Context, string, string) (net.Conn, error) {
		return nil, want
	})(t.Context(), "tcp", "private")
	if err != want {
		t.Fatal("dial error changed")
	}
	readEvent("dial", "error")

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	dial := observeRedisDial(func(ctx context.Context, network, addr string) (net.Conn, error) {
		time.Sleep(105 * time.Millisecond)
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	})
	conn, err := dial(t.Context(), "tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	readEvent("dial", "ok")
	if _, ok := conn.(syscall.Conn); !ok {
		t.Fatal("lost socket health check")
	}
	if err := conn.SetDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("private")); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
	readEvent("write", "timeout")
	if _, err := conn.Read(make([]byte, 8)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
	readEvent("read", "timeout")
}
