package scanadapter

import (
	"context"
	"fmt"
	"time"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/google/uuid"
)

// A nil release with no error means another scan holds this range.
func (d *EngineCatalogScanDispatcher) acquireRange(ctx context.Context, key string) (func(), error) {
	locker := d.locker
	owner := uuid.NewString()
	acquired, err := locker.TryAcquireOwnedLock(ctx, key, owner, 2*time.Hour)
	if err != nil || !acquired {
		return nil, err
	}
	return func() {
		// The scan may have been cancelled, or its lock may already have expired.
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if _, err := locker.ReleaseOwnedLock(releaseCtx, key, owner); err != nil {
			d.log.Warn("释放扫描范围锁失败", "error", err)
		}
	}, nil
}

func (d *EngineCatalogScanDispatcher) finalizeEngineCatalogRootAfterScan(resource *commonModels.Engine, tenantID uint, scanDepth string) error {
	enginePlugin, err := plugin.Get(resource.EngineType)
	if err != nil {
		d.log.Warn("获取插件失败，跳过 root 扫描状态更新", "engine_type", resource.EngineType, "error", err)
		return fmt.Errorf("resolve plugin for catalog root: %w", err)
	}
	rootNode, err := metaRepo.EnsureEngineCatalogRootNode(d.repo, tenantID, resource, enginePlugin)
	if err != nil {
		d.log.Warn("同步 root 节点失败，跳过 root 扫描状态更新", "engine_id", resource.ID, "error", err)
		return fmt.Errorf("ensure catalog root: %w", err)
	}
	if err := d.repo.FinalizeNodeStateWithDepth(rootNode, "completed", "", scanDepth); err != nil {
		d.log.Warn("更新 root 扫描状态失败", "engine_id", resource.ID, "node_id", rootNode.ID, "error", err)
		return fmt.Errorf("finalize catalog root: %w", err)
	}
	return nil
}
