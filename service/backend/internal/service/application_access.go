package service

import (
	"context"
	"net/http"
	"slices"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/service/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ApplicationAccess struct {
	db     *gorm.DB
	system *client.SystemServiceClient
}

func NewApplicationAccess(db *gorm.DB, system *client.SystemServiceClient) *ApplicationAccess {
	return &ApplicationAccess{db, system}
}

type ApplicationScope struct {
	Tenant, Principal, Membership uint
	Ref                           client.APIConsumerServiceReference
}

type ApplicationAccessView struct {
	managerIDs   []uint
	Owner        bool                       `json:"owner"`
	CanManage    bool                       `json:"can_manage"`
	Managers     []client.ServiceMember     `json:"managers,omitempty"`
	Applications []client.ApplicationOption `json:"applications,omitempty"`
}

func (s *ApplicationAccess) isOwner(ctx context.Context, a ApplicationScope) (bool, error) {
	if !a.Ref.Valid() {
		return false, commonapi.ErrBadRequest
	}
	db := s.db.WithContext(ctx).Where("tenant_id=? AND id=?", a.Tenant, a.Ref.ServiceID)
	var owner uint
	var err error
	if a.Ref.ServiceType == "map" {
		err = db.Model(&models.MapService{}).Select("publisher_id").Where("published=?", true).Take(&owner).Error
	} else {
		err = db.Model(&models.QueryService{}).Select("created_by").Take(&owner).Error
	}
	return owner != 0 && owner == a.Principal, err
}

func (s *ApplicationAccess) scope(ctx context.Context, a ApplicationScope) (*ApplicationAccessView, error) {
	owner, err := s.isOwner(ctx, a)
	if err != nil {
		return nil, err
	}
	view := &ApplicationAccessView{Owner: owner}
	var managers []uint
	err = s.db.WithContext(ctx).Model(&models.ApplicationManager{}).Where("tenant_id=? AND service_type=? AND service_id=?", a.Tenant, a.Ref.ServiceType, a.Ref.ServiceID).Order("membership_id").Pluck("membership_id", &managers).Error
	if err != nil {
		return nil, err
	}
	view.CanManage = view.Owner || slices.Contains(managers, a.Membership)
	if view.Owner {
		view.managerIDs = managers
	}
	return view, nil
}

func (s *ApplicationAccess) List(ctx context.Context, a ApplicationScope) (*ApplicationAccessView, error) {
	view, err := s.scope(ctx, a)
	if err != nil || !view.CanManage {
		return view, err
	}
	system := s.system.WithTenantID(a.Tenant)
	view.Applications, err = system.ServiceApplications(ctx, a.Ref)
	if err == nil && len(view.managerIDs) > 0 {
		view.Managers = resolveMembers(ctx, system, view.managerIDs)
	}
	return view, err
}

func (s *ApplicationAccess) Change(ctx context.Context, a ApplicationScope, target string, id uint, allow bool) error {
	view, err := s.scope(ctx, a)
	if err != nil {
		return err
	}
	if !view.CanManage {
		return commonapi.ErrForbidden
	}
	system := s.system.WithTenantID(a.Tenant)
	switch target {
	case "consumers":
		err = system.SetApplicationGrant(ctx, a.Ref, id, allow)
	case "managers":
		if !view.Owner {
			return commonapi.ErrForbidden
		}
		row := models.ApplicationManager{TenantID: a.Tenant, ServiceType: a.Ref.ServiceType, ServiceID: a.Ref.ServiceID, MembershipID: id}
		if !allow {
			return s.db.WithContext(ctx).Delete(&row).Error
		}
		if id == a.Membership {
			return commonapi.ErrBadRequest
		}
		if err = system.CheckServiceMapRecipient(ctx, id); err == nil {
			return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
		}
	default:
		return commonapi.ErrBadRequest
	}
	if status, _ := client.SystemAPIStatusCode(err); status == http.StatusForbidden {
		return commonapi.ErrForbidden
	}
	return err
}
