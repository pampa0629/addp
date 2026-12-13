package service

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func TestSchedulerDoesNotClaimWhenRegistrationGateIsClosed(t *testing.T) {
	gateChecked := false
	scheduler := &Scheduler{claimGate: func() bool {
		gateChecked = true
		return false
	}}
	scheduler.runDue(context.Background())
	if !gateChecked {
		t.Fatal("registration gate was not checked")
	}
}

func TestSchedulerRuntimeStopPreventsPollingAndLogsOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var logs bytes.Buffer
	scheduler := &Scheduler{
		log: slog.New(slog.NewTextHandler(&logs, nil)),
		claimGate: func() bool {
			t.Error("scheduler polled after cancellation")
			return false
		},
	}
	scheduler.wg.Add(1)
	go scheduler.scheduledLoop(ctx)
	scheduler.Wait()
	scheduler.Wait()
	if strings.Count(logs.String(), "orchestrator scheduler stopped") != 1 {
		t.Fatalf("shutdown log: %s", logs.String())
	}
}
