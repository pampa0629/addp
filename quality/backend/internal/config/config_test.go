package config

import (
	"testing"
	"time"
)

func TestLoadConfigReadsQualityCheckTimeout(t *testing.T) {
	t.Setenv("QUALITY_CHECK_TIMEOUT", "45s")
	t.Setenv("QUALITY_WORKER_CONCURRENCY", "7")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.CheckTimeout != 45*time.Second {
		t.Fatalf("CheckTimeout = %v, want 45s", cfg.CheckTimeout)
	}
	if cfg.WorkerConcurrency != 7 {
		t.Fatalf("WorkerConcurrency = %d, want 7", cfg.WorkerConcurrency)
	}
}

func TestLoadConfigRejectsNonPositiveQualityCheckTimeout(t *testing.T) {
	t.Setenv("QUALITY_CHECK_TIMEOUT", "0s")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("LoadConfig unexpectedly accepted zero QUALITY_CHECK_TIMEOUT")
	}
}

func TestLoadConfigRejectsNonPositiveWorkerConcurrency(t *testing.T) {
	t.Setenv("QUALITY_WORKER_CONCURRENCY", "0")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("LoadConfig unexpectedly accepted zero QUALITY_WORKER_CONCURRENCY")
	}
}

func TestWorkerLeaseIndependentOfCheckTimeout(t *testing.T) {
	t.Setenv("QUALITY_CHECK_TIMEOUT", "")
	t.Setenv("QUALITY_WORKER_LEASE_DURATION", "")
	t.Setenv("QUALITY_WORKER_POLL_INTERVAL", "")
	check := func(timeout, lease, poll time.Duration) {
		t.Helper()
		c, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if c.CheckTimeout != timeout || c.WorkerLease != lease || c.WorkerPoll != poll {
			t.Fatalf("timeout, lease, poll = %v, %v, %v; want %v, %v, %v", c.CheckTimeout, c.WorkerLease, c.WorkerPoll, timeout, lease, poll)
		}
	}
	check(30*time.Minute, 30*time.Second, 500*time.Millisecond)
	t.Setenv("QUALITY_CHECK_TIMEOUT", "1h")
	check(time.Hour, 30*time.Second, 500*time.Millisecond)
	t.Setenv("QUALITY_WORKER_LEASE_DURATION", "2m")
	t.Setenv("QUALITY_WORKER_POLL_INTERVAL", "1s")
	check(time.Hour, 2*time.Minute, time.Second)
	t.Setenv("QUALITY_WORKER_POLL_INTERVAL", "2m")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("accepted a poll interval equal to the lease")
	}
}
