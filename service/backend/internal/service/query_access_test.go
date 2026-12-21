package service

import (
	"context"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
)

func TestQueryAccessAllowsGrantAndRevoke(t *testing.T) {
	db := openQueryServiceCreateTestDB(t)
	if err := db.AutoMigrate(&models.QueryAccessRule{}, &models.ApplicationManager{}, &models.ServiceManager{}); err != nil {
		t.Fatal(err)
	}
	query := &models.QueryService{
		TenantID: 7, ServiceName: "member-query-access", Title: "Member query access",
		ConfigType: "sql", DataConfig: models.JSONB{}, Protocols: models.JSONB{},
		Status: "active", CreatedBy: 11,
	}
	if err := db.Create(query).Error; err != nil {
		t.Fatal(err)
	}
	access := NewQueryAccess(db, nil)
	caller := models.ServiceActor{Tenant: 7, Principal: 99, Membership: 23}
	otherTenant := models.ServiceActor{Tenant: 8, Principal: 99, Membership: 23}
	grant := &models.QueryAccessRule{
		TenantID: 7, QueryServiceID: query.ID, MembershipID: 23, OwnerID: 11,
		Permission: invokeQuery, Effect: "allow", GrantedAt: time.Now().UTC(),
	}
	if err := db.Create(grant).Error; err != nil {
		t.Fatal(err)
	}
	if !access.Allows(context.Background(), caller, query.ID) {
		t.Fatal("active member grant should allow query execution")
	}
	if access.Allows(context.Background(), otherTenant, query.ID) {
		t.Fatal("grant must not cross tenant boundary")
	}
	if err := db.Create(&models.ApplicationManager{TenantID: 7, ServiceType: models.ConsumerServiceTypeQuery, ServiceID: query.ID, MembershipID: 31}).Error; err != nil {
		t.Fatal(err)
	}
	if err := access.Change(repository.WithActor(t.Context(), models.ServiceActor{Tenant: 7, Principal: 99, Membership: 31}), 7, 99, query.ID, 23, false); !errors.Is(err, commonapi.ErrForbidden) || !access.Allows(t.Context(), caller, query.ID) {
		t.Fatal("application manager changed member access")
	}
	if err := access.Change(repository.WithActor(t.Context(), models.ServiceActor{Tenant: 7, Principal: 11, Membership: 1}), 7, 11, query.ID, 23, false); err != nil {
		t.Fatal(err)
	}
	if access.Allows(context.Background(), caller, query.ID) {
		t.Fatal("revoked member grant should deny query execution")
	}
}
