package execution_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/models"
)

func TestReleaseHealthScopedAndBounded(t *testing.T) {
	db := newLeaseTestDB(t)
	repo := execution.NewTaskExecutionRepository(db)
	ref := execution.ReleaseRef{Module: execution.ModuleDevelop, TaskType: execution.TaskTypeQuery, TaskID: 42, Number: 3, Revision: 1, Digest: strings.Repeat("a", 64)}
	scoped := execution.WithReadScopes(t.Context(), []execution.ReadScope{{TenantID: 7, PrincipalID: 9, Module: ref.Module, Grants: []execution.ReadGrant{{TaskType: ref.TaskType, TaskHistory: true}}}})
	for i := 1; i <= 30; i++ {
		origin := models.JSONMap{"environment": "production", "release_number": 3, "revision_number": 1, "plan_hash": ref.Digest}
		item := execution.TaskExecution{ExecutionID: fmt.Sprint(i), Module: ref.Module, TaskType: ref.TaskType, TenantID: 7, SourceTaskID: execution.NewSourceTaskIDFromUint(42), Status: "failed", CreatedAt: time.Unix(123, 0), ExecutionConfig: models.JSONMap{"inputs": models.JSONMap{"task_origin": origin}}, ErrorDetails: models.JSONMap{"code": "develop.query.failed", "message": "sensitive-raw"}, Metadata: models.JSONMap{"data": "sensitive-raw"}}
		switch i {
		case 25:
			origin["environment"] = "development"
		case 26:
			origin["release_number"] = 1
		case 27:
			origin["revision_number"] = 2
		case 28:
			origin["plan_hash"] = "wrong"
		case 29:
			item.TenantID = 8
		case 30:
			item.SourceTaskID = execution.NewSourceTaskIDFromUint(43)
		}
		if err := repo.Create(scoped, &item); err != nil {
			t.Fatal(err)
		}
	}
	sample, err := repo.SampleRelease(scoped, 7, ref)
	if err != nil || sample.First == nil || sample.First.ExecutionID != "1" || len(sample.Recent) != 20 || sample.Recent[0].ExecutionID != "24" || sample.Recent[19].ExecutionID != "5" {
		t.Fatalf("bad release sample %+v %v", sample, err)
	}
	data, _ := json.Marshal(sample)
	if strings.Contains(string(data), "sensitive") || sample.First.ErrorCode != "develop.query.failed" {
		t.Fatal("unsafe failure projection")
	}
	if _, err := repo.SampleRelease(t.Context(), 7, ref); err == nil {
		t.Fatal("accepted missing scope")
	}
	for _, restricted := range []*execution.TaskExecutionRepository{repo.ForCurrentActor(7, 9, 1, 1), repo.ForCurrentActor(0, 0, 0, 0)} {
		rows, err := restricted.SampleRelease(scoped, 7, ref)
		if err != nil || rows.First != nil || len(rows.Recent) != 0 {
			t.Fatalf("actor scope lost %v", err)
		}
	}
	sample, err = repo.SampleRelease(scoped, 8, ref)
	if err != nil || sample.First != nil {
		t.Fatalf("tenant scope lost %v", err)
	}
}
