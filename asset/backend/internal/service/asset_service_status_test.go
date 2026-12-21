package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/asset/internal/models"
	commonClient "github.com/addp/common/client"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestAssetPublicationDuringConcurrentEdit(t *testing.T) {
	for _, mode := range []string{"unrelated field", "component replacement", "batch replacement"} {
		t.Run(mode, func(t *testing.T) { testPublishDuringEdit(t, openAssetAggregateTestDB(t), mode) })
	}
}

func TestAssetPublicationDuringConcurrentEditAgainstPostgres(t *testing.T) {
	testPublishDuringEdit(t, openAssetServicePostgresTestDB(t), "batch replacement")
}

func testPublishDuringEdit(t *testing.T, db *gorm.DB, mode string) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	typeDefinition := models.TypeDefinition{TenantID: 0, Name: "Dataset", Code: "dataset", Enabled: true}
	if err := db.Create(&typeDefinition).Error; err != nil {
		t.Fatal(err)
	}
	entryID := uuid.New()
	blockValidation := atomic.Bool{}
	validationStarted := make(chan struct{})
	continueValidation := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/v1/catalog/runtime/references/resolve" {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		var payload struct {
			IDs []string `json:"ids"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		if blockValidation.CompareAndSwap(true, false) {
			close(validationStarted)
			select {
			case <-continueValidation:
			case <-ctx.Done():
				return
			}
		}
		results := make([]map[string]any, 0, len(payload.IDs))
		for _, id := range payload.IDs {
			results = append(results, map[string]any{
				"id": id, "found": true, "selectable": true, "publishable": true, "version": "1",
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	t.Cleanup(server.Close)
	tokens := commonClient.ServiceTokenProviderFunc(func(_ context.Context, tenantID uint) (string, error) {
		return "asset-tenant-token", nil
	})
	service := NewAssetService(db, commonClient.NewCatalogClient(server.URL, tokens, server.Client()), nil)
	created, err := service.Create(ctx, 7, 11, &CreateAssetReq{
		Name: "Orders product", TypeID: typeDefinition.ID,
		Components: []AssetComponentInput{{CatalogEntryID: entryID.String(), Role: models.AssetComponentRolePrimary}},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	ids := []int64{created.ID}
	if mode == "batch replacement" {
		other, err := service.Create(ctx, 7, 11, &CreateAssetReq{
			Name: "Other", TypeID: typeDefinition.ID,
			Components: []AssetComponentInput{{CatalogEntryID: uuid.NewString(), Role: models.AssetComponentRolePrimary}},
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, other.ID)
	}
	blockValidation.Store(true)
	publishErr := make(chan error, 1)
	go func() {
		if len(ids) == 1 {
			publishErr <- service.Publish(ctx, 7, created.ID)
			return
		}
		n, err := service.BatchPublish(ctx, 7, ids)
		if n != 0 {
			t.Errorf("batch reported %d published assets on conflict", n)
		}
		publishErr <- err
	}()
	select {
	case <-validationStarted:
	case err := <-publishErr:
		t.Fatalf("publication finished before Catalog validation: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	replacement := uuid.New()
	if mode == "unrelated field" {
		err = db.Model(&models.Asset{}).Where("id = ? AND tenant_id = ?", created.ID, 7).Update("description", "edited while publishing").Error
	} else {
		_, err = service.Update(ctx, 7, created.ID, 11, &UpdateAssetReq{
			Name: created.Name, TypeID: created.TypeID, Version: created.Version,
			Components: []AssetComponentInput{{CatalogEntryID: replacement.String(), Role: models.AssetComponentRolePrimary}},
		})
	}
	close(continueValidation)
	publishResult := <-publishErr
	if err != nil {
		t.Fatalf("concurrent edit: %v", err)
	}
	saved, err := service.Get(7, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "unrelated field" {
		if publishResult != nil || saved.Status != "published" || saved.Description != "edited while publishing" {
			t.Fatalf("published asset = %#v, error = %v", saved, publishResult)
		}
		return
	}
	if !errors.Is(publishResult, ErrAssetVersionConflict) || saved.Version != created.Version+1 || len(saved.Components) != 1 || saved.Components[0].CatalogEntryID != replacement {
		t.Fatalf("stale publication: asset=%#v, err=%v", saved, publishResult)
	}
	for _, id := range ids {
		current, err := service.Get(7, id)
		if err != nil || current.Status != "draft" || current.PublishedAt != nil {
			t.Fatalf("expected unmodified draft, got %#v, err=%v", current, err)
		}
	}
	if len(ids) > 1 {
		if n, err := service.BatchPublish(ctx, 7, ids); err != nil || n != len(ids) {
			t.Fatalf("fresh batch publication: affected=%d err=%v", n, err)
		}
	}
}
