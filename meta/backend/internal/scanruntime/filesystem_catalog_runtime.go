package scanruntime

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metaenrich"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanprocessor"
	"gorm.io/gorm"
)

// FilesystemCatalogRuntime 文件系统 catalog 扫描运行时。
// 职责：通过 EngineCatalogProvider 扫描文件系统语义存储，并使用 ContentReadableProvider 读取内容识别复合数据项。
type FilesystemCatalogRuntime struct {
	db                 *gorm.DB
	log                *slog.Logger
	repo               *metaRepo.ScanRepository
	indexer            scanprocessor.AssetIndexer
	containerInspector metaenrich.ContainerInspector
}

// NewFilesystemCatalogRuntime 创建文件系统 catalog 扫描运行时。
func NewFilesystemCatalogRuntime(
	db *gorm.DB,
	log *slog.Logger,
	repo *metaRepo.ScanRepository,
	indexer scanprocessor.AssetIndexer,
) *FilesystemCatalogRuntime {
	return &FilesystemCatalogRuntime{
		db:      db,
		log:     log,
		repo:    repo,
		indexer: indexer,
	}
}

// ScanPaths 扫描文件系统 catalog 路径，识别复合数据项。
func (s *FilesystemCatalogRuntime) ScanPaths(
	ctx context.Context,
	resource *commonModels.Engine,
	tenantID uint,
	paths []string,
	scanDepth string,
	force bool,
	reporter scanflow.ProgressReporter,
) (scanflow.DispatchResult, error) {
	metaenrich.RegisterItemResolvers()
	if len(paths) == 0 {
		if enginePlugin, err := plugin.Get(resource.EngineType); err == nil {
			if modelProvider, ok := enginePlugin.(plugin.EngineCatalogModelProvider); ok {
				model := modelProvider.EngineCatalogModel()
				if model.RootTerm == plugin.EngineCatalogTermService {
					root := plugin.EngineCatalogRootPath(model, resource.ID)
					return scanFilePathsWithCatalogPaths(ctx, s, s.repo, resource, tenantID, []string{""}, []plugin.EngineCatalogPath{root}, scanDepth, force, reporter)
				}
			}
		}
	}
	result, err := scanFilePaths(ctx, s, s.repo, resource, tenantID, paths, scanDepth, force, reporter)
	return result, err
}

// ScanCatalogPaths is the structured counterpart of ScanPaths. It is used by
// precise catalog callers that already resolved a provider path. The flat path
// remains the Meta display key, while the structured value is passed to the
// provider for every directory enumeration.
func (s *FilesystemCatalogRuntime) ScanCatalogPaths(
	ctx context.Context,
	resource *commonModels.Engine,
	tenantID uint,
	paths []plugin.EngineCatalogPath,
	scanDepth string,
	force bool,
	reporter scanflow.ProgressReporter,
) (scanflow.DispatchResult, error) {
	metaenrich.RegisterItemResolvers()
	if len(paths) == 0 {
		return scanFilePathsWithCatalogPaths(ctx, s, s.repo, resource, tenantID, nil, nil, scanDepth, force, reporter)
	}
	flat := make([]string, 0, len(paths))
	rootCatalogPaths := make([]plugin.EngineCatalogPath, 0, len(paths))
	for _, path := range paths {
		if path.Version != plugin.EngineCatalogPathVersion || path.EngineID != resource.ID || len(path.Segments) == 0 {
			return scanflow.DispatchResult{}, fmt.Errorf("invalid structured file catalog path")
		}
		flatPath := path.StringPath()
		flat = append(flat, flatPath)
		rootCatalogPaths = append(rootCatalogPaths, path)
	}
	return scanFilePathsWithCatalogPaths(ctx, s, s.repo, resource, tenantID, flat, rootCatalogPaths, scanDepth, force, reporter)
}
