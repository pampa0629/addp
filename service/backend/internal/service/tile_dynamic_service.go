package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/common/logger"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/common/spatial"
	"github.com/addp/service/internal/models"
	"golang.org/x/sync/singleflight"
)

// DynamicTileService 动态瓦片生成服务
type DynamicTileService struct {
	systemClient TileEngineClient

	sf             singleflight.Group
	protectionGate interface {
		BeginCatalogPath(context.Context, uint, plugin.EnginePlugin, plugin.EngineCatalogPath) (func(), error)
	}
}

func (s *DynamicTileService) SetProtectionGate(gate interface {
	BeginCatalogPath(context.Context, uint, plugin.EnginePlugin, plugin.EngineCatalogPath) (func(), error)
}) {
	s.protectionGate = gate
}

// DynamicTileRead binds authorization, the shared cache and rendering to
// the same System response. Never retain credentials in cache keys.
type DynamicTileRead struct {
	engine                 *commonModels.Engine
	layer                  *models.TileServiceLayer
	schema, table, geomCol string
	srid                   int
	revision               string
	end                    func()
}

func (r *DynamicTileRead) End()             { r.end() }
func (r *DynamicTileRead) Revision() string { return r.revision }

func (s *DynamicTileService) BeginProtectedRead(ctx context.Context, tenantID uint, layer *models.TileServiceLayer) (*DynamicTileRead, error) {
	if s == nil || s.protectionGate == nil || s.systemClient == nil || tenantID == 0 || layer == nil || !layer.IsDynamic() {
		return nil, fmt.Errorf("Service 动态瓦片保护门禁未配置")
	}
	// 1. 解析图层配置
	config := layer.LayerConfig

	source := commonJSON.InterfaceMap(config["source"])
	if source == nil {
		return nil, fmt.Errorf("invalid source config")
	}

	engineID := uint(commonJSON.InterfaceInt64(source["engine_id"]))
	schema := commonJSON.InterfaceString(source["schema"])
	table := commonJSON.InterfaceString(source["table"])
	geomCol := commonJSON.InterfaceString(source["geometry_column"])
	srid := int(commonJSON.InterfaceInt64(source["srid"]))
	if engineID == 0 || schema == "" || table == "" || geomCol == "" || srid == 0 {
		return nil, fmt.Errorf("dynamic tile source config is incomplete")
	}

	engine, err := s.systemClient.GetEngineForTenant(ctx, tenantID, engineID)
	if err != nil {
		return nil, err
	}
	if engine == nil || engine.ID != engineID {
		return nil, fmt.Errorf("dynamic tile engine mismatch")
	}
	enginePlugin, err := plugin.Get(engine.EngineType)
	if err != nil {
		return nil, err
	}
	modelProvider, ok := enginePlugin.(plugin.EngineCatalogModelProvider)
	if !ok {
		return nil, fmt.Errorf("dynamic tile source provider has no catalog model")
	}
	locator := &resourcetree.ResourceLocator{EngineID: engineID, Type: resourcetree.TypeTable, Path: []string{schema, table}}
	path, err := resourcetree.EngineCatalogPathFromLocator(modelProvider.EngineCatalogModel(), locator)
	if err != nil {
		return nil, err
	}

	key, err := json.Marshal([]any{tenantID, layer.ServiceID, layer.ID, layer.LayerName, config, engine.ID, engine.EngineType, engine.Version, engine.ConnectionVersion})
	if err != nil {
		return nil, err
	}
	end, err := s.protectionGate.BeginCatalogPath(ctx, tenantID, enginePlugin, path)
	if err != nil {
		return nil, err
	}
	return &DynamicTileRead{engine: engine, layer: layer, schema: schema, table: table, geomCol: geomCol, srid: srid, revision: fmt.Sprintf("%x", sha256.Sum256(key)), end: end}, nil
}

func NewDynamicTileService(systemClient TileEngineClient) *DynamicTileService {
	return &DynamicTileService{systemClient: systemClient}
}

func (s *DynamicTileService) GetDynamicTile(ctx context.Context, read *DynamicTileRead, z, x, y int) ([]byte, error) {
	key := fmt.Sprintf("%s/%d/%d/%d", read.revision, z, x, y)
	v, err, _ := s.sf.Do(key, func() (any, error) {
		db, err := dbbridge.GetOrCreatePool(read.engine, dbbridge.DefaultPoolConfig())
		if err != nil {
			return nil, fmt.Errorf("failed to get db pool: %w", err)
		}
		config := read.layer.LayerConfig
		// 2. 解析 MVT 配置
		extent := 4096
		buffer := 256
		if mvtConfig, ok := config["mvt"].(map[string]interface{}); ok {
			if e, ok := mvtConfig["extent"].(float64); ok {
				extent = int(e)
			}
			if b, ok := mvtConfig["buffer"].(float64); ok {
				buffer = int(b)
			}
		}

		return spatial.GenerateMVTTileWithConfig(db.WithContext(ctx), read.schema, read.table, read.geomCol, read.srid, z, x, y, extent, buffer, nil, read.layer.LayerName)
	})
	if err != nil {
		return nil, err
	}
	tile := v.([]byte)
	logger.L().Debug("动态瓦片生成成功", "engine_id", read.engine.ID, "z", z, "x", x, "y", y, "size", len(tile))
	return tile, nil
}
