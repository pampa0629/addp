package service

import (
	"context"
	"net/http"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	serviceauthorization "github.com/addp/service/internal/authorization"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const invokeQuery = serviceauthorization.PermissionServiceDataReadExecute

type QueryAccess struct {
	db          *gorm.DB
	system      *client.SystemServiceClient
	assetGrants *repository.QueryAssetGrantRepository
}

func NewQueryAccess(db *gorm.DB, system *client.SystemServiceClient) *QueryAccess {
	return &QueryAccess{db: db, system: system, assetGrants: repository.NewQueryAssetGrantRepository(db)}
}

type QueryAccessGrant struct {
	client.ServiceMember
	GrantedAt time.Time `json:"granted_at"`
}

func (s *QueryAccess) requireManager(ctx context.Context, tenant, actor, id uint) error {
	a := repository.Actor(ctx)
	if !a.Valid(tenant) || a.Principal != actor {
		return commonapi.ErrForbidden
	}
	r, err := repository.ResponsibilityFor(s.db.WithContext(ctx), a, "query", id, false)
	if err != nil {
		return err
	}
	if !r.Owner && !r.Manager {
		return commonapi.ErrForbidden
	}
	return nil
}

func (s *QueryAccess) List(ctx context.Context, tenant, actor, id uint) ([]QueryAccessGrant, error) {
	if err := s.requireManager(ctx, tenant, actor, id); err != nil {
		return nil, err
	}
	var rows []models.QueryAccessRule
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND query_service_id = ? AND revoked_at IS NULL", tenant, id).Order("membership_id").Find(&rows).Error; err != nil {
		return nil, err
	}
	ids := make([]uint, len(rows))
	for i, row := range rows {
		ids[i] = row.MembershipID
	}
	members := resolveMembers(ctx, s.system.WithTenantID(tenant), ids)
	out := make([]QueryAccessGrant, len(rows))
	for i, row := range rows {
		out[i] = QueryAccessGrant{ServiceMember: members[i], GrantedAt: row.GrantedAt}
	}
	return out, nil
}

func (s *QueryAccess) Search(ctx context.Context, tenant, actor, id uint, term string) ([]client.ServiceMember, error) {
	if err := s.requireManager(ctx, tenant, actor, id); err != nil {
		return nil, err
	}
	return searchMembers(ctx, s.system.WithTenantID(tenant), term)
}

func (s *QueryAccess) Change(ctx context.Context, tenant, actor, id, recipient uint, allow bool) error {
	if err := s.requireManager(ctx, tenant, actor, id); err != nil {
		return err
	}
	if !allow {
		return changeServiceAccess(ctx, s.db, "query", id, false, func(tx *gorm.DB) error {
			return tx.Model(&models.QueryAccessRule{}).
				Where("tenant_id = ? AND query_service_id = ? AND membership_id = ? AND revoked_at IS NULL", tenant, id, recipient).
				Update("revoked_at", time.Now().UTC()).Error
		})
	}
	if err := s.system.WithTenantID(tenant).CheckServiceMapRecipient(ctx, recipient); err != nil {
		if status, _ := client.SystemAPIStatusCode(err); status == http.StatusForbidden {
			return commonapi.ErrForbidden
		}
		return err
	}
	row := models.QueryAccessRule{
		TenantID: tenant, QueryServiceID: id, MembershipID: recipient, OwnerID: actor,
		Permission: invokeQuery, Effect: "allow", GrantedAt: time.Now().UTC(),
	}
	return changeServiceAccess(ctx, s.db, "query", id, false, func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "query_service_id"}, {Name: "membership_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"owner_id", "permission", "effect", "granted_at", "revoked_at"}),
		}).Create(&row).Error
	})
}

func (s *QueryAccess) Allows(ctx context.Context, a models.ServiceActor, id uint) bool {
	return s.AllowsForIntent(ctx, a, id, "query")
}

// AllowsForIntent combines the ordinary Service access facts with an Asset
// grant. Asset's first offering is the structured query operation only. A
// manual Service grant continues to govern both query and export, while an
// Asset grant never widens into the export operation.
func (s *QueryAccess) AllowsForIntent(ctx context.Context, a models.ServiceActor, id uint, intent string) bool {
	var count int64
	err := repository.ServiceScope(s.db.WithContext(ctx).Model(&models.QueryService{}), a, a.Tenant, "query", true).Where("id=?", id).Count(&count).Error
	if err == nil && count == 1 {
		return true
	}
	if intent != "" && intent != "query" {
		return false
	}
	if s.assetGrants == nil || !a.Valid(a.Tenant) {
		return false
	}
	allowed, grantErr := s.assetGrants.Allows(a.Tenant, id, a.Membership, time.Now().UTC())
	return grantErr == nil && allowed
}
