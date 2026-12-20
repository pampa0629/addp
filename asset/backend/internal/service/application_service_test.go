package service

import (
	"context"
	"testing"
	"time"

	"github.com/addp/asset/internal/models"
	"gorm.io/gorm"
)

func seedApplicationRequest(t *testing.T, db *gorm.DB) *CreateApplicationReq {
	t.Helper()
	typeDefinition := models.TypeDefinition{TenantID: 0, Name: "Application", Code: "application", Enabled: true}
	if err := db.Create(&typeDefinition).Error; err != nil {
		t.Fatal(err)
	}
	asset := models.Asset{TenantID: 7, Name: "Orders application", TypeID: typeDefinition.ID, Status: "published", OwnerID: 1, CreatedBy: 1}
	if err := db.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	return &CreateApplicationReq{AssetID: asset.ID, Reason: "need"}
}

func TestApplicationServiceRejectsDuplicatesBeforeAndAfterApproval(t *testing.T) {
	db := openGrantFulfillmentTestDB(t)
	request := seedApplicationRequest(t, db)
	service := NewApplicationService(db, NewAuthorizationService(db))
	first, err := service.Create(7, 9, request)
	if err != nil {
		t.Fatalf("first Create() error = %v", err)
	}
	if _, err := service.Create(7, 9, request); err == nil {
		t.Fatal("duplicate pending application was accepted")
	}
	if err := service.Approve(7, 11, first.ID, &ApproveApplicationReq{}); err != nil {
		t.Fatalf("Approve() error = %v", err)
	}
	if _, err := service.Create(7, 9, request); err == nil {
		t.Fatal("application with pending authorization was accepted")
	}
}

func TestApplicationConcurrencyAgainstPostgres(t *testing.T) {
	db := openAssetServicePostgresTestDB(t)
	request := seedApplicationRequest(t, db)
	var appID int64
	for _, step := range []struct {
		name      string
		wantError string
	}{
		{"create", "已有待审核申请，请勿重复提交"},
		{"approve", "已有有效授权，无需重复申请"},
	} {
		// Keep the first operation uncommitted. The second connection must wait
		// for that exact transaction, then check the newly committed state.
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		holder := db.WithContext(ctx).Begin()
		defer holder.Rollback()
		first := NewApplicationService(holder, nil)
		if step.name == "create" {
			app, err := first.Create(7, 9, request)
			if err != nil {
				t.Fatal(err)
			}
			appID = app.ID
		} else if err := first.Approve(7, 11, appID, &ApproveApplicationReq{}); err != nil {
			t.Fatal(err)
		}

		contender := db.WithContext(ctx).Begin()
		defer contender.Rollback()
		var pid int
		if err := contender.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := NewApplicationService(contender, nil).Create(7, 9, request)
			done <- err
		}()
		for {
			var waiting bool
			if err := holder.Raw("SELECT pg_backend_pid() = ANY(pg_blocking_pids(?))", pid).Scan(&waiting).Error; err != nil {
				t.Fatal(err)
			}
			if waiting {
				break
			}
			select {
			case err := <-done:
				t.Fatalf("duplicate did not wait for %s: %v", step.name, err)
			case <-time.After(10 * time.Millisecond):
			}
		}
		if err := holder.Commit().Error; err != nil {
			t.Fatal(err)
		}
		if err := <-done; err == nil || err.Error() != step.wantError {
			t.Fatalf("duplicate after %s: %v, want %s", step.name, err, step.wantError)
		}
		if err := contender.Commit().Error; err != nil {
			t.Fatal(err)
		}
		cancel()
	}
	var apps []models.Application
	if err := db.Find(&apps).Error; err != nil {
		t.Fatal(err)
	}
	var grants []models.Authorization
	if err := db.Find(&grants).Error; err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].Status != "approved" || len(grants) != 1 || grants[0].ApplicationID == nil || *grants[0].ApplicationID != appID || grants[0].Status != models.AuthorizationStatusPending {
		t.Fatalf("unexpected committed state: applications=%+v grants=%+v", apps, grants)
	}
}
