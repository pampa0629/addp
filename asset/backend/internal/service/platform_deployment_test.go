package service

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/addp/asset/internal/models"
	"github.com/addp/asset/internal/repository"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestInstalledAssetCategories(t *testing.T) {
	if os.Getenv("ADDP_TEST_ASSET_DEPLOYMENT") != "1" {
		t.Skip("requires isolated Asset deployment")
	}
	cfg := database.Config{Host: os.Getenv("POSTGRES_HOST"), Port: os.Getenv("POSTGRES_PORT"), DBName: os.Getenv("POSTGRES_DB"), Schema: "asset"}
	db, err := bootstrap.OpenPlatformRuntime(cfg, "asset", &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	types, err := NewTypeService(db).ListTypes(77)
	if err != nil || len(types) != 6 {
		t.Fatalf("installed asset types=%d err=%v", len(types), err)
	}
	svc := NewCategoryService(db)
	root, err := svc.Create(77, &CreateAssetCategoryRequest{Name: "业务"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := svc.Create(77, &CreateAssetCategoryRequest{Name: "订单", ParentID: &root.ID})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := svc.GetTree(77)
	if err != nil || len(tree) != 1 || len(tree[0].Children) != 1 || tree[0].Children[0].ID != child.ID {
		t.Fatalf("category readback: %+v err=%v", tree, err)
	}
	if _, err := svc.Get(78, child.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("cross-tenant read: %v", err)
	}
	if err := db.Create(&models.AssetCategory{TenantID: 77, Name: root.Name}).Error; err == nil {
		t.Fatal("database accepted duplicate root")
	}
	if _, err := svc.Create(78, &CreateAssetCategoryRequest{Name: root.Name}); err != nil {
		t.Fatal(err)
	}
	t.Logf("seed types=%d root=%d child=%d; same-name roots remain tenant scoped", len(types), root.ID, child.ID)

	t.Run("ServiceAuthorizationUpgrade", func(t *testing.T) {
		installer, err := bootstrap.OpenPlatformInstallation(cfg, "asset")
		if err != nil {
			t.Fatal(err)
		}
		installPool, err := installer.DB()
		if err != nil {
			t.Fatal(err)
		}
		defer installPool.Close()

		// Reconstruct the v2 restriction on a disposable installation.
		drop := "DROP CONSTRAINT ck_asset_authorization_target"
		if db.Dialector.Name() == "mysql" {
			drop = "DROP CHECK ck_asset_authorization_target_v3"
		}
		if err := installer.Exec("ALTER TABLE asset.authorizations " + drop +
			", ADD CONSTRAINT ck_asset_authorization_target CHECK (target_resource_type <> 'tile_service')").Error; err != nil {
			t.Fatal(err)
		}
		if err := installer.Exec("UPDATE asset.startup_schema_revision SET version = 2").Error; err != nil {
			t.Fatal(err)
		}
		var typ models.TypeDefinition
		if err := db.Where("code = ?", "service").First(&typ).Error; err != nil {
			t.Fatal(err)
		}
		apps := NewApplicationService(db, NewAuthorizationService(db))
		approve := func(key, id string) int64 {
			t.Helper()
			asset := models.Asset{TenantID: 77, TypeID: typ.ID, Name: key, Status: "published", OwnerID: 11, CreatedBy: 11}
			if err := db.Create(&asset).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&models.AssetOffering{TenantID: 77, AssetID: asset.ID, OfferingKey: key,
				ProviderModule: "service", ResourceType: key + "_service", ResourceIdentity: id,
				ResourceVersion: "1", ContractFingerprint: "sha256:" + key}).Error; err != nil {
				t.Fatal(err)
			}
			app, err := apps.CreateForMembership(77, 12, 42, &CreateApplicationReq{AssetID: asset.ID, Reason: key})
			if err != nil {
				t.Fatal(err)
			}
			if err := apps.Approve(77, 11, app.ID, &ApproveApplicationReq{}); err != nil {
				t.Fatal(err)
			}
			return asset.ID
		}
		queryID := approve("query", "52")
		if err := repository.PrepareDatabase(installer, func(tx *gorm.DB) error { return NewTypeService(tx).SeedBuiltinTypes() }); err != nil {
			t.Fatal(err)
		}
		if err := schema.Require(db, "asset", repository.SchemaVersion); err != nil {
			t.Fatal(err)
		}
		tileID := approve("tile", "53")
		for id, want := range map[int64]string{queryID: "52", tileID: "53"} {
			got, err := apps.ConsumerStatus(77, 12, id)
			if err != nil || got.Status != "fulfilling" || got.TargetModule != "service" || got.TargetResourceID != want || got.OpenPath != "" {
				t.Fatalf("pending service %d: %+v err=%v", id, got, err)
			}
		}
		for _, bad := range []map[string]any{
			{"target_resource_id": "053"}, {"target_resource_id": "0"},
			{"target_module": "workbench"}, {"target_resource_type": "unknown"},
		} {
			err := db.Model(&models.Authorization{}).Where("asset_id = ?", tileID).Updates(bad).Error
			if err == nil || !strings.Contains(err.Error(), "ck_asset_authorization_target") {
				t.Fatalf("expected target check to reject %v, got %v", bad, err)
			}
		}
	})

	t.Run("ApplicationOpenPath", func(t *testing.T) {
		var typ models.TypeDefinition
		if err := db.Where("code = ?", "application").First(&typ).Error; err != nil {
			t.Fatal(err)
		}
		asset := models.Asset{TenantID: 77, TypeID: typ.ID, Name: "数据应用", Status: "published", OwnerID: 11, CreatedBy: 11}
		if err := db.Create(&asset).Error; err != nil {
			t.Fatal(err)
		}
		apps := NewApplicationService(db, NewAuthorizationService(db))
		app, err := apps.Create(77, 12, &CreateApplicationReq{AssetID: asset.ID, Reason: "使用工作台应用"})
		if err != nil {
			t.Fatal(err)
		}
		if err := apps.Approve(77, 11, app.ID, &ApproveApplicationReq{}); err != nil {
			t.Fatal(err)
		}
		check := func(want string) {
			t.Helper()
			params := ApplicationListParams{AssetID: asset.ID}
			rows, total, err := apps.ListForApplicant(77, 12, params)
			if err != nil || total != 1 || len(rows) != 1 || rows[0].ID != app.ID || rows[0].OpenPath != want {
				t.Fatalf("applicant list: rows=%+v total=%d err=%v, want path %q", rows, total, err, want)
			}
			detail, err := apps.Get(77, app.ID)
			if err != nil || detail.OpenPath != want {
				t.Fatalf("application detail: %+v err=%v, want path %q", detail, err, want)
			}
		}
		check("")
		resourceID := uuid.NewString()
		if err := db.Model(&models.Authorization{}).Where("application_id=?", app.ID).Updates(map[string]any{
			"status": models.AuthorizationStatusEffective, "fulfilled_at": time.Now().UTC(),
			"target_module": grantTargetModuleWorkbench, "target_resource_type": grantTargetResourceDataApplication, "target_resource_id": resourceID,
		}).Error; err != nil {
			t.Fatal(err)
		}
		check("/data-apps/" + resourceID)
		tileResourceID := "53"
		if err := db.Model(&models.Authorization{}).Where("application_id=?", app.ID).Updates(map[string]any{
			"target_module": "service", "target_resource_type": "tile_service", "target_resource_id": tileResourceID,
		}).Error; err != nil {
			t.Fatal(err)
		}
		check("/module-ui/onemap/")
		accessStatus, err := apps.ConsumerStatus(77, 12, asset.ID)
		if err != nil || accessStatus.Status != models.AuthorizationStatusEffective || accessStatus.OpenPath != "/module-ui/onemap/" || accessStatus.TargetResourceType != "tile_service" || accessStatus.TargetResourceID != tileResourceID {
			t.Fatalf("tile consumer status: %+v err=%v", accessStatus, err)
		}
		ratings := NewRatingService(db)
		t.Run("RatingCreateOnce", func(t *testing.T) {
			first, err := ratings.Create(77, 12, asset.ID, &RatingWriteReq{Score: 4, Tags: []string{"content"}})
			if err != nil {
				t.Fatal(err)
			}
			_, err = ratings.Create(77, 12, asset.ID, &RatingWriteReq{Score: 1, Comment: "second submission"})
			if !errors.Is(err, ErrRatingAlreadyExists) {
				t.Fatalf("duplicate creation: got %v, want already exists", err)
			}
			stored, err := ratings.GetByUser(77, 12, asset.ID)
			if err != nil || stored == nil || stored.ID != first.ID || stored.Score != 4 || len(stored.Tags) != 1 || stored.Tags[0] != "content" || stored.Comment != "" {
				t.Fatalf("first rating after duplicate: %+v, %v", stored, err)
			}
			if _, err := ratings.Update(77, 12, asset.ID, &RatingWriteReq{Score: 5}); err != nil {
				t.Fatal(err)
			}
		})
		other, total, err := apps.ListForApplicant(77, 13, ApplicationListParams{AssetID: asset.ID})
		if err != nil || total != 0 || len(other) != 0 {
			t.Fatalf("other applicant: rows=%+v total=%d err=%v", other, total, err)
		}
		if err := apps.RevokeByApplication(77, 11, app.ID); err != nil {
			t.Fatal(err)
		}
		check("")
		if _, err := ratings.Update(77, 12, asset.ID, &RatingWriteReq{Score: 2}); !errors.Is(err, ErrRatingAccessDenied) {
			t.Fatalf("rating after authorization revocation: got %v", err)
		}
	})
}
