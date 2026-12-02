package repository_test

import (
	"errors"
	"testing"

	"github.com/addp/common/engine/plugins/icebergrest"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
)

func TestIcebergWarehouseOwnershipAgainstPostgres(t *testing.T) {
	db, ctx := moduleRegistryTestDB(t)
	repo := repository.NewEngineRepository(db)
	tenant := uint(7)
	store := models.Engine{TenantID: &tenant, Name: "Business MinIO", EngineType: "minio", LifecycleState: models.EngineLifecycleActive,
		ConnectionInfo: models.ConnectionInfo{"host": "storage", "port": 9000}}
	if err := repo.Create(&store); err != nil {
		t.Fatal(err)
	}
	claim := func(name, prefix string) error {
		return repo.Create(&models.Engine{Name: name, EngineType: icebergrest.Type, TenantID: &tenant, LifecycleState: models.EngineLifecycleActive,
			ConnectionInfo: models.ConnectionInfo{"catalog_uri": "https://catalog.example", "warehouse": name, "storage_engine_id": store.ID, "bucket": "lake", "prefix": prefix}})
	}
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, prefix := range []string{"sales", "sales/daily"} {
		go func() {
			<-start
			results <- claim(prefix, prefix)
		}()
	}
	close(start)
	var successes, conflicts int
	for range 2 {
		err := <-results
		var overlap *repository.WarehouseOverlap
		switch {
		case err == nil:
			successes++
		case errors.As(err, &overlap) && overlap.Bucket == "lake" && overlap.Catalog != "":
			conflicts++
		default:
			t.Fatalf("unexpected registration result: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("overlapping registrations: %d committed, %d conflicts", successes, conflicts)
	}
	if err := claim("archive", "sales_archive"); err != nil {
		t.Fatal(err)
	}
	if err := repo.PopulateCatalogWarehouses(ctx, &store); err != nil || len(store.CatalogWarehouses) != 2 ||
		!store.CatalogOwnsObject("lake", "sales/daily/part.parquet") || store.CatalogOwnsObject("lake", "sales2/part.parquet") {
		t.Fatalf("storage ownership projection: %v, %v", store.CatalogWarehouses, err)
	}
	other := tenant + 1
	store.TenantID = &other
	if err := repo.PopulateCatalogWarehouses(ctx, &store); err != nil || len(store.CatalogWarehouses) != 0 {
		t.Fatalf("cross-tenant projection %v: %v", store.CatalogWarehouses, err)
	}
}
