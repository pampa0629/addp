package service

import (
	"context"
	"net/http"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The initial owner is recorded as a principal. Never treat this ID as a
// membership ID when resolving the name of a transferred owner.
type ManagementView struct {
	Owner            bool                   `json:"owner"`
	InitialPrincipal uint                   `json:"initial_principal,omitempty,string"`
	CurrentOwner     *client.ServiceMember  `json:"current_owner,omitempty"`
	Managers         []client.ServiceMember `json:"managers"`
}

type Management struct {
	DB     *gorm.DB
	System *client.SystemServiceClient
}

func (s Management) List(ctx context.Context, ref client.APIConsumerServiceReference) (*ManagementView, error) {
	a := repository.Actor(ctx)
	db := s.DB.WithContext(ctx)
	r, err := repository.ResponsibilityFor(db, a, ref.ServiceType, ref.ServiceID, false)
	if err != nil {
		return nil, err
	}
	if !r.Owner && !r.Manager {
		return nil, commonapi.ErrForbidden
	}
	var ids []uint
	err = db.Model(&models.ServiceManager{}).Where("tenant_id=? AND service_type=? AND service_id=?", a.Tenant, ref.ServiceType, ref.ServiceID).Order("membership_id").Pluck("membership_id", &ids).Error
	if err != nil {
		return nil, err
	}
	view := &ManagementView{Owner: r.Owner, InitialPrincipal: r.InitialPrincipal}
	if r.OwnerMembership != 0 {
		ids = append(ids, r.OwnerMembership)
	}
	members := resolveMembers(ctx, s.System.WithTenantID(a.Tenant), ids)
	if r.OwnerMembership != 0 {
		view.CurrentOwner = &members[len(members)-1]
		members = members[:len(members)-1]
	}
	view.Managers = members
	return view, nil
}

func (s Management) Search(ctx context.Context, ref client.APIConsumerServiceReference, term string) ([]client.ServiceMember, error) {
	a := repository.Actor(ctx)
	r, err := repository.ResponsibilityFor(s.DB.WithContext(ctx), a, ref.ServiceType, ref.ServiceID, false)
	if err != nil {
		return nil, err
	}
	if !r.Owner {
		return nil, commonapi.ErrForbidden
	}
	return searchMembers(ctx, s.System.WithTenantID(a.Tenant), term)
}

func (s Management) Change(ctx context.Context, ref client.APIConsumerServiceReference, target string, id uint, assign bool) error {
	a := repository.Actor(ctx)
	if !ref.Valid() || id == 0 || id == a.Membership || (target != "managers" && !(target == "owner" && assign)) {
		return commonapi.ErrBadRequest
	}
	db := s.DB.WithContext(ctx)
	// Reject non-owners before looking up the recipient. Recheck under the
	// definition lock so simultaneous handoffs cannot both succeed.
	if assign {
		r, err := repository.ResponsibilityFor(db, a, ref.ServiceType, ref.ServiceID, false)
		if err != nil {
			return err
		}
		if !r.Owner {
			return commonapi.ErrForbidden
		}
		if err = s.System.WithTenantID(a.Tenant).CheckServiceMapRecipient(ctx, id); err != nil {
			if status, _ := client.SystemAPIStatusCode(err); status == http.StatusForbidden {
				return commonapi.ErrForbidden
			}
			return err
		}
	}
	return db.Transaction(func(tx *gorm.DB) error {
		r, err := repository.ResponsibilityFor(tx, a, ref.ServiceType, ref.ServiceID, true)
		if err != nil {
			return err
		}
		if !r.Owner {
			return commonapi.ErrForbidden
		}
		manager := models.ServiceManager{TenantID: a.Tenant, ServiceType: ref.ServiceType, ServiceID: ref.ServiceID, MembershipID: id}
		if target == "managers" && assign {
			return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&manager).Error
		}
		if err = tx.Delete(&manager).Error; err != nil || target == "managers" {
			return err
		}
		var row any = &models.QueryService{}
		if ref.ServiceType == "map" {
			row = &models.MapService{}
		}
		result := tx.Model(row).Where("tenant_id=? AND id=?", a.Tenant, ref.ServiceID).UpdateColumn("owner_membership_id", id)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return commonapi.ErrConflict
		}
		return nil
	})
}

// Recipient validation may take a network round trip. Serialize the local
// write with transfers and manager removal, without holding locks during RPC.
func changeServiceAccess(ctx context.Context, db *gorm.DB, kind string, id uint, ownerOnly bool, write func(*gorm.DB) error) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r, err := repository.ResponsibilityFor(tx, repository.Actor(ctx), kind, id, true)
		if err != nil {
			return err
		}
		if kind == "map" && !r.Published {
			return gorm.ErrRecordNotFound
		}
		if !r.Owner && (ownerOnly || !r.Manager) {
			return commonapi.ErrForbidden
		}
		return write(tx)
	})
}
