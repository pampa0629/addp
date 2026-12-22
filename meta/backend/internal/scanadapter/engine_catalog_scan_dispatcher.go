package scanadapter

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"gorm.io/gorm"
)

type namespaceScanner interface {
	ScanNamespace(ctx context.Context, enginePlugin plugin.EnginePlugin, resource *commonModels.Engine, tenantID, engineID uint, namespaceName string, scanDepth string, force bool) (int, int, int, error)
}

type nativeTableScanner interface {
	ScanNativeTables(context.Context, plugin.EnginePlugin, scanflow.DispatchRequest, plugin.EngineCatalogPath) (scanflow.DispatchResult, error)
}

func (d *EngineCatalogScanDispatcher) scanNativeTables(ctx context.Context, p plugin.EnginePlugin, req scanflow.DispatchRequest, target plugin.EngineCatalogPath) (scanflow.DispatchResult, error) {
	scanner, ok := d.namespaceScan.(nativeTableScanner)
	if !ok {
		return scanflow.DispatchResult{}, fmt.Errorf("native table scanner unavailable")
	}
	return scanner.ScanNativeTables(ctx, p, req, target)
}

type branchScanner interface {
	ScanBranch(ctx context.Context, enginePlugin plugin.EnginePlugin, resource *commonModels.Engine, tenantID uint, branchName string, scanDepth string, force bool) (int, int, int, error)
}

type directLeafScanner interface {
	ScanRoot(ctx context.Context, enginePlugin plugin.EnginePlugin, resource *commonModels.Engine, tenantID uint, scanDepth string, force bool) (int, error)
}

type scanLocker interface {
	GenerateNamespaceLockKey(tenantID, engineID uint, namespaceName string) string
	GenerateBranchLockKey(tenantID, engineID uint, branchName string) string
	TryAcquireOwnedLock(ctx context.Context, key, owner string, ttl time.Duration) (bool, error)
	ReleaseOwnedLock(ctx context.Context, key, owner string) (bool, error)
}

type EngineCatalogScanDispatcher struct {
	db             *gorm.DB
	repo           *metaRepo.ScanRepository
	log            *slog.Logger
	namespaceScan  namespaceScanner
	branchScan     branchScanner
	directLeafScan directLeafScanner
	contentScanner *EngineCatalogContentScanner
	locker         scanLocker
}

func NewEngineCatalogScanDispatcher(
	db *gorm.DB,
	repo *metaRepo.ScanRepository,
	log *slog.Logger,
	namespaceScan namespaceScanner,
	branchScan branchScanner,
	directLeafScan directLeafScanner,
	contentScanner *EngineCatalogContentScanner,
) *EngineCatalogScanDispatcher {
	return &EngineCatalogScanDispatcher{
		db:             db,
		repo:           repo,
		log:            log,
		namespaceScan:  namespaceScan,
		branchScan:     branchScan,
		directLeafScan: directLeafScan,
		contentScanner: contentScanner,
	}
}

func (d *EngineCatalogScanDispatcher) SetLocker(locker scanLocker) {
	d.locker = locker
}

func (d *EngineCatalogScanDispatcher) Dispatch(req scanflow.DispatchRequest) (scanflow.DispatchResult, error) {
	ctx := req.Context
	if ctx == nil {
		ctx = context.Background()
	}
	req.Context = ctx
	if req.Resource == nil {
		return scanflow.DispatchResult{}, fmt.Errorf("scan resource is nil")
	}
	enginePlugin := req.EnginePlugin
	if enginePlugin == nil {
		var err error
		enginePlugin, err = plugin.Get(req.Resource.EngineType)
		if err != nil {
			return scanflow.DispatchResult{}, fmt.Errorf("unsupported engine type: %s", req.Resource.EngineType)
		}
	}

	plan, ok := scanflow.EngineCatalogScanPlanForPlugin(enginePlugin)
	if !ok {
		return scanflow.DispatchResult{}, fmt.Errorf("plugin does not expose a supported catalog scan strategy")
	}

	if len(req.Targets) > 0 {
		return d.dispatchTargets(enginePlugin, plan, req)
	}
	switch plan.Strategy {
	case scanflow.EngineCatalogScanNativeTables:
		if len(req.CatalogPaths) > 0 || len(req.RefGroups) > 0 {
			return scanflow.DispatchResult{}, fmt.Errorf("a native table catalog requires typed locator targets")
		}
		return d.scanNativeTables(ctx, enginePlugin, req, plugin.EngineCatalogRootPath(plan.Model, req.Resource.ID))
	case scanflow.EngineCatalogScanTabular:
		return d.dispatchTabularScan(ctx, enginePlugin, plan, req)
	case scanflow.EngineCatalogScanDirectLeaves:
		return d.dispatchDirectLeafScan(ctx, enginePlugin, req)
	case scanflow.EngineCatalogScanBranchLeaves:
		return d.dispatchBranchLeafScan(ctx, enginePlugin, req)
	case scanflow.EngineCatalogScanObject:
		return d.dispatchObjectCatalogScan(req)
	case scanflow.EngineCatalogScanFile:
		return d.dispatchFileCatalogScan(req)
	default:
		return scanflow.DispatchResult{}, fmt.Errorf("plugin does not support catalog scan strategy %s", plan.Strategy)
	}
}

func (d *EngineCatalogScanDispatcher) dispatchObjectCatalogScan(req scanflow.DispatchRequest) (scanflow.DispatchResult, error) {
	if d.contentScanner == nil {
		return scanflow.DispatchResult{}, fmt.Errorf("content catalog scanner is nil")
	}
	result, err := d.contentScanner.ScanObjectCatalog(req)
	if err == nil && len(req.CatalogPaths) == 0 && len(req.RefGroups) == 0 && len(req.Targets) == 0 {
		err = d.finalizeEngineCatalogRootAfterScan(req.Resource, req.TenantID, req.ScanDepth)
	}
	return result, err
}

func (d *EngineCatalogScanDispatcher) dispatchFileCatalogScan(req scanflow.DispatchRequest) (scanflow.DispatchResult, error) {
	if d.contentScanner == nil {
		return scanflow.DispatchResult{}, fmt.Errorf("content catalog scanner is nil")
	}
	fullEngine := len(req.CatalogPaths) == 0 && len(req.RefGroups) == 0 && len(req.Targets) == 0
	if req.Mode == scanflow.DispatchAuto && fullEngine {
		req.CatalogPaths = []string{""}
		d.log.Info("文件 catalog 资源从结构 root 开始扫描")
	}
	result, err := d.contentScanner.ScanFileCatalog(req)
	if err == nil && fullEngine {
		err = d.finalizeEngineCatalogRootAfterScan(req.Resource, req.TenantID, req.ScanDepth)
	}
	return result, err
}
