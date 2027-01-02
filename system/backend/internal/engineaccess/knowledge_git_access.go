package engineaccess

import (
	"context"
	"encoding/json"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/engine/plugin"
)

// GitSyncRequest has no user-controlled engine, library, ref, or path.
type GitSyncRequest struct {
	ExecutionID     string `json:"execution_id"`
	LeaseToken      string `json:"lease_token"`
	AuthorizationID string `json:"authorization_id,omitempty"`
	Operation       string `json:"operation" enums:"issue,probe,read"`
}

type GitSyncAccess struct {
	KnowledgeGitScope
	EngineID        int64                    `json:"engine_id"`
	AuthorizationID string                   `json:"authorization_id"`
	Blob            string                   `json:"blob"`
	Target          plugin.EngineCatalogPath `json:"-"`
}

// AuthorizeGitSync binds one execution to the authenticated tenant service.
// A second check after provider I/O fences revocation and lease loss.
func (s *Service) AuthorizeGitSync(ctx context.Context, tenant, actor uint, req GitSyncRequest, snapshot string) (*GitSyncAccess, error) {
	if !validRevision(req.ExecutionID) || !validRevision(req.LeaseToken) || tenant == 0 || actor == 0 {
		return nil, commonapi.ErrBadRequest
	}
	op := "check"
	switch req.Operation {
	case "issue":
		if req.AuthorizationID != "" || snapshot != "" {
			return nil, commonapi.ErrBadRequest
		}
		op = "issue"
	case "read", "probe":
		if !validRevision(req.AuthorizationID) {
			return nil, commonapi.ErrBadRequest
		}
		if snapshot != "" && req.Operation == "read" {
			op = "snapshot"
		}
	default:
		return nil, commonapi.ErrBadRequest
	}
	var raw string
	err := s.repository.db.WithContext(ctx).Raw("SELECT COALESCE(system.knowledge_git_access(?,?,?::uuid,?::uuid,NULLIF(?,'')::uuid,?,?)::text,'')",
		tenant, actor, req.ExecutionID, req.LeaseToken, req.AuthorizationID, op, snapshot).Row().Scan(&raw)
	if err != nil {
		return nil, ErrIndependentGrantSourceUnavailable
	}
	var a GitSyncAccess
	if raw == "" || json.Unmarshal([]byte(raw), &a) != nil || !validRevision(a.AuthorizationID) || a.ConnectionVersion <= 0 {
		return nil, commonapi.ErrForbidden
	}
	scope := a.KnowledgeGitScope
	scope.ConnectionVersion = 0
	if err := s.checkKnowledgeGitSource(ctx, int64(tenant), a.EngineID, scope, &a.Target); err != nil {
		return nil, err
	}
	if a.Target.EngineID != uint(a.EngineID) {
		return nil, commonapi.ErrForbidden
	}
	if snapshot == "" && req.Operation == "read" && a.Blob != "" {
		return nil, commonapi.ErrForbidden
	}
	// Recheck after the Meta RPC too. Never hold a database lock during network I/O.
	if err := s.repository.db.WithContext(ctx).Raw("SELECT COALESCE(system.knowledge_git_access(?,?,?::uuid,?::uuid,?::uuid,'check','')::text,'')",
		tenant, actor, req.ExecutionID, req.LeaseToken, a.AuthorizationID).Row().Scan(&raw); err != nil {
		return nil, ErrIndependentGrantSourceUnavailable
	}
	if raw == "" {
		return nil, commonapi.ErrForbidden
	}
	return &a, nil
}
