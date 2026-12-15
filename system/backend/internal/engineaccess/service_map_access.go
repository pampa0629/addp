package engineaccess

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CheckServiceMapRenderRead is the fixed addp-service observation. The publisher
// reference and paths come from its stored publication, never the WMS request.
func (s *Service) CheckServiceMapRenderRead(ctx context.Context, tenant int64, request client.ServiceMapRenderReadRequest) (*SourceReadCheck, error) {
	if request.PublisherID <= 0 {
		return nil, commonapi.ErrBadRequest
	}
	checkBindings, err := s.serviceMapSourceBindings(request.Targets)
	if err != nil {
		return nil, err
	}
	paths, _, err := encodeSourceReadTargets(request.Targets)
	if err != nil {
		return nil, commonapi.ErrBadRequest
	}
	bindings, err := s.resolveReadBindingFacts(ctx, tenant, paths, nil, false)
	if err != nil {
		return nil, err
	}
	if err := checkBindings(ctx, tenant, bindings); err != nil {
		return nil, err
	}
	batch, err := bindSourceReadTargets(paths, bindings, authorization.SourceAccessRead, nil)
	if err != nil {
		return nil, err
	}
	var result *SourceReadCheck
	err = s.repository.readCommitted(ctx, func(tx *Repository) error {
		var publisher userProvenance
		if err := tx.activeMapUsers(tenant).Where("p.id = ?", request.PublisherID).Take(&publisher).Error; err != nil {
			return mapUserLookupError(err)
		}
		rules, err := tx.queryCurrentSourceRules(ctx, sourceReadRequest{
			Action: authorization.SourceAccessRead, TenantID: tenant, Source: publisher,
		}, paths, batch)
		if err != nil {
			return err
		}
		if !rules.Covered {
			return commonapi.ErrForbidden
		}
		result = &SourceReadCheck{ObservedAt: rules.ObservedAt}
		return nil
	})
	return result, err
}

func (s *Service) CheckServiceMapRecipient(ctx context.Context, tenant, membership int64) error {
	if membership <= 0 {
		return commonapi.ErrBadRequest
	}
	var recipient userProvenance
	return mapUserLookupError(s.repository.activeMapUsers(tenant).WithContext(ctx).Where("m.id = ?", membership).Take(&recipient).Error)
}

func (r *Repository) activeMapUsers(tenant int64) *gorm.DB {
	return r.db.Table("system.tenant_memberships AS m").
		Select("p.id AS principal_id, m.id AS membership_id, p.authorization_version").
		Joins("JOIN system.principals p ON p.id = m.principal_id AND p.principal_type = 'user' AND p.status = 'active'").
		Joins("JOIN system.tenants t ON t.id = m.tenant_id AND t.status = 'active'").
		Where("m.tenant_id = ? AND m.status = 'active'", tenant).
		Where("m.joined_at <= " + r.wallClockSQL() + " AND (m.expires_at IS NULL OR m.expires_at > " + r.wallClockSQL() + ")")
}

func mapUserLookupError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return commonapi.ErrForbidden
	}
	return err
}

// ServiceMembers uses the same tenant, user and validity checks as a grant.
// Only the Service runtime may resolve IDs already stored on its own grants.
func (s *Service) ServiceMembers(ctx context.Context, tenant int64, request client.ServiceMemberLookup) ([]client.ServiceMember, error) {
	term := strings.TrimSpace(request.Search)
	ids := request.MembershipIDs
	hasTerm, hasIDs := term != "", len(ids) > 0
	if tenant <= 0 || hasTerm == hasIDs || len(ids) > client.ServiceMemberBatchSize || utf8.RuneCountInString(term) > 128 {
		return nil, commonapi.ErrBadRequest
	}
	q := s.repository.activeMapUsers(tenant).WithContext(ctx).
		Joins("JOIN system.users u ON u.id = p.id").
		Joins("LEFT JOIN system.local_accounts a ON a.user_id = p.id").
		Select("m.id AS membership_id, u.display_name, COALESCE(a.username, '') AS username")
	if hasIDs {
		q = q.Where("m.id IN ?", ids).Order("m.id")
	} else {
		pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(term) + "%"
		q = q.Where("(LOWER(u.display_name) LIKE LOWER(?) ESCAPE '!' OR LOWER(a.username) LIKE LOWER(?) ESCAPE '!')", pattern, pattern).
			Order(clause.OrderBy{Expression: clause.Expr{SQL: "CASE WHEN LOWER(a.username) = LOWER(?) THEN 0 WHEN LOWER(u.display_name) = LOWER(?) THEN 1 ELSE 2 END, m.id", Vars: []any{term, term}}}).
			Limit(20)
	}
	rows := make([]client.ServiceMember, 0)
	err := q.Scan(&rows).Error
	return rows, err
}
