package service

import (
	"context"
	"errors"
	"testing"

	"github.com/addp/common/engine/plugin"
	_ "github.com/addp/common/engine/plugins/postgresql"
	commonModels "github.com/addp/common/models"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
)

type dynamicSource struct {
	version int64
	denied  bool
	active  int
}

func (s *dynamicSource) GetEngineForTenant(context.Context, uint, uint) (*commonModels.Engine, error) {
	return &commonModels.Engine{ID: 12, EngineType: "postgresql", Version: 1, ConnectionVersion: s.version}, nil
}

func (s *dynamicSource) BeginCatalogPath(context.Context, uint, plugin.EnginePlugin, plugin.EngineCatalogPath) (func(), error) {
	if s.denied {
		return nil, errors.New("denied")
	}
	s.active++
	return func() { s.active-- }, nil
}

func TestDynamicTilePeerCacheIdentityAndAdmission(t *testing.T) {
	source := &dynamicSource{version: 1}
	a, b := NewDynamicTileService(source), NewDynamicTileService(source)
	a.SetProtectionGate(source)
	b.SetProtectionGate(source)
	layer := models.TileServiceLayer{ID: 1, ServiceID: 4, LayerName: "roads", LayerType: "dynamic", LayerConfig: models.JSONB{
		"source": map[string]any{"engine_id": float64(12), "schema": "public", "table": "roads", "geometry_column": "geom", "srid": float64(4326)},
	}}
	revision := func(s *DynamicTileService, tenant uint) string {
		t.Helper()
		r, err := s.BeginProtectedRead(t.Context(), tenant, &layer)
		if err != nil {
			t.Fatal(err)
		}
		defer r.End()
		if source.active != 1 || r.Revision() == "" {
			t.Fatal("cache checked outside protected read")
		}
		return r.Revision()
	}
	original := revision(a, 7)
	if original != revision(b, 7) || original == revision(b, 8) {
		t.Fatal("cache scope differs across peers or collides across tenants")
	}
	source.denied = true
	if read, err := b.BeginProtectedRead(t.Context(), 7, &layer); err == nil || read != nil || source.active != 0 {
		t.Fatal("cache hit bypassed protection")
	}
	source.denied = false
	source.version++
	rotated := revision(b, 7)
	if rotated == original {
		t.Fatal("reused old engine connection")
	}
	layer.LayerConfig["mvt"] = map[string]any{"extent": float64(2048)}
	if revision(a, 7) == rotated {
		t.Fatal("stale configuration reused")
	}
}

func TestNativeTilePeerAdoptsOnlyUnassigned(t *testing.T) {
	db := newServiceCleanupTestDB(t)
	item := createServiceCleanupTileService(t, db, 7, "roads")
	if err := db.Model(&item).UpdateColumn("serving_engine_id", nil).Error; err != nil {
		t.Fatal(err)
	}
	other := createServiceCleanupTileService(t, db, 7, "other")
	if err := db.Model(&other).UpdateColumn("serving_engine_id", 99).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		peer := NewTileServiceService(repository.NewTileServiceRepository(db), nil, "", &ServingEngineCatalog{})
		if err := peer.AttachNativeServingEngine(t.Context(), 42); err != nil || peer.engines.nativeID.Load() != 42 {
			t.Fatalf("bind: %v", err)
		}
	}
	var bindings []uint
	if err := db.Model(&models.TileService{}).Order("id").Pluck("serving_engine_id", &bindings).Error; err != nil || len(bindings) != 2 || bindings[0] != 42 || bindings[1] != 99 {
		t.Fatalf("bindings: %v %v", bindings, err)
	}
}
