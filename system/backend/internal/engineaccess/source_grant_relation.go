package engineaccess

import (
	"context"
	"encoding/json"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/system/internal/authorization"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// SourceGrantRelation is a derived management view, never a second ACL or an
// effective-access verdict. Only direct relations have a withdrawal RequestID;
// account observations expose each source's anchor inside Inspection.Sources.
type SourceGrantRelation struct {
	VersionScope    string                 `json:"version_scope,omitempty"`
	RequestID       *uuid.UUID             `json:"request_id,omitempty" swaggertype:"string"`
	CatalogPath     json.RawMessage        `json:"catalog_path" swaggertype:"object"`
	ItemFingerprint string                 `json:"item_fingerprint,omitempty"`
	NodeRecursive   *bool                  `json:"node_recursive,omitempty"`
	RecipientType   string                 `json:"recipient_type"`
	RecipientID     int64                  `json:"recipient_id,string" swaggertype:"string"`
	Action          string                 `json:"action"`
	ExpiryMode      string                 `json:"expiry_mode,omitempty"`
	ExpiresAt       *time.Time             `json:"expires_at"`
	GrantedAt       *time.Time             `json:"granted_at,omitempty"`
	GrantCount      int64                  `json:"grant_count"`
	ApprovalMode    string                 `json:"approval_mode,omitempty"`
	Inspection      *SourceGrantInspection `json:"inspection,omitempty"`
}

const currentGrantRelationsSQL = `WITH now AS MATERIALIZED (SELECT clock_timestamp() AS at),
active AS MATERIALIZED (
 SELECT g.* FROM system.engine_access_grants g CROSS JOIN now
 WHERE g.tenant_id = ? AND g.engine_id = ? AND g.granted_at <= now.at
 AND (g.expires_at IS NULL OR g.expires_at > now.at)
 AND NOT EXISTS (SELECT 1 FROM system.engine_access_grant_revocations r WHERE r.request_id = g.request_id)
), relations AS (
 SELECT item_fingerprint, node_recursive, (array_agg(catalog_path ORDER BY granted_at DESC, request_id DESC))[1] AS catalog_path, recipient_type, recipient_id, action, max(version_scope) AS version_scope, count(*) AS grant_count,
 CASE WHEN bool_or(expiry_mode = 'until_revoked') THEN 'until_revoked' ELSE 'at_time' END AS expiry_mode,
 CASE WHEN bool_or(expiry_mode = 'until_revoked') THEN NULL ELSE max(expires_at) END AS expires_at,
 CASE WHEN count(DISTINCT approval_mode) = 1 THEN min(approval_mode) ELSE 'mixed' END AS approval_mode,
 (array_agg(request_id ORDER BY granted_at DESC, request_id DESC))[1] AS request_id,
 max(granted_at) AS granted_at
 FROM active GROUP BY creator_origin_id, item_fingerprint, catalog_path, node_recursive, recipient_type, recipient_id, action
)
 SELECT * FROM relations`

func (s *Service) ListSourceGrantRelations(ctx context.Context, actor Actor, engineID int64, page, size int, filter SourceGrantFilter) ([]SourceGrantRelation, int64, error) {
	if filter.State != "" || page <= 0 || size <= 0 || size > 100 || page > int(^uint(0)>>1)/size {
		return nil, 0, commonapi.ErrBadRequest
	}
	if err := filter.ValidateForEngine(engineID); err != nil {
		return nil, 0, err
	}
	if filter.EffectiveWrite {
		return s.effectiveTableWrites(ctx, actor, engineID, page, size, filter)
	}
	rows := make([]SourceGrantRelation, 0)
	var total int64
	err := s.withEngineManagementScope(ctx, actor, engineID, authorization.PermissionSystemEngineAccessGrantRead, false,
		func(tx *Repository, check func() error) error {
			if filter.RecipientType == "user" && filter.RecipientID > 0 {
				var err error
				rows, total, err = tx.listAccountGrantRelations(ctx, actor.TenantID, engineID, filter.RecipientID, page, size, filter)
				if err != nil {
					return err
				}
				// This list does not consult Meta or the Provider. Never mark an
				// unverified write as effective on a potentially replaced table.
				for i := range rows {
					view := rows[i].Inspection
					if view != nil && view.RuleCovered && isTableWrite(rows[i].Action, view.CatalogPath) {
						view.RuleCovered = false
						view.Reason = "write_unverified"
					}
				}
				return check()
			}
			var err error
			rows, total, err = tx.directGrantRelations(ctx, actor.TenantID, engineID, page, size, filter)
			if err != nil {
				return err
			}
			return check()
		})
	return rows, total, err
}

func (r *Repository) directGrantRelations(ctx context.Context, tenantID, engineID int64, page, size int, filter SourceGrantFilter) ([]SourceGrantRelation, int64, error) {
	if r.db.Dialector.Name() == "mysql" {
		return r.mysqlDirectGrantRelations(ctx, tenantID, engineID, page, size, filter)
	}
	// One statement captures the wall clock, current rows and total together,
	// including an empty page. No unbounded history load or in-memory grouping.
	var result struct {
		Items json.RawMessage
		Total int64
	}
	predicate, args := filter.predicate(r.db.Dialector.Name())
	query := `WITH current_relations AS (` + currentGrantRelationsSQL + `), filtered AS (
 SELECT * FROM current_relations WHERE ` + predicate + `), page AS (
 SELECT * FROM filtered ORDER BY granted_at DESC, request_id DESC LIMIT ? OFFSET ?)
 SELECT COALESCE((SELECT jsonb_agg(to_jsonb(p) || jsonb_build_object('recipient_id', p.recipient_id::text)
 ORDER BY p.granted_at DESC, p.request_id DESC) FROM page p), '[]'::jsonb) AS items,
 (SELECT count(*) FROM filtered) AS total`
	parameters := append([]any{tenantID, engineID}, args...)
	parameters = append(parameters, size, (page-1)*size)
	if err := r.db.WithContext(ctx).Raw(query, parameters...).Scan(&result).Error; err != nil {
		return nil, 0, err
	}
	var rows []SourceGrantRelation
	if err := json.Unmarshal(result.Items, &rows); err != nil {
		return nil, 0, err
	}
	return rows, result.Total, nil
}

// Caller holds the exact target boundary. Personal and organization recipients
// are never merged. Each automatic creator source is independently revocable.
func (r *Repository) activeRelationGrants(ctx context.Context, grant sourceGrant) ([]sourceGrant, error) {
	var rows []sourceGrant
	target := "catalog_path = ?::jsonb AND node_recursive IS NOT DISTINCT FROM ?"
	query := r.db.WithContext(ctx)
	if r.db.Dialector.Name() == "mysql" {
		if grant.CreatorOriginID == nil {
			query = query.Where("creator_origin_id IS NULL")
		} else {
			query = query.Where("creator_origin_id = ?", *grant.CreatorOriginID)
		}
		target = "catalog_path = CAST(? AS JSON) AND node_recursive <=> ?"
	} else {
		query = query.Where("creator_origin_id IS NOT DISTINCT FROM ?::uuid", grant.CreatorOriginID)
	}
	clock := gorm.Expr(r.wallClockSQL())
	err := query.Where(`tenant_id = ? AND engine_id = ? AND item_fingerprint = ? AND `+target+`
 AND recipient_type = ? AND recipient_id = ? AND action = ? AND granted_at <= ?
 AND (expires_at IS NULL OR expires_at > ?)
 AND NOT EXISTS (SELECT 1 FROM system.engine_access_grant_revocations r WHERE r.request_id = system.engine_access_grants.request_id)`,
		grant.TenantID, grant.EngineID, grant.ItemFingerprint, string(grant.CatalogPath), grant.NodeRecursive, grant.RecipientType, grant.RecipientID, grant.Action, clock, clock).
		Order("request_id").Find(&rows).Error
	return rows, err
}
