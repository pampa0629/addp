package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/addp/common/engine/workflowaccess"
	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/repository"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestIntegrationPostgresManagerGRIBStageIVPersistsCOGProfile(t *testing.T) {
	if os.Getenv("ADDP_POSTGRES_INTEGRATION") != "1" {
		t.Skip("run make test-manager-postgres")
	}
	db, err := gorm.Open(postgres.Open(os.Getenv("MANAGER_POSTGRES_TEST_DSN")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() {
		if err := tx.Rollback().Error; err != nil {
			t.Error(err)
		}
	})
	if err := tx.AutoMigrate(&models.RasterCOG{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewRasterCOGRepository(tx)
	for _, profile := range []string{GRIBStageIVMapProfile, GRIBStageIVAlaskaMapProfile} {
		pending := &models.RasterCOG{
			TenantID: 1, ItemFingerprint: uuid.NewString(), SourceEngineID: 1, SourceProfile: profile,
			TargetKind: models.RasterCOGTargetKindMinIO, StorageRef: "stage-iv-test", Status: models.RasterCOGStatusBuilding,
		}
		if err := repo.Create(t.Context(), pending); err != nil {
			t.Fatalf("persist Stage IV generation: %v", err)
		}
		stored, err := repo.GetByID(t.Context(), pending.ID, pending.TenantID)
		if err != nil || stored.SourceProfile != profile {
			t.Fatalf("read Stage IV generation: %+v, %v", stored, err)
		}
	}
}

func TestGRIBMapCacheIdentityIncludesProfileMessageAndCurrentSourceVersion(t *testing.T) {
	version := "sha256:" + strings.Repeat("a", 64)
	info := map[string]interface{}{"scan_complete": true, "encoding": "GRIB2", "source_version": version}
	attrs := map[string]interface{}{
		"item":        map[string]interface{}{"format": "grib", "layout": "single", "data_type": "container"},
		"format_info": map[string]interface{}{"grib": info},
		"type_info": map[string]interface{}{"container": map[string]interface{}{"resource_count": 1, "children": []map[string]interface{}{
			{"name": "message-1", "format": "grib", "child_kind": "array", "native": map[string]interface{}{"map_profile": GRIBTemperatureMapProfile}},
			{"name": "message-2", "format": "grib", "child_kind": "array", "native": map[string]interface{}{"map_profile": GRIBPrecipitationMapProfile}},
			{"name": "message-3", "format": "grib", "child_kind": "array", "native": map[string]interface{}{}},
			{"name": "message-4", "format": "grib", "child_kind": "array", "native": map[string]interface{}{"map_profile": GRIBStageIVMapProfile}},
			{"name": "message-5", "format": "grib", "child_kind": "array", "native": map[string]interface{}{"map_profile": GRIBStageIVAlaskaMapProfile}},
		}}},
	}
	first := GRIBRasterQuickViewSource(attrs, "message-1")
	second := GRIBRasterQuickViewSource(attrs, "message-2")
	if first == nil || second == nil || GRIBRasterQuickViewSource(attrs, "message-3") != nil || GRIBRasterQuickViewSource(attrs, "message-01") != nil {
		t.Fatal("GRIB map did not enforce the selected native profile")
	}
	result := &models.RasterCOG{ID: 52, Status: models.RasterCOGStatusReady, SourceProfile: GRIBTemperatureMapProfile,
		Metadata: commonModels.JSONMap{"grib_map": commonModels.JSONMap{"message": first.Message, "source_version": first.SourceVersion}}}
	if !rasterCOGFactsMatch(result, QuickViewIdentity{}, first, 14) || rasterCOGFactsMatch(result, QuickViewIdentity{}, second, 14) {
		t.Fatal("raster COG crossed GRIB message identity")
	}
	mapInfo := renderInfoFromRasterCOG(result, first)
	if mapInfo.RasterMessage != first.Message || mapInfo.RasterSourceVersion != version || mapInfo.MapProfile != GRIBTemperatureMapProfile ||
		mapInfo.PreviewURL != "/api/v1/manager/raster_cog/52/content?source_version="+version || mapInfo.ExtentSRID != 0 {
		t.Fatalf("unexpected GRIB map delivery: %+v", mapInfo)
	}
	mismatched := *first
	mismatched.Profile = GRIBPrecipitationMapProfile
	if rasterCOGFactsMatch(result, QuickViewIdentity{}, &mismatched, 14) {
		t.Fatal("raster COG crossed GRIB map profiles")
	}
	result.SourceProfile = GRIBPrecipitationMapProfile
	result.Metadata["grib_map"] = commonModels.JSONMap{"message": second.Message, "source_version": second.SourceVersion}
	precipitation := renderInfoFromRasterCOG(result, second)
	if second.Profile != GRIBPrecipitationMapProfile || !rasterCOGFactsMatch(result, QuickViewIdentity{}, second, 14) ||
		precipitation.MapProfile != GRIBPrecipitationMapProfile || precipitation.PreviewURL != mapInfo.PreviewURL {
		t.Fatalf("unexpected precipitation delivery: %+v", precipitation)
	}
	stageIV := GRIBRasterQuickViewSource(attrs, "message-4")
	if stageIV == nil || stageIV.Width != 1121 || stageIV.Height != 881 || stageIV.ExtentSRID != 0 ||
		stageIV.SourceCRS != "ADDP:NOAA_STAGE_IV_CONUS" || len(stageIV.Extent) != 4 ||
		stageIV.Extent[2]-stageIV.Extent[0] != 1121*4762.5 || stageIV.Extent[3]-stageIV.Extent[1] != 881*4762.5 {
		t.Fatalf("unexpected Stage IV grid: %+v", stageIV)
	}
	if rasterCOGFactsMatch(result, QuickViewIdentity{}, stageIV, 14) {
		t.Fatal("existing precipitation COG matched Stage IV")
	}
	alaska := GRIBRasterQuickViewSource(attrs, "message-5")
	if alaska == nil || alaska.Width != 460 || alaska.Height != 530 || alaska.ExtentSRID != 0 ||
		alaska.SourceCRS != "ADDP:NOAA_STAGE_IV_AK" || len(alaska.Extent) != 4 ||
		alaska.Extent[0] != -3290844.638124831 || alaska.Extent[3] != -1004979.8863076605 ||
		alaska.Extent[2]-alaska.Extent[0] != 460*4762.5 || alaska.Extent[3]-alaska.Extent[1] != 530*4762.5 {
		t.Fatalf("unexpected Alaska Stage IV grid: %+v", alaska)
	}
	result.SourceProfile = GRIBStageIVAlaskaMapProfile
	result.Metadata["grib_map"] = commonModels.JSONMap{"message": alaska.Message, "source_version": version}
	if !rasterCOGFactsMatch(result, QuickViewIdentity{}, alaska, 14) || rasterCOGFactsMatch(result, QuickViewIdentity{}, stageIV, 14) {
		t.Fatal("Stage IV COG crossed regional profiles")
	}
	result.SourceProfile = GRIBPrecipitationMapProfile
	result.Metadata["grib_map"] = commonModels.JSONMap{"message": second.Message, "source_version": version}
	info["source_version"] = "sha256:" + strings.Repeat("b", 64)
	if rasterCOGFactsMatch(result, QuickViewIdentity{}, GRIBRasterQuickViewSource(attrs, "message-2"), 14) {
		t.Fatal("raster COG crossed committed GRIB source version")
	}
}

func TestGRIBCOGStagesOnlyItsExactContainer(t *testing.T) {
	for _, fixture := range []struct {
		name, taskType, kind      string
		addIndex, conversionFails bool
	}{
		{name: "single GRIB", taskType: commonExecution.TaskTypeRasterCOGGeneration, kind: workflowaccess.KindFile},
		{name: "conversion failure", taskType: commonExecution.TaskTypeRasterCOGGeneration, kind: workflowaccess.KindFile, conversionFails: true},
		{name: "GLB purpose", taskType: commonExecution.TaskTypeModel3DGLBGeneration, kind: workflowaccess.KindFile},
		{name: "directory", taskType: commonExecution.TaskTypeRasterCOGGeneration, kind: workflowaccess.KindDirectory},
		{name: "external index", taskType: commonExecution.TaskTypeRasterCOGGeneration, kind: workflowaccess.KindFile, addIndex: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			store := &stagingModelStore{}
			owner := &rasterInputOwnerFixture{}
			stager := fileSourceStager{
				objectStore: store, taskType: fixture.taskType, defaultBucket: "manager",
				minioEndpoint: "127.0.0.1:19000", minioAccessKey: "test", minioSecretKey: "secret",
			}
			lease := commonExecution.Lease{TenantID: 7, ExecutionID: uuid.NewString(), Attempt: 1}
			main := stagingModelFile("forecast.GRIB2", "example GRIB bytes")
			main.Role = "container"
			files := []fileStagingFile{main}
			if fixture.addIndex {
				files = append(files, stagingModelFile("forecast.GRIB2.idx", "index"))
			}
			conversionErr := errors.New("conversion failed")
			consumed := false
			err := stager.withSource(t.Context(), lease, "grib", fixture.kind, main.RelativePath, files, owner, func(_ context.Context, source workflowaccess.Source) error {
				consumed = true
				if source.Format != "grib" || source.Kind != workflowaccess.KindFile || source.Entrypoint != "" || len(source.RelatedFiles) != 0 {
					t.Error("expected exact GRIB file without an entrypoint override or related files")
				}
				if !owner.prepared || len(owner.preparation.Objects) != 1 || store.objects["manager/"+source.Access.Object] != "example GRIB bytes" ||
					!strings.HasPrefix(source.Access.Object, "temp/raster-input/tenant_7/"+lease.ExecutionID+"/") ||
					!strings.HasSuffix(source.Access.Object, "/forecast.GRIB2") {
					t.Error("incorrect ownership or staged GRIB object")
				}
				if fixture.conversionFails {
					return conversionErr
				}
				return nil
			})
			wantConsumed := fixture.taskType == commonExecution.TaskTypeRasterCOGGeneration && fixture.kind == workflowaccess.KindFile && !fixture.addIndex
			if consumed != wantConsumed {
				t.Fatalf("consumed=%v, want %v: %v", consumed, wantConsumed, err)
			}
			if wantConsumed {
				if (fixture.conversionFails && !errors.Is(err, conversionErr)) || (!fixture.conversionFails && err != nil) ||
					!owner.finished || !owner.settled || !owner.cleaned || store.puts != 1 || len(store.objects) != 0 {
					t.Fatalf("missing conversion or cleanup evidence: err=%v owner=%+v objects=%v", err, owner, store.objects)
				}
			} else if err == nil || owner.prepared || store.puts != 0 {
				t.Fatalf("invalid input reached staging: err=%v owner=%+v puts=%d", err, owner, store.puts)
			}
		})
	}
}
