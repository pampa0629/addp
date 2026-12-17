package service

import (
	"context"
	"log/slog"
	"time"

	commonclient "github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	engineselection "github.com/addp/common/engine/selection"
	commonmodels "github.com/addp/common/models"
)

// RunSQLPoolPrewarm reconciles opted-in pools independently of Manager readiness.
func RunSQLPoolPrewarm(ctx context.Context, system *commonclient.SystemServiceClient, log *slog.Logger) {
	ctx = commonclient.WithTenantSweep(ctx, nil)
	warmed := make(map[uint]map[uint]int64) // tenant -> engine -> last warmed configuration version
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		reconcileSQLPoolPrewarm(ctx, system, log, warmed)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func reconcileSQLPoolPrewarm(ctx context.Context, system *commonclient.SystemServiceClient, log *slog.Logger, warmed map[uint]map[uint]int64) {
	tenants, err := system.ListRuntimeTenantIDs(ctx)
	if err != nil {
		log.Warn("SQL pool prewarm could not list runtime tenants")
		return
	}
	activeTenants := make(map[uint]bool, len(tenants))
	for _, tenantID := range tenants {
		activeTenants[tenantID] = true
	}
	for tenantID, engines := range warmed {
		if !activeTenants[tenantID] {
			retireSQLPrewarmedPools(log, engines, nil)
			delete(warmed, tenantID)
		}
	}
	for _, tenantID := range tenants {
		if ctx.Err() != nil {
			return
		}
		client := system.WithTenantID(tenantID)
		engines, err := client.ListEngines(ctx)
		if err != nil {
			log.Warn("SQL pool prewarm could not list tenant engines", "tenant_id", tenantID)
			continue
		}
		configured := make(map[uint]bool)
		for _, engine := range engines {
			if engine.IsBuiltin || engine.TenantID == nil || *engine.TenantID != tenantID ||
				engine.LifecycleState != commonmodels.EngineLifecycleActive {
				continue
			}
			count, err := plugin.SharedSQLPoolInitialConnections(plugin.ConnectionInfo(engine.ConnectionInfo))
			if err != nil || count == 0 {
				continue
			}
			configured[engine.ID] = true
			if warmed[tenantID][engine.ID] == engine.Version || !engineselection.IsAvailable(&engine) {
				continue
			}
			if err := prewarmSQLPool(ctx, client, &engine); err != nil {
				// Driver errors can carry a DSN or credentials.
				log.Warn("SQL pool prewarm failed", "engine_id", engine.ID, "configuration_version", engine.Version)
				continue
			}
			if warmed[tenantID] == nil {
				warmed[tenantID] = make(map[uint]int64)
			}
			warmed[tenantID][engine.ID] = engine.Version
		}
		retireSQLPrewarmedPools(log, warmed[tenantID], configured)
	}
}

func prewarmSQLPool(ctx context.Context, client *commonclient.SystemServiceClient, engine *commonmodels.Engine) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	current, err := client.GetEngine(ctx, engine.ID)
	if err != nil {
		return err
	}
	// If the list and detail straddle an edit, the next cycle observes the new policy.
	if current.Version != engine.Version || !engineselection.IsAvailable(current) {
		return plugin.ErrStalePoolConfiguration
	}
	return plugin.PrewarmSharedSQLPool(ctx, &plugin.Engine{
		ID: current.ID, Version: current.Version, EngineType: current.EngineType,
		ConnectionInfo: plugin.ConnectionInfo(current.ConnectionInfo),
	})
}

func retireSQLPrewarmedPools(log *slog.Logger, warmed map[uint]int64, configured map[uint]bool) {
	for id := range warmed {
		if !configured[id] {
			if err := plugin.ClosePrewarmedSharedSQLPool(id); err != nil {
				log.Warn("SQL prewarmed pool close failed", "engine_id", id)
			}
			delete(warmed, id)
		}
	}
}
