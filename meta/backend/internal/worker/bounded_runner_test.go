package worker

import (
	"context"
	"testing"
	"time"
)

func TestDrainStopsOnFatalAndDeadline(t *testing.T) {
	runtime, fatal := context.WithCancel(t.Context())
	defer fatal()
	claims, stop := context.WithCancel(runtime)
	active, finish := drainContext(runtime, claims, time.Minute)
	defer finish()
	stop()
	if active.Err() != nil {
		t.Fatal("signal cancelled in-flight lease")
	}
	timeout, cancel := drainContext(runtime, claims, 10*time.Millisecond)
	defer cancel()
	select {
	case <-timeout.Done():
	case <-time.After(time.Second):
		t.Fatal("drain did not expire")
	}
	fatal()
	if active.Err() == nil {
		t.Fatal("ignored fatal registration failure")
	}
}
