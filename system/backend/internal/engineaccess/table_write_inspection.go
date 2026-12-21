package engineaccess

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/authorization"
)

// A single live recipient snapshot for all actions and all three scopes.
// The management view deliberately cannot be used as a Worker credential.
func (s *Service) effectiveTableWrites(ctx context.Context, actor Actor, engineID int64, page, size int, filter SourceGrantFilter) ([]SourceGrantRelation, int64, error) {
	path := *filter.CatalogPath
	var version int64
	var kind string
	qualify := func(observe func(*Repository) error) error {
		return s.withEngineManagementScope(ctx, actor, engineID, authorization.PermissionSystemEngineAccessGrantRead, true, func(tx *Repository, check func() error) error {
			e, err := tx.engine(ctx, actor.TenantID, engineID, false)
			if err != nil {
				return err
			}
			if !validWritePath(e.EngineType, path) {
				return commonapi.ErrBadRequest
			}
			if observe == nil {
				version, kind = e.Version, e.EngineType
			} else {
				if version != e.Version || kind != e.EngineType {
					return ErrIndependentGrantEngineChanged
				}
				if err := observe(tx); err != nil {
					return err
				}
			}
			return check()
		})
	}
	if err := qualify(nil); err != nil {
		return nil, 0, err
	}
	var fingerprint, digest string
	if len(path.Segments) == 3 {
		b, err := authorizationfacts.NativeCandidateBinding(path)
		if err != nil {
			return nil, 0, commonapi.ErrBadRequest
		}
		v, proof, err := s.tableWriteBoundary(ctx, actor.TenantID, path, b.ItemFingerprint, b.BoundaryHash)
		if err != nil {
			return nil, 0, err
		}
		if v != version {
			return nil, 0, ErrIndependentGrantEngineChanged
		}
		fingerprint, digest = b.ItemFingerprint, proof
	} else {
		recursive := true
		v, err := s.verifyNewIndependentGrantTarget(ctx, CreateIndependentGrantInput{CatalogPath: path}, &sourceGrant{NodeRecursive: &recursive, EngineID: engineID, TenantID: actor.TenantID})
		if err != nil {
			return nil, 0, err
		}
		if v != version {
			return nil, 0, ErrIndependentGrantEngineChanged
		}
	}
	var rows []SourceGrantRelation
	err := qualify(func(tx *Repository) error {
		var err error
		rows, err = tx.currentTableWrites(ctx, actor.TenantID, filter.RecipientID, path, fingerprint, digest)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	start := min((page-1)*size, len(rows))
	return rows[start:min(start+size, len(rows))], int64(len(rows)), nil
}

func (r *Repository) currentTableWrites(ctx context.Context, tenant, account int64, path plugin.EngineCatalogPath, fp, digest string) ([]SourceGrantRelation, error) {
	paths := make([]string, 0, len(path.Segments))
	for i := range path.Segments {
		p := path
		p.Segments = p.Segments[:i+1]
		b, err := json.Marshal(p)
		if err != nil {
			return nil, err
		}
		paths = append(paths, string(b))
	}
	clock := "clock_timestamp()"
	match := "g.catalog_path=?::jsonb"
	if r.db.Dialector.Name() == "mysql" {
		clock = "CURRENT_TIMESTAMP(6)"
		match = "g.catalog_path=CAST(? AS JSON)"
	}
	args := []any{tenant, account, path.EngineID}
	predicate := ""
	for i, p := range paths {
		if i != 0 {
			predicate += " OR "
		}
		predicate += match
		args = append(args, p)
	}
	query := `WITH input AS (SELECT m.tenant_id,p.id AS principal_id,m.id AS membership_id,p.authorization_version,
 ` + clock + ` AS observed_at FROM system.tenant_memberships m JOIN system.principals p ON m.principal_id=p.id
 WHERE m.tenant_id=? AND p.id=? AND p.principal_type='user' AND NOT p.security_locked)` + sourceReadSubjectCTEs + `
 SELECT g.request_id,g.catalog_path,g.node_recursive,g.recipient_type,g.recipient_id,g.action,g.expiry_mode,g.expires_at,
 g.approval_mode,g.granted_at,g.item_fingerprint,g.boundary_hash,input.observed_at
 FROM input JOIN system.engine_access_grants g ON g.tenant_id=input.tenant_id AND g.engine_id=?
 JOIN recipients r ON r.recipient_type=g.recipient_type AND r.recipient_id=g.recipient_id
 WHERE g.approval_mode IN ('independent','table_creator') AND g.action IN ('insert','update','delete','overwrite','create','alter_schema','drop')
 AND (` + predicate + `) AND ` + sourceGrantCurrentPredicate + ` ORDER BY g.action,g.request_id`
	var grants []struct {
		SourceGrantInspectionSource   `gorm:"embedded"`
		GrantedAt, ObservedAt         time.Time
		ItemFingerprint, BoundaryHash string
	}
	if err := r.db.WithContext(ctx).Raw(query, args...).Scan(&grants).Error; err != nil {
		return nil, err
	}
	result := make([]SourceGrantRelation, 0, 7)
	raw, _ := json.Marshal(path)
	var current *SourceGrantRelation
	for _, g := range grants {
		var source plugin.EngineCatalogPath
		if json.Unmarshal(g.CatalogPath, &source) != nil || !validTableWriteGrant(source, g.NodeRecursive, g.Action, g.RecipientType) {
			return nil, commonapi.ErrBadRequest
		}
		if len(path.Segments) == 3 && g.Action == "create" {
			continue
		}
		if g.NodeRecursive == nil {
			if fp == "" || digest == "" || !reflect.DeepEqual(source, path) || g.ItemFingerprint != fp || g.BoundaryHash != digest {
				continue
			}
		} else if !shared.NavigationContains(source, path) {
			continue
		}
		if current == nil || current.Action != g.Action {
			result = append(result, SourceGrantRelation{CatalogPath: raw, ItemFingerprint: fp, RecipientType: "user", RecipientID: account, Action: g.Action,
				ApprovalMode: g.ApprovalMode, ExpiryMode: g.ExpiryMode, ExpiresAt: g.ExpiresAt,
				Inspection: &SourceGrantInspection{AccountID: account, CatalogPath: path, ItemFingerprint: fp, ObservedAt: g.ObservedAt, RuleCovered: true, Reason: "grant"}})
			current = &result[len(result)-1]
			if fp == "" {
				recursive := true
				current.NodeRecursive = &recursive
				current.Inspection.NodeRecursive = &recursive
			}
		}
		if g.ExpiresAt == nil || current.ExpiresAt != nil && g.ExpiresAt.After(*current.ExpiresAt) {
			current.ExpiryMode = g.ExpiryMode
			current.ExpiresAt = g.ExpiresAt
		}
		if current.GrantedAt == nil || g.GrantedAt.After(*current.GrantedAt) {
			current.GrantedAt = &g.GrantedAt
		}
		if current.ApprovalMode != g.ApprovalMode {
			current.ApprovalMode = "mixed"
		}
		current.GrantCount++
		g.GrantCount = 1
		current.Inspection.Sources = append(current.Inspection.Sources, g.SourceGrantInspectionSource)
	}
	return result, nil
}
