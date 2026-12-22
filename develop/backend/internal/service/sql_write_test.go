package service

import (
	"context"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/models"
)

func TestSQLWriteLiveDecision(t *testing.T) {
	now := time.Now()
	plan := client.DevelopSQLWriteDecision{Namespace: "biz", Table: "dst", Action: "update", EngineVersion: 1, Digest: "original", GrantID: "grant", ObservedAt: now, ExpiresAt: now.Add(time.Minute)}
	for _, test := range []string{"same", "grant", "table", "physical", "action", "version", "expired", "credentials", "unavailable"} {
		t.Run(test, func(t *testing.T) {
			get := func(context.Context) (*client.ExecutionEngineAccess, error) {
				current := plan
				result := &client.ExecutionEngineAccess{Audience: "develop", DevelopWrite: &current}
				switch test {
				case "grant":
					current.GrantID = "replacement"
				case "table":
					current.Table = "other"
				case "physical":
					current.Digest = "rebuilt"
				case "action":
					current.Action = "delete"
				case "version":
					current.EngineVersion++
				case "expired":
					current.ExpiresAt = current.ObservedAt
				case "credentials":
					result.Engine = &models.Engine{ID: 5}
				case "unavailable":
					return nil, context.DeadlineExceeded
				}
				return result, nil
			}
			ctx, stop, err := watchSQLWrite(t.Context(), 5, "mysql", now, plan, get, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			err = plugin.CheckBoundedWrite(ctx)
			if (err == nil) != (test == "same") || (ctx.Err() == nil) != (test == "same") {
				t.Fatal(err, ctx.Err())
			}
		})
	}
	if _, _, err := watchSQLWrite(t.Context(), 5, "mysql", now.Add(-31*time.Second), plan, nil, time.Hour); err == nil {
		t.Fatal("accepted stale response")
	}
}

func TestSQLWriteRevocationCancelsInFlight(t *testing.T) {
	now := time.Now()
	plan := client.DevelopSQLWriteDecision{Namespace: "biz", Table: "dst", Action: "insert", EngineVersion: 1, Digest: "original", GrantID: "grant", ObservedAt: now, ExpiresAt: now.Add(time.Second)}
	called := make(chan struct{}, 1)
	ctx, stop, err := watchSQLWrite(t.Context(), 5, "postgresql", now, plan, func(context.Context) (*client.ExecutionEngineAccess, error) {
		called <- struct{}{}
		return nil, plugin.ErrBoundedTargetChanged
	}, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	select {
	case <-ctx.Done():
		if len(called) != 1 {
			t.Fatal("missed periodic check")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write not cancelled")
	}
}
