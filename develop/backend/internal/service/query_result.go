package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"sync"
	"time"

	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
)

const (
	queryResultRetention     = 5 * time.Minute
	queryResultMaxBytes      = 64 << 20
	queryResultMaxEntryBytes = 8 << 20
	queryResultMaxEntries    = 128
)

type queryResultReader interface {
	ReadQueryResult(context.Context, int64, *dataprotection.AuthorizedQueryResult, dataprotection.SubjectReference, *dataprotection.QueryRoleSelection) (*dataprotection.AuthorizedQueryReadResult, error)
}

type liveQueryResult struct {
	value      *dataprotection.AuthorizedQueryResult
	attempt    int
	generation string
	revision   string
	expires    time.Time
	bytes      int
	timer      *time.Timer
}

// queryResultCache is confined to the Backend process. No persistent fallback.
type queryResultCache struct {
	mu      sync.Mutex
	entries map[string]liveQueryResult
	bytes   int
}

func newQueryResultCache() *queryResultCache {
	return &queryResultCache{entries: make(map[string]liveQueryResult)}
}

func (s *queryResultCache) removeLocked(id string) {
	if item, ok := s.entries[id]; ok {
		item.timer.Stop()
		s.bytes -= item.bytes
		delete(s.entries, id)
	}
}

func (s *queryResultCache) remove(id, generation string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item, ok := s.entries[id]; ok && item.generation == generation {
		s.removeLocked(id)
	}
}

func (s *queryResultCache) put(id string, attempt int, generation string, value *dataprotection.AuthorizedQueryResult, deadline *time.Time) error {
	return s.store(id, attempt, generation, value, deadline, nil)
}

// replace fences concurrent reads. An earlier observation cannot restore an original
// after another read has already removed its authorization binding.
func (s *queryResultCache) replace(id string, item liveQueryResult, value *dataprotection.AuthorizedQueryResult, deadline *time.Time) error {
	return s.store(id, item.attempt, item.generation, value, deadline, item.value)
}

func (s *queryResultCache) store(id string, attempt int, generation string, value *dataprotection.AuthorizedQueryResult, deadline *time.Time, expected *dataprotection.AuthorizedQueryResult) error {
	encoded, err := json.Marshal(value)
	if err != nil || len(encoded) > queryResultMaxEntryBytes {
		return fmt.Errorf("authorized query result exceeds the delivery budget")
	}
	var detached dataprotection.AuthorizedQueryResult
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&detached); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if expected != nil {
		old, exists := s.entries[id]
		if !exists || old.value != expected || old.attempt != attempt || old.generation != generation {
			return fmt.Errorf("query result delivery observation is stale")
		}
	}
	if old, exists := s.entries[id]; exists && old.attempt > attempt {
		return fmt.Errorf("query result delivery attempt is stale")
	}
	s.removeLocked(id)
	for len(s.entries) >= queryResultMaxEntries || s.bytes+len(encoded) > queryResultMaxBytes {
		oldest := ""
		for key, item := range s.entries {
			if oldest == "" || item.expires.Before(s.entries[oldest].expires) {
				oldest = key
			}
		}
		s.removeLocked(oldest)
	}
	expires := time.Now().UTC().Add(queryResultRetention)
	if deadline != nil && deadline.Before(expires) {
		expires = deadline.UTC()
	}
	if !time.Now().Before(expires) {
		return fmt.Errorf("query result authorization expired")
	}
	// The timer captures identities only, never a result that could outlive eviction.
	revision := uuid.NewString()
	timer := time.AfterFunc(time.Until(expires), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if current, ok := s.entries[id]; ok && current.revision == revision {
			s.removeLocked(id)
		}
	})
	s.entries[id] = liveQueryResult{revision: revision, value: &detached, attempt: attempt, generation: generation, expires: expires, bytes: len(encoded), timer: timer}
	s.bytes += len(encoded)
	return nil
}

func (s *queryResultCache) get(id string, attempt int, tenant int64, subject dataprotection.SubjectReference) (liveQueryResult, bool) {
	if s == nil {
		return liveQueryResult{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.entries[id]
	if ok && !time.Now().Before(item.expires) {
		s.removeLocked(id)
		ok = false
	}
	if !ok || item.attempt != attempt || item.value.TenantID != tenant || item.value.Subject != subject {
		return liveQueryResult{}, false
	}
	return item, true
}

// GetQueryResult is the current workbench delivery path. A history preview
// never carries a plaintext exception from the current-result cache.
func (e *DevExecutor) GetQueryResult(ctx context.Context, executionID string, tenantID uint, bearer string) (*models.ExecutionWithDevTask, error) {
	response, err := e.GetExecution(ctx, executionID, tenantID, bearer)
	if err != nil {
		return nil, err
	}
	if response.TaskType == commonExecution.TaskTypeWorkflow {
		return e.workflowResultResponse(ctx, response, tenantID, bearer)
	}
	// Do not fall back to any cached rows when only the audit record was authorized.
	if _, federated := response.ExecutionConfig["federated_query_binding"]; federated &&
		response.Status == commonExecution.ExecutionStatusSuccess && response.Metadata["result"] == nil {
		return nil, protection.ErrResultRequired
	}
	return e.queryResultResponse(ctx, response, tenantID, bearer)
}

func (e *DevExecutor) queryResultResponse(ctx context.Context, response *models.ExecutionWithDevTask, tenantID uint, bearer string) (*models.ExecutionWithDevTask, error) {
	facts, ok := executionUserFacts(ctx)
	tenant, _, _, _ := executionActorIDs(facts)
	if !ok || tenant != int(tenantID) {
		return nil, protection.ErrResultRequired
	}
	if response.TaskType != commonExecution.TaskTypeQuery {
		return nil, protection.ErrResultRequired
	}
	if response.Status != commonExecution.ExecutionStatusSuccess {
		return response, nil
	}
	subject := dataprotection.SubjectReference{Type: "user", ID: facts.Principal.ID}
	item, exists := e.queryResults.get(response.ExecutionID, response.Attempt, int64(tenantID), subject)
	if !exists {
		if visible, ok := mapValue(response.Metadata["result"]); ok && visible["role_choice_delivery"] == true {
			return nil, dataprotection.ErrRoleOptionUnavailable
		}
		return response, nil
	}
	if e.sqlEngine == nil {
		return nil, protection.ErrResultRequired
	}
	reader, ok := e.sqlEngine.protectionGate.(queryResultReader)
	if !ok {
		return nil, protection.ErrResultRequired
	}
	var roles *dataprotection.QueryRoleSelection
	if len(item.value.RoleChoices) > 0 {
		current, err := e.sqlEngine.currentQueryRoles(ctx, tenantID, bearer)
		if err != nil {
			return nil, err
		}
		roles = &dataprotection.QueryRoleSelection{Choices: item.value.RoleChoices, RoleKeys: current.RoleKeys, ExpiresAt: current.ExpiresAt}
	}
	result, err := reader.ReadQueryResult(ctx, int64(tenantID), item.value, subject, roles)
	if err != nil {
		return nil, err
	}
	if !time.Now().Before(item.expires) {
		e.queryResults.remove(response.ExecutionID, item.generation)
		if len(item.value.RoleChoices) > 0 {
			return nil, dataprotection.ErrRoleOptionUnavailable
		}
		return response, nil
	}
	if len(item.value.RoleChoices) > 0 && result.Retained != nil {
		deadline := item.expires
		if result.PlaintextExpiresAt != nil && result.PlaintextExpiresAt.Before(deadline) {
			deadline = *result.PlaintextExpiresAt
		}
		if err := e.queryResults.replace(response.ExecutionID, item, result.Retained, &deadline); err != nil {
			return nil, dataprotection.ErrRoleOptionUnavailable
		}
	}
	encoded, err := json.Marshal(response.Metadata["result"])
	if err != nil {
		return nil, protection.ErrResultRequired
	}
	var visible map[string]interface{}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if decoder.Decode(&visible) != nil || visible == nil {
		return nil, protection.ErrResultRequired
	}
	visible["columns"], visible["rows_count"], visible["truncated"] = result.Columns, len(result.Rows), item.value.Truncated
	wireRows, err := datatype.QueryRowsForJSON(result.Fields, result.Rows)
	if err != nil {
		return nil, protection.ErrResultRequired
	}
	visible["fields"] = result.Fields
	visible["summary"] = map[string]interface{}{"column_count": len(result.Columns), "preview_rows": wireRows}
	if result.PlaintextExpiresAt == nil && len(item.value.RoleChoices) == 0 {
		e.queryResults.remove(response.ExecutionID, item.generation)
	}
	if result.PlaintextExpiresAt != nil {
		until := *result.PlaintextExpiresAt
		if item.expires.Before(until) {
			until = item.expires
		}
		visible["plaintext_expires_at"] = until.UTC()
	}
	response.Metadata["result"] = visible
	return response, nil
}
