package service

import (
	"context"
	"net/http"
	"time"

	"github.com/addp/common/client"
	serviceauthorization "github.com/addp/service/internal/authorization"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const invokeWMS = serviceauthorization.PermissionServiceDataReadExecute

func (s *MapService) mapOwnedBy(ctx context.Context, tenant, actor, id uint) error {
	var row models.MapService
	if err := s.db.WithContext(ctx).Select("id", "created_by", "owner_membership_id", "publisher_id").
		Where("tenant_id = ? AND id = ? AND published = ?", tenant, id, true).Take(&row).Error; err != nil {
		return err
	}
	return s.checkMapManager(ctx, tenant, actor, &row)
}

func (s *MapService) checkMapManager(ctx context.Context, tenant, actor uint, row *models.MapService) error {
	a := repository.Actor(ctx)
	if !a.Valid(tenant) || a.Principal != actor {
		return ErrMapDenied
	}
	if a.Owns(tenant, row.OwnerMembershipID, row.InitialOwner()) {
		return nil
	}
	ok, err := repository.IsManager(s.db.WithContext(ctx), a, "map", row.ID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrMapDenied
	}
	return nil
}

type MapAccessGrant struct {
	client.ServiceMember
	GrantedAt time.Time `json:"granted_at"`
}

func (s *MapService) ListAccessRules(ctx context.Context, tenant, actor, id uint) ([]MapAccessGrant, error) {
	if err := s.mapOwnedBy(ctx, tenant, actor, id); err != nil {
		return nil, err
	}
	rows := make([]models.MapAccessRule, 0)
	err := s.db.WithContext(ctx).Where("tenant_id = ? AND map_service_id = ? AND revoked_at IS NULL", tenant, id).
		Order("membership_id").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	ids := make([]uint, len(rows))
	for i, row := range rows {
		ids[i] = row.MembershipID
	}
	members := resolveMembers(ctx, s.system.WithTenantID(tenant), ids)
	grants := make([]MapAccessGrant, len(rows))
	for i, row := range rows {
		grants[i] = MapAccessGrant{ServiceMember: members[i], GrantedAt: row.GrantedAt}
	}
	return grants, nil
}

func (s *MapService) GrantAccess(ctx context.Context, tenant, actor, id, recipient uint) error {
	if err := s.mapOwnedBy(ctx, tenant, actor, id); err != nil {
		return err
	}
	if err := s.system.WithTenantID(tenant).CheckServiceMapRecipient(ctx, recipient); err != nil {
		if status, _ := client.SystemAPIStatusCode(err); status == http.StatusForbidden {
			return ErrMapDenied
		}
		return ErrMapUnavailable
	}
	rule := models.MapAccessRule{
		TenantID: tenant, MapServiceID: id, MembershipID: recipient, PublisherID: actor,
		Permission: invokeWMS, Effect: "allow", GrantedAt: time.Now().UTC(),
	}
	return changeServiceAccess(ctx, s.db, "map", id, false, func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "map_service_id"}, {Name: "membership_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"publisher_id", "permission", "effect", "granted_at", "revoked_at"}),
		}).Create(&rule).Error
	})
}

func (s *MapService) RevokeAccess(ctx context.Context, tenant, actor, id, recipient uint) error {
	if err := s.mapOwnedBy(ctx, tenant, actor, id); err != nil {
		return err
	}
	return changeServiceAccess(ctx, s.db, "map", id, false, func(tx *gorm.DB) error {
		return tx.Model(&models.MapAccessRule{}).
			Where("tenant_id = ? AND map_service_id = ? AND membership_id = ? AND revoked_at IS NULL", tenant, id, recipient).
			Update("revoked_at", time.Now().UTC()).Error
	})
}

func (s *MapService) allowMapInvocation(ctx context.Context, row *models.MapService, actor, membership uint, canSelfCheck bool) error {
	a := repository.Actor(ctx)
	if !canSelfCheck || !a.Valid(row.TenantID) || a.Principal != actor || a.Membership != membership {
		return ErrMapDenied
	}
	var count int64
	err := repository.ServiceScope(s.db.WithContext(ctx).Model(&models.MapService{}), a, row.TenantID, "map", true).Where("id=?", row.ID).Count(&count).Error
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrMapDenied
	}
	return nil
}
