package service

import (
	"context"
	"errors"
	"github.com/addp/common/client"
	serviceauthorization "github.com/addp/service/internal/authorization"
	"github.com/addp/service/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"net/http"
	"strings"
	"time"
)

const invokeQuery = serviceauthorization.PermissionServiceDataReadExecute

var (
	ErrQueryDenied      = errors.New("query service access denied")
	ErrQueryUnavailable = errors.New("query service unavailable")
)

type QueryAccess struct {
	db     *gorm.DB
	system *client.SystemServiceClient
}

func NewQueryAccess(db *gorm.DB, system *client.SystemServiceClient) *QueryAccess {
	return &QueryAccess{db: db, system: system}
}

type QueryAccessGrant struct {
	client.ServiceMember
	GrantedAt time.Time `json:"granted_at"`
}

func (s *QueryAccess) canManage(ctx context.Context, tenant, actor, membership, id uint) error {
	var row models.QueryService
	if err := s.db.WithContext(ctx).Select("created_by").Where("tenant_id = ? AND id = ?", tenant, id).Take(&row).Error; err != nil {
		return err
	}
	if row.CreatedBy == actor {
		return nil
	}
	var manager models.ApplicationManager
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND service_type = ? AND service_id = ? AND membership_id = ?", tenant, models.ConsumerServiceTypeQuery, id, membership).Take(&manager).Error; err != nil {
		return ErrQueryDenied
	}
	return nil
}
func (s *QueryAccess) CanManage(ctx context.Context, tenant, actor, membership, id uint) bool {
	return s.canManage(ctx, tenant, actor, membership, id) == nil
}
func (s *QueryAccess) List(ctx context.Context, tenant, actor, membership, id uint) ([]QueryAccessGrant, error) {
	if err := s.canManage(ctx, tenant, actor, membership, id); err != nil {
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
func (s *QueryAccess) Search(ctx context.Context, tenant, actor, membership, id uint, term string) ([]client.ServiceMember, error) {
	if err := s.canManage(ctx, tenant, actor, membership, id); err != nil {
		return nil, err
	}
	return searchMembers(ctx, s.system.WithTenantID(tenant), strings.TrimSpace(term))
}
func (s *QueryAccess) Change(ctx context.Context, tenant, actor, membership, id, recipient uint, allow bool) error {
	if err := s.canManage(ctx, tenant, actor, membership, id); err != nil {
		return err
	}
	if !allow {
		return s.db.WithContext(ctx).Model(&models.QueryAccessRule{}).Where("tenant_id = ? AND query_service_id = ? AND membership_id = ? AND revoked_at IS NULL", tenant, id, recipient).Update("revoked_at", time.Now().UTC()).Error
	}
	if err := s.system.WithTenantID(tenant).CheckServiceMapRecipient(ctx, recipient); err != nil {
		if status, _ := client.SystemAPIStatusCode(err); status == http.StatusForbidden {
			return ErrQueryDenied
		}
		return ErrQueryUnavailable
	}
	row := models.QueryAccessRule{TenantID: tenant, QueryServiceID: id, MembershipID: recipient, OwnerID: actor, Permission: invokeQuery, Effect: "allow", GrantedAt: time.Now().UTC()}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "query_service_id"}, {Name: "membership_id"}}, DoUpdates: clause.AssignmentColumns([]string{"owner_id", "permission", "effect", "granted_at", "revoked_at"})}).Create(&row).Error
}
func (s *QueryAccess) Allows(ctx context.Context, tenant, membership, id uint) bool {
	if tenant == 0 || membership == 0 {
		return false
	}
	var row models.QueryAccessRule
	err := s.db.WithContext(ctx).Where("tenant_id = ? AND query_service_id = ? AND membership_id = ? AND permission = ? AND effect = ? AND revoked_at IS NULL", tenant, id, membership, invokeQuery, "allow").Take(&row).Error
	return err == nil
}
