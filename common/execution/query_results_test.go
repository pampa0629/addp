package execution

import (
	"cmp"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Exercise the same repository and query shapes against SQLite, PostgreSQL,
// MySQL and two different OBServers. Compare results by execution UUID, never
// by assuming consecutive or globally deterministic auto-increment values.
func TestExecutionQueryResults(t *testing.T) {
	db := newTaskExecutionRepositoryTestDB(t)
	checkQueryResults(t, db, db)
}

func checkQueryResults(t *testing.T, writer, reader *gorm.DB) {
	t.Helper()
	kind := uuid.NewString()
	var ids []string
	t.Cleanup(func() {
		if len(ids) == 0 {
			return
		}
		result := writer.Where("execution_id IN ?", ids).Delete(&TaskExecution{})
		if result.Error != nil || result.RowsAffected != int64(len(ids)) {
			t.Errorf("query cleanup affected %d/%d rows: %v", result.RowsAffected, len(ids), result.Error)
		}
		var left int64
		if err := reader.Model(&TaskExecution{}).Where("execution_id IN ?", ids).Count(&left).Error; err != nil || left != 0 {
			t.Errorf("query rows remaining %d: %v", left, err)
		}
	})
	stamp := time.Now().UTC().Truncate(24 * time.Hour).Add(-20 * time.Hour)
	// Two same-status children distinguish COUNT(DISTINCT ...) from COUNT(*).
	// Tied timestamps force a second ordering key in both pagination and ranking.
	for _, row := range []struct {
		tenant           int
		taskType, status string
		parentIndex      int
		duration         any
		cfg              string
	}{
		{7, kind, "failed", -1, 10, `{"receipt":{"id":"7"}}`},
		{7, kind, "success", 0, 11, `{"receipt":{"id":7}}`},
		{7, kind, "success", 0, nil, `{"receipt":{"id":null}}`},
		{7, kind, "pending", -1, nil, `{"receipt":{}}`},
		{8, kind, "failed", 0, 999, `{"receipt":{"id":"7"}}`},
		{7, kind + "-hidden", "success", 3, 999, `{"receipt":{"id":"7"}}`},
	} {
		var parent *string
		if row.parentIndex >= 0 {
			parent = &ids[row.parentIndex]
		}
		id := uuid.NewString()
		at := stamp
		if row.status == "pending" {
			at = stamp.AddDate(0, 0, -1)
		}
		if err := writer.Exec(`INSERT INTO common.task_executions
 (execution_id,tenant_id,module,task_type,status,trigger_type,source_task_id,parent_execution_id,execution_time_ms,execution_config,created_at,updated_at)
 VALUES (?,?,'meta',?,?,'manual','test',?,?,?,?,?)`, id, row.tenant, row.taskType, row.status, parent, row.duration, row.cfg, at, at).Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}

	assertQueryResults(t, writer, kind, ids)
	if writer != reader {
		assertQueryResults(t, reader, kind, ids)
	}
}

func assertQueryResults(t *testing.T, reader *gorm.DB, kind string, ids []string) {
	t.Helper()
	testConfigStringTypes(t, reader)
	ctx := WithReadScopes(t.Context(), []ReadScope{{Module: ModuleMeta, TenantID: 7, PrincipalID: 19, Grants: []ReadGrant{{TaskType: kind, TaskHistory: true}}}})
	repo := NewTaskExecutionRepository(reader)
	filter := TaskExecutionFilter{TenantID: 7, Module: ModuleMeta, PageSize: 2}
	stats, err := repo.GetStatistics(ctx, filter)
	if err != nil || stats.Total != 4 || stats.SuccessCount != 2 || stats.FailedCount != 1 || stats.PendingCount != 1 || stats.SuccessRate != 50 || stats.AvgExecutionTimeMs != 10.5 {
		t.Fatalf("scoped statistics=%+v: %v", stats, err)
	}
	empty, err := repo.GetStatistics(WithReadScopes(ctx, nil), filter)
	if err != nil || empty.Total != 0 || empty.AvgExecutionTimeMs != 0 {
		t.Fatalf("empty scope=%+v: %v", empty, err)
	}
	var latest []string
	roots := LatestRootIDs(reader.Where("task_type = ?", kind))
	if err := reader.Model(&TaskExecution{}).Where("id IN (?)", roots).Pluck("execution_id", &latest).Error; err != nil || !slices.Equal(latest, ids[:1]) {
		t.Fatalf("latest root by creation order: %v: %v", latest, err)
	}
	// Read the allocated keys independently. A node change can hand out
	// lower IDs even when the insertion succeeded later.
	var ties []TaskExecution
	if err := reader.Select("id,execution_id").Where("execution_id IN ?", ids[:3]).Find(&ties).Error; err != nil || len(ties) != 3 {
		t.Fatalf("tied executions=%d: %v", len(ties), err)
	}
	slices.SortFunc(ties, func(a, b TaskExecution) int { return cmp.Compare(b.ID, a.ID) })
	wantPage := []string{ties[0].ExecutionID, ties[1].ExecutionID, ties[2].ExecutionID, ids[3]}
	latestChild := wantPage[0]
	if latestChild == ids[0] {
		latestChild = wantPage[1]
	}
	var got []string
	for index, want := range []int{2, 2, 0} {
		page := index + 1
		filter.Page = page
		rows, total, err := repo.List(ctx, filter)
		if err != nil || total != 4 || len(rows) != want {
			t.Fatalf("page %d: rows=%d total=%d err=%v", page, len(rows), total, err)
		}
		for _, row := range rows {
			got = append(got, row.ExecutionID)
		}
	}
	if !slices.Equal(got, wantPage) {
		t.Fatalf("page identity/order: %v from %v", got, ids)
	}
	var matches []string
	query := ApplyReadScopes(ctx, reader.Model(&TaskExecution{}))
	if err := WithConfigString(query, "receipt.id", "7", "null").Pluck("execution_id", &matches).Error; err != nil || !slices.Equal(matches, ids[:1]) {
		t.Fatalf("typed receipt identities %v: %v", matches, err)
	}

	// Aggregate the ranked child set without dropping the empty parent or
	// admitting cross-tenant and out-of-scope rows through the outer join.
	ranked := reader.Table("common.task_executions AS c").
		Select("c.tenant_id,c.parent_execution_id,c.execution_id,c.status, ROW_NUMBER() OVER (PARTITION BY c.tenant_id,c.parent_execution_id ORDER BY c.created_at DESC,c.id DESC) AS rn").
		Where("c.tenant_id=? AND c.task_type=?", 7, kind)
	var groups []struct {
		ExecutionID      string
		Children, States int64
		Latest           *string
	}
	parentGroups := reader.Table("common.task_executions AS p").
		Select("p.execution_id, COUNT(c.execution_id) AS children, COUNT(DISTINCT c.status) AS states, MAX(CASE WHEN c.rn=1 THEN c.execution_id END) AS latest").
		Joins("LEFT JOIN (?) AS c ON c.tenant_id=p.tenant_id AND c.parent_execution_id=p.execution_id", ranked).
		Where("p.tenant_id=? AND p.task_type=? AND p.parent_execution_id IS NULL", 7, kind).
		Group("p.id,p.execution_id,p.created_at").Order("p.created_at DESC,p.id DESC").Session(&gorm.Session{})
	err = parentGroups.Scan(&groups).Error
	if err != nil || len(groups) != 2 ||
		groups[0].ExecutionID != ids[0] || groups[0].Children != 2 || groups[0].States != 1 || groups[0].Latest == nil || *groups[0].Latest != latestChild ||
		groups[1].ExecutionID != ids[3] || groups[1].Children != 0 || groups[1].States != 0 || groups[1].Latest != nil {
		t.Fatalf("ranked groups=%+v: %v", groups, err)
	}
	groups = nil
	if err := parentGroups.Having("COUNT(c.execution_id) >= ?", 2).Scan(&groups).Error; err != nil || len(groups) != 1 || groups[0].ExecutionID != ids[0] {
		t.Fatalf("HAVING returned %+v: %v", groups, err)
	}
	for _, exists := range []bool{true, false} {
		predicate, want := "EXISTS", ids[0]
		if !exists {
			predicate, want = "NOT EXISTS", ids[3]
		}
		var parents []string
		sub := reader.Table("common.task_executions AS c").Select("1").Where("c.tenant_id=p.tenant_id AND c.task_type=p.task_type AND c.parent_execution_id=p.execution_id")
		err := reader.Table("common.task_executions AS p").Where("p.tenant_id=? AND p.task_type=? AND p.parent_execution_id IS NULL", 7, kind).Where(predicate+" (?)", sub).Pluck("p.execution_id", &parents).Error
		if err != nil || !slices.Equal(parents, []string{want}) {
			t.Fatalf("%s parents=%v: %v", predicate, parents, err)
		}
	}
	if reader.Dialector.Name() != "sqlite" { // GetTrendData uses platform date arithmetic.
		days, err := repo.GetTrendData(ctx, 7, ModuleMeta, 7)
		if err != nil || len(days) != 2 || !days[0].Date.Before(days[1].Date) ||
			days[0].Total != 1 || days[0].AvgTimeMs != 0 ||
			days[1].Total != 3 || days[1].SuccessCount != 2 || days[1].FailedCount != 1 || days[1].AvgTimeMs != 10.5 {
			t.Fatalf("daily buckets=%+v: %v", days, err)
		}
	}
}
