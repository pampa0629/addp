package service

import (
	"context"
	"net/http"
	"slices"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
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

func (s *ApplicationAccess) responsibility(ctx context.Context, a ApplicationScope) (repository.Responsibility, error) {
	if !a.Ref.Valid() {
		return repository.Responsibility{}, commonapi.ErrBadRequest
	}
	actor := repository.Actor(ctx)
	if !actor.Valid(a.Tenant) || actor.Principal != a.Principal || actor.Membership != a.Membership {
		return repository.Responsibility{}, commonapi.ErrForbidden
	}
	r, err := repository.ResponsibilityFor(s.db.WithContext(ctx), actor, a.Ref.ServiceType, a.Ref.ServiceID, false)
	if err == nil && a.Ref.ServiceType == "map" && !r.Published {
		return r, gorm.ErrRecordNotFound
	}
	return r, err
}

func (s *ApplicationAccess) scope(ctx context.Context, a ApplicationScope) (*ApplicationAccessView, error) {
	r, err := s.responsibility(ctx, a)
	if err != nil {
		return nil, err
	}
	view := &ApplicationAccessView{Owner: r.Owner}
	var managers []uint
	err = s.db.WithContext(ctx).Model(&models.ApplicationManager{}).Where("tenant_id=? AND service_type=? AND service_id=?", a.Tenant, a.Ref.ServiceType, a.Ref.ServiceID).Order("membership_id").Pluck("membership_id", &managers).Error
	if err != nil {
		return nil, err
	}
	view.CanManage = view.Owner || r.Manager || slices.Contains(managers, a.Membership)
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
		if a.Ref.ServiceType != "query" {
			err = system.SetApplicationGrant(ctx, a.Ref, id, allow)
			break
		}
		// Serialize consumer changes with a publication reviewing the same grants.
		err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			r, e := repository.ResponsibilityFor(tx, repository.Actor(ctx), a.Ref.ServiceType, a.Ref.ServiceID, true)
			if e != nil {
				return e
			}
			if !r.Owner && !r.Manager {
				var count int64
				if e = tx.Model(&models.ApplicationManager{}).Where("tenant_id=? AND service_type=? AND service_id=? AND membership_id=?", a.Tenant, a.Ref.ServiceType, a.Ref.ServiceID, a.Membership).Count(&count).Error; e != nil {
					return e
				}
				if count == 0 {
					return commonapi.ErrForbidden
				}
			}
			return system.SetApplicationGrant(ctx, a.Ref, id, allow)
		})
	case "managers":
		if !view.Owner {
			return commonapi.ErrForbidden
		}
		row := models.ApplicationManager{TenantID: a.Tenant, ServiceType: a.Ref.ServiceType, ServiceID: a.Ref.ServiceID, MembershipID: id}
		if !allow {
			return changeServiceAccess(ctx, s.db, a.Ref.ServiceType, a.Ref.ServiceID, true, func(tx *gorm.DB) error { return tx.Delete(&row).Error })
		}
		if id == a.Membership {
			return commonapi.ErrBadRequest
		}
		if err = system.CheckServiceMapRecipient(ctx, id); err == nil {
			return changeServiceAccess(ctx, s.db, a.Ref.ServiceType, a.Ref.ServiceID, true, func(tx *gorm.DB) error { return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error })
		}
	default:
		return commonapi.ErrBadRequest
	}
	if status, _ := client.SystemAPIStatusCode(err); status == http.StatusForbidden {
		return commonapi.ErrForbidden
	}
	return err
}
