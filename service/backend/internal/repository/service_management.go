package repository

import (
	"context"

	commonapi "github.com/addp/common/api"
	serviceauthorization "github.com/addp/service/internal/authorization"
	"github.com/addp/service/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type actorKey struct{}

func WithActor(ctx context.Context, a models.ServiceActor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

func Actor(ctx context.Context) models.ServiceActor {
	a, _ := ctx.Value(actorKey{}).(models.ServiceActor)
	return a
}

// ServiceScope is applied before counting, sorting and pagination. The outer
// query must be the corresponding service table, never a grant table.
func ServiceScope(db *gorm.DB, a models.ServiceActor, tenant uint, kind string, invoke bool) *gorm.DB {
	if !a.Valid(tenant) || (kind != "query" && kind != "map" && kind != "tile") {
		return db.Where("1=0")
	}
	sub := func(model any) *gorm.DB {
		return db.Session(&gorm.Session{NewDB: true}).Model(model).Where("tenant_id=? AND membership_id=?", tenant, a.Membership)
	}
	managers := sub(&models.ServiceManager{}).Select("service_id").Where("service_type=?", kind)
	creator := "created_by"
	if kind == "map" {
		creator = "COALESCE(NULLIF(created_by,0),publisher_id,0)"
	}
	initial := []uint{a.Principal}
	if a.Administrator {
		initial = append(initial, 0)
	}
	var cond *gorm.DB
	if kind == "tile" {
		// TileService predates owner_membership_id. Its stable first-party owner
		// is created_by, with ServiceManager providing delegated management.
		cond = db.Session(&gorm.Session{NewDB: true}).Where(creator+" IN ? OR id IN (?)", initial, managers)
	} else {
		cond = db.Session(&gorm.Session{NewDB: true}).Where("owner_membership_id=? OR (owner_membership_id=0 AND "+creator+" IN ?) OR id IN (?)", a.Membership, initial, managers)
	}
	if invoke {
		var grants *gorm.DB
		if kind == "query" {
			cond = cond.Or("public_access=?", true)
			grants = sub(&models.QueryAccessRule{}).Select("query_service_id")
		} else if kind == "map" {
			grants = sub(&models.MapAccessRule{}).Select("map_service_id")
		}
		// Tile services do not yet have a per-resource invocation grant table.
		// Their consumer catalog therefore remains limited to owner/manager
		// resources. Do not treat the tenant role permission as a resource grant.
		if grants != nil {
			cond = cond.Or("id IN (?)", grants.Where("permission=? AND effect=? AND revoked_at IS NULL", serviceauthorization.PermissionServiceDataReadExecute, "allow"))
		}
	}
	return db.Where("tenant_id=?", tenant).Where(cond)
}

func ApplicationServices(db *gorm.DB, a models.ServiceActor, kind string) *gorm.DB {
	return db.Model(&models.ApplicationManager{}).Select("service_id").Where("tenant_id=? AND service_type=? AND membership_id=?", a.Tenant, kind, a.Membership)
}

func IsManager(db *gorm.DB, a models.ServiceActor, kind string, id uint) (bool, error) {
	if !a.Valid(a.Tenant) {
		return false, commonapi.ErrForbidden
	}
	var count int64
	err := db.Model(&models.ServiceManager{}).Where("tenant_id=? AND service_type=? AND service_id=? AND membership_id=?", a.Tenant, kind, id, a.Membership).Count(&count).Error
	return count > 0, err
}

type Responsibility struct {
	Owner, Manager                    bool
	InitialPrincipal, OwnerMembership uint
	Published                         bool
}

func ResponsibilityFor(db *gorm.DB, a models.ServiceActor, kind string, id uint, lock bool) (Responsibility, error) {
	var r Responsibility
	if !a.Valid(a.Tenant) {
		return r, commonapi.ErrForbidden
	}
	q := db.Where("tenant_id=? AND id=?", a.Tenant, id)
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	switch kind {
	case "query":
		var item models.QueryService
		if err := q.Select("created_by", "owner_membership_id").Take(&item).Error; err != nil {
			return r, err
		}
		r.InitialPrincipal, r.OwnerMembership = item.CreatedBy, item.OwnerMembershipID
	case "map":
		var item models.MapService
		if err := q.Select("created_by", "publisher_id", "owner_membership_id", "published").Take(&item).Error; err != nil {
			return r, err
		}
		r.InitialPrincipal, r.OwnerMembership, r.Published = item.InitialOwner(), item.OwnerMembershipID, item.Published
	default:
		return r, commonapi.ErrBadRequest
	}
	r.Owner = a.Owns(a.Tenant, r.OwnerMembership, r.InitialPrincipal)
	if r.Owner {
		return r, nil
	}
	var err error
	r.Manager, err = IsManager(db, a, kind, id)
	return r, err
}
