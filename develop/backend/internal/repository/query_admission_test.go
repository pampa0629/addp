package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/execution"
)

func TestQueryAdmissionFences(t *testing.T) {
	for _, mode := range []string{"denied", "unavailable", "changed", "expired", "renew-denied", "renew-unavailable", "renew-expired", "renew-ok"} {
		t.Run(mode, func(t *testing.T) {
			db := newQueryExecutionTestDB(t)
			repo, item, _ := seedExecutionEvent(t, db, execution.TaskTypeQuery)
			var calls int
			unavailable := errors.New("dependency unavailable")
			repo.SetQueryAdmission(func(ctx context.Context, run *execution.TaskExecution) (*time.Time, error) {
				calls++
				if run.ExecutionID != item.ExecutionID || run.TenantID != item.TenantID {
					t.Fatal("wrong execution")
				}
				if run.Attempt == 0 {
					if run.LeaseToken != nil || run.StartedAt != nil {
						t.Fatal("started before admission")
					}
					switch mode {
					case "denied":
						return nil, client.ErrDevelopQueryDenied
					case "unavailable":
						return nil, unavailable
					case "changed":
						if err := db.Model(item).Update("issued_authorization_version", 3).Error; err != nil {
							t.Fatal(err)
						}
					}
				} else {
					if run.Attempt != 1 || run.LeaseToken == nil {
						t.Fatal("missing active lease")
					}
					switch mode {
					case "renew-denied":
						return nil, client.ErrDevelopQueryDenied
					case "renew-unavailable":
						return nil, unavailable
					}
				}
				until := time.Now().UTC().Add(time.Minute)
				if mode == "expired" || run.Attempt > 0 && mode == "renew-expired" {
					until = time.Now().UTC().Add(-time.Second)
				}
				return &until, nil
			})
			got, lease, err := repo.ClaimNext("query", t.Context(), "worker", time.Now(), time.Minute, nil)
			var stored execution.TaskExecution
			load := func() {
				stored = execution.TaskExecution{}
				if e := db.Take(&stored, item.ID).Error; e != nil {
					t.Fatal(e)
				}
			}
			load()
			if calls != 1 {
				t.Fatal("missing admission")
			}
			if mode == "denied" || mode == "unavailable" || mode == "changed" || mode == "expired" {
				want := "pending"
				if mode == "denied" {
					want = "failed"
				}
				if got != nil || lease != nil || stored.Status != want || stored.StartedAt != nil || stored.Attempt != 0 || stored.LeaseToken != nil || mode == "unavailable" && !errors.Is(err, unavailable) {
					t.Fatalf("unexpected claim %s err=%v", stored.Status, err)
				}
				return
			}
			if err != nil || lease == nil || got == nil {
				t.Fatalf("claim failed %v", err)
			}
			before := *stored.LeaseExpiresAt
			wrong := *lease
			wrong.Attempt++
			if repo.Renew(t.Context(), wrong, time.Hour) == nil || calls != 1 {
				t.Fatal("stale attempt reached admission")
			}
			err = repo.Renew(t.Context(), *lease, time.Hour)
			load()
			if calls != 2 || (err == nil) != (mode == "renew-ok") || stored.LeaseExpiresAt.After(before) != (mode == "renew-ok") {
				t.Fatalf("renew %v, calls=%d", err, calls)
			}
		})
	}
}

func TestQueryAdmissionUnavailableDoesNotBlockQueue(t *testing.T) {
	db := newQueryExecutionTestDB(t)
	repo, first, _ := seedExecutionEvent(t, db, "query")
	_, second, _ := seedExecutionEvent(t, db, "query")
	repo.SetQueryAdmission(func(_ context.Context, candidate *execution.TaskExecution) (*time.Time, error) {
		if candidate.ID == first.ID {
			return nil, errors.New("engine unavailable")
		}
		until := time.Now().Add(time.Minute)
		return &until, nil
	})
	if got, lease, err := repo.ClaimNext("query", t.Context(), "worker", time.Now(), time.Minute, nil); err == nil || got != nil || lease != nil {
		t.Fatal("failed dependency admitted")
	}
	got, _, err := repo.ClaimNext("query", t.Context(), "worker", time.Now(), time.Minute, nil)
	if err != nil || got == nil || got.ID != second.ID {
		t.Fatal("blocked queue", err)
	}
}
