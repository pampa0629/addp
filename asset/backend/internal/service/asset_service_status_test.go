package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/addp/asset/internal/models"
	commonClient "github.com/addp/common/client"
	"github.com/google/uuid"
)

func TestPublishDoesNotOverwriteConcurrentAssetEdits(t *testing.T) {
	db := openAssetAggregateTestDB(t)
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
		if blockValidation.Load() {
			close(validationStarted)
			<-continueValidation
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
	created, err := service.Create(context.Background(), 7, 11, &CreateAssetReq{
		Name: "Orders product", TypeID: typeDefinition.ID,
		Components: []AssetComponentInput{{CatalogEntryID: entryID.String(), Role: models.AssetComponentRolePrimary}},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	blockValidation.Store(true)
	publishErr := make(chan error, 1)
	go func() {
		publishErr <- service.Publish(context.Background(), 7, created.ID)
	}()
	<-validationStarted
	if err := db.Model(&models.Asset{}).
		Where("id = ? AND tenant_id = ?", created.ID, 7).
		Update("description", "edited while publishing").Error; err != nil {
		t.Fatal(err)
	}
	close(continueValidation)
	if err := <-publishErr; err != nil {
		t.Fatalf("Publish() error = %v", err)
	}

	var saved models.Asset
	if err := db.First(&saved, created.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Status != "published" || saved.Description != "edited while publishing" {
		t.Fatalf("published asset = %#v", saved)
	}
}
