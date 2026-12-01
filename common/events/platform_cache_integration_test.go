package events

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/addp/common/infra/redistest"
	"github.com/stretchr/testify/require"
)

// Exercise the same publishers and subscribers used by System, Meta and Manager.
func TestPlatformCacheNotificationsAgainstRedis(t *testing.T) {
	cfg := redistest.Config(t)
	publisher := redistest.Open(t, cfg)
	subscriber := redistest.Open(t, cfg)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	engineEvents := make(chan EngineChangeEvent, 2)
	scanEvents := make(chan ScanCompletedEvent, 1)
	engine := NewEngineEventSubscriber(subscriber, func(event EngineChangeEvent) error {
		engineEvents <- event
		return nil
	}, nil)
	scan := NewScanEventSubscriber(subscriber, func(event ScanCompletedEvent) error {
		scanEvents <- event
		return nil
	}, nil)
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		if err := engine.Start(); err != nil {
			t.Errorf("engine subscriber: %v", err)
		}
	}()
	go func() {
		defer workers.Done()
		scan.Start()
	}()
	defer func() {
		engine.Stop()
		scan.Stop()
		workers.Wait()
	}()

	channels := []string{ChannelEngineChanged, ChannelEngineDeleted, ChannelScanCompleted}
	require.Eventually(t, func() bool {
		counts, err := publisher.PubSubNumSub(ctx, channels...).Result()
		return err == nil && counts[ChannelEngineChanged] == 1 && counts[ChannelEngineDeleted] == 1 && counts[ChannelScanCompleted] == 1
	}, 5*time.Second, 10*time.Millisecond)

	enginePublisher := NewEngineEventPublisher(publisher, nil)
	for _, action := range []string{ActionUpdate, ActionDelete} {
		require.NoError(t, enginePublisher.PublishEngineChange(ctx, 91, action))
		select {
		case event := <-engineEvents:
			require.Equal(t, uint(91), event.EngineID)
			require.Equal(t, action, event.Action)
			require.False(t, event.Timestamp.IsZero())
		case <-ctx.Done():
			t.Fatal("engine event was not delivered", action)
		}
	}
	want := ScanCompletedEvent{
		EngineID: 91, TenantID: 7, ScanType: ScanTypeDatabase,
		ScannedNodes: []string{"public"}, ScannedItemsCount: 3, Timestamp: time.Now().UTC(),
	}
	require.NoError(t, NewScanEventPublisher(publisher, nil).PublishScanCompleted(ctx, want))
	select {
	case event := <-scanEvents:
		require.Equal(t, want, event)
	case <-ctx.Done():
		t.Fatal("scan completion was not delivered")
	}
}
