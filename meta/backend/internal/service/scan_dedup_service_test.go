package service

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/infra/redistest"
	"github.com/addp/meta/internal/models"
)

func TestLeafScopeLockRetainsTargetIdentity(t *testing.T) {
	s := NewScanDedupService(nil)
	a := "addp://engine/9/path/public/A?type=table"
	b := "addp://engine/9/path/public/B?type=table"
	key := s.GenerateExecutionLockKey(1, 9, 0, nil, nil, []string{a})
	for _, other := range []string{s.GenerateExecutionLockKey(1, 9, 0, nil, nil, []string{b}), s.GenerateExecutionLockKey(1, 9, 0, []string{"public"}, nil, nil), s.GenerateExecutionLockKey(1, 9, 0, nil, nil, nil)} {
		if key == other {
			t.Fatal("leaf lock collapsed to sibling or parent range")
		}
	}
}

func TestGenerateExecutionLockKeyUsesScopePriority(t *testing.T) {
	t.Parallel()

	svc := NewScanDedupService(nil)

	engineKey := svc.GenerateExecutionLockKey(1, 9, 0, nil, nil, nil)
	itemKey := svc.GenerateExecutionLockKey(1, 9, 42, []string{"a", "b"}, []models.ScanRefGroup{{Primary: "x"}}, nil)

	if engineKey == itemKey {
		t.Fatalf("engine and item lock keys should differ: %q", engineKey)
	}
	if !strings.Contains(itemKey, ":item:42") {
		t.Fatalf("item lock key = %q, want item scope", itemKey)
	}
}

func TestGenerateExecutionLockKeyNormalizesCatalogPathsAndRefGroups(t *testing.T) {
	t.Parallel()

	svc := NewScanDedupService(nil)

	leftPaths := svc.GenerateExecutionLockKey(1, 9, 0, []string{"b", "a", "a"}, nil, nil)
	rightPaths := svc.GenerateExecutionLockKey(1, 9, 0, []string{"a", "b"}, nil, nil)
	if leftPaths != rightPaths {
		t.Fatalf("catalog path lock keys should normalize ordering: %q vs %q", leftPaths, rightPaths)
	}

	leftRefs := svc.GenerateExecutionLockKey(1, 9, 0, nil, []models.ScanRefGroup{
		{
			Primary: "bucket/a.shp",
			Refs: []models.ScanRef{
				{Path: "bucket/a.dbf", Role: "sidecar", Required: true},
				{Path: "bucket/a.shp", Role: "main", Required: true},
			},
		},
	}, nil)
	rightRefs := svc.GenerateExecutionLockKey(1, 9, 0, nil, []models.ScanRefGroup{
		{
			Primary: "bucket/a.shp",
			Refs: []models.ScanRef{
				{Path: "bucket/a.shp", Role: "main", Required: true},
				{Path: "bucket/a.dbf", Role: "sidecar", Required: true},
			},
		},
	}, nil)
	if leftRefs != rightRefs {
		t.Fatalf("ref group lock keys should normalize ordering: %q vs %q", leftRefs, rightRefs)
	}
}

func TestScanExecutionLockAgainstRedis(t *testing.T) {
	cfg := redistest.Config(t)
	first := NewScanDedupService(redistest.Open(t, cfg))
	second := NewScanDedupService(redistest.Open(t, cfg))
	key := first.GenerateExecutionLockKey(1, 9, 42, nil, nil, nil)
	cutover := os.Getenv("ADDP_REDIS_CUTOVER_PHASE")
	timeout := 5 * time.Second
	if cutover != "" {
		timeout = 25 * time.Second
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	if cutover == "" {
		t.Run("joining_worker_preserves_active_scan", func(t *testing.T) {
			db := openObjectCatalogScanTestDB(t)
			node := models.MetaNode{TenantID: 1, EngineID: 9, NodeType: "schema", Name: "live", ScanStatus: "running"}
			if err := db.Create(&node).Error; err != nil {
				t.Fatal(err)
			}
			key := first.GenerateNamespaceLockKey(node.TenantID, node.EngineID, node.Name)
			if acquired, err := first.TryAcquireOwnedLock(t.Context(), key, "active", time.Minute); err != nil || !acquired {
				t.Fatalf("acquire active lock: %v", err)
			}
			NewScanExecutionService(db, nil, nil, second.redis)
			var stored models.MetaNode
			if err := db.First(&stored, node.ID).Error; err != nil || stored.ScanStatus != "running" {
				t.Errorf("joining worker changed live scan status to %q: %v", stored.ScanStatus, err)
			}
			if released, err := first.ReleaseOwnedLock(t.Context(), key, "active"); err != nil || !released {
				t.Fatalf("joining worker removed active lock: %v", err)
			}
		})
	}
	if cutover != "target" {
		ttl := 500 * time.Millisecond
		if cutover == "source" {
			ttl = 20 * time.Second
		}
		if acquired, err := first.TryAcquireOwnedLock(ctx, key, "first", ttl); err != nil || !acquired {
			t.Fatalf("first execution failed to acquire its range: %v", err)
		}
		if cutover == "source" {
			short := first.GenerateExecutionLockKey(1, 9, 43, nil, nil, nil)
			if acquired, err := first.TryAcquireOwnedLock(ctx, short, "expires-during-cutover", 4*time.Second); err != nil || !acquired {
				t.Fatalf("short-lived execution failed to acquire its range: %v", err)
			}
			return
		}
	}
	if acquired, err := second.TryAcquireOwnedLock(ctx, key, "second", time.Minute); err != nil || acquired {
		t.Fatalf("second execution did not observe the range in use: acquired=%v err=%v", acquired, err)
	}
	if released, err := second.ReleaseOwnedLock(ctx, key, "second"); err != nil || released {
		t.Fatalf("wrong execution released the range: released=%v err=%v", released, err)
	}
	for {
		acquired, err := second.TryAcquireOwnedLock(ctx, key, "second", time.Minute)
		if err != nil {
			t.Fatalf("waiting for range expiry: %v", err)
		}
		if acquired {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if released, err := first.ReleaseOwnedLock(ctx, key, "first"); err != nil || released {
		t.Fatalf("expired execution released a reacquired range: released=%v err=%v", released, err)
	}
	if released, err := second.ReleaseOwnedLock(ctx, key, "second"); err != nil || !released {
		t.Fatalf("current execution could not release its range: released=%v err=%v", released, err)
	}
	if cutover == "target" {
		t.Log("Meta retained the migrated lock owner: competing acquire and wrong release denied, natural expiry and takeover passed")
	}
}
