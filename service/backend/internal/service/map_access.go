package service

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/addp/common/client"
	serviceauthorization "github.com/addp/service/internal/authorization"
	"github.com/addp/service/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const invokeWMS = serviceauthorization.PermissionServiceDataReadExecute

func (s *MapService) mapOwnedBy(ctx context.Context, tenant, actor, id uint) error {
	var row models.MapService
	if err := s.db.WithContext(ctx).Select("publisher_id").
		Where("tenant_id = ? AND id = ? AND published = ?", tenant, id, true).Take(&row).Error; err != nil {
		return err
	}
	if row.PublisherID != actor {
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
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "map_service_id"}, {Name: "membership_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"publisher_id", "permission", "effect", "granted_at", "revoked_at"}),
	}).Create(&rule).Error
}

func (s *MapService) RevokeAccess(ctx context.Context, tenant, actor, id, recipient uint) error {
	if err := s.mapOwnedBy(ctx, tenant, actor, id); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&models.MapAccessRule{}).
		Where("tenant_id = ? AND map_service_id = ? AND membership_id = ? AND revoked_at IS NULL", tenant, id, recipient).
		Update("revoked_at", time.Now().UTC()).Error
}

func (s *MapService) allowMapInvocation(ctx context.Context, row *models.MapService, actor, membership uint, canSelfCheck bool) error {
	if row.PublisherID == actor {
		if canSelfCheck {
			return nil
		}
		return ErrMapDenied
	}
	var rule models.MapAccessRule
	err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND map_service_id = ? AND membership_id = ? AND permission = ? AND effect = ? AND revoked_at IS NULL",
			row.TenantID, row.ID, membership, invokeWMS, "allow").Take(&rule).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrMapDenied
	}
	return err
}
