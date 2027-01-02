package scanruntime

import (
	"context"
	"errors"
	"fmt"

	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metapath"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
)

func scanFilePaths(
	ctx context.Context,
	runtime *FilesystemCatalogRuntime,
	repo *metaRepo.ScanRepository,
	resource *commonModels.Engine,
	tenantID uint,
	paths []string,
	scanDepth string,
	force bool,
	reporter scanflow.ProgressReporter,
) (scanflow.DispatchResult, error) {
	return scanFilePathsWithCatalogPaths(ctx, runtime, repo, resource, tenantID, paths, nil, scanDepth, force, reporter)
}

func scanFilePathsWithCatalogPaths(
	ctx context.Context,
	runtime *FilesystemCatalogRuntime,
	repo *metaRepo.ScanRepository,
	resource *commonModels.Engine,
	tenantID uint,
	paths []string,
	rootCatalogPaths []plugin.EngineCatalogPath,
	scanDepth string,
	force bool,
	reporter scanflow.ProgressReporter,
) (scanflow.DispatchResult, error) {
	enginePlugin, err := plugin.Get(resource.EngineType)
	if err != nil {
		return scanflow.DispatchResult{}, fmt.Errorf("unsupported engine type: %s", resource.EngineType)
	}
	catalogProvider, ok := enginePlugin.(plugin.EngineCatalogProvider)
	if !ok {
		return scanflow.DispatchResult{}, fmt.Errorf("engine %s does not implement EngineCatalogProvider", resource.EngineType)
	}
	itemTerm := scanflow.EngineCatalogLeafTermForPlugin(enginePlugin, plugin.EngineCatalogTermFile)
	contentReader, ok := enginePlugin.(plugin.ContentReadableProvider)
	if !ok {
		return scanflow.DispatchResult{}, fmt.Errorf("engine %s does not implement ContentReadableProvider", resource.EngineType)
	}
	var snapshot *gitSnapshot
	if resource.EngineType == "git" && !scanresource.DirectDirectoryRefresh(ctx) && scanresource.MetadataRefreshScope(ctx) == nil {
		if provider, ok := enginePlugin.(*gitplugin.Plugin); ok {
			scoped := provider.ForScan()
			catalogProvider, contentReader = scoped, scoped
		}
		snapshot = &gitSnapshot{EngineCatalogProvider: catalogProvider, runtime: runtime, tenant: tenantID, depth: scanDepth, force: force, objects: map[string]string{}, reused: map[string]*models.MetaNode{}}
		catalogProvider = snapshot
		contentReader = gitSnapshotReader{contentReader, snapshot}
	}
	contentReader = scanresource.BoundRefreshReader(ctx, resource, contentReader)

	connInfo := plugin.ConnectionInfo(resource.ConnectionInfo)
	if len(paths) == 0 {
		paths = []string{""}
	}

	resolvedPaths, err := scanflow.ResolveCatalogScanPaths(ctx, "未检测到可扫描的路径", paths, nil, nil, reporter)
	if err != nil {
		return scanflow.DispatchResult{}, err
	}

	for i := range resolvedPaths {
		resolvedPaths[i] = metapath.SanitizeFSPath(resolvedPaths[i])
		if err := checkParquetScanScope(repo, tenantID, resource.ID, "", resolvedPaths[i], false); err != nil {
			return scanflow.DispatchResult{}, err
		}
	}
	ctx, progress := scanflow.WithFileProgress(ctx, reporter)
	plan, err := runtime.prepareFileScanWithCatalogPaths(ctx, contentReader, catalogProvider, connInfo, resource, resolvedPaths, rootCatalogPaths, scanDepth)
	if err != nil {
		return scanflow.DispatchResult{}, err
	}
	var changes *models.GitFileChanges
	defer progress.Update(func(p *models.ScanProgress) {
		p.GitChanges = changes
		p.Phase = "finalizing"
		p.Operation = ""
		p.CurrentBytesRead = 0
		p.CurrentBytesTotal = 0
	})
	result := scanflow.DispatchResult{}
	failures := &scanflow.FailedTargetCollector{}
	for i, rootPath := range resolvedPaths {
		if err := scanresource.CheckScanContinuation(ctx); err != nil {
			return result, err
		}
		rootPath = metapath.SanitizeFSPath(rootPath)
		rootKey := plan.rootKeys[i]
		directory := plan.catalogDirectories[rootKey]
		if reporter != nil {
			displayPath := rootPath
			if displayPath == "" {
				displayPath = "/"
			}
			reporter.Message(fmt.Sprintf("扫描路径 %s", displayPath))
		}

		if directory.listingErr != nil {
			failures.Add(rootPath, directory.listingErr)
			// Discovery failed before normal scan setup. Only mark the exact
			// existing target; never create a missing path or reset its parents.
			if snapshot != nil && ctx.Err() == nil {
				node, err := snapshot.storedNode(ctx, directory.catalogPath)
				if err == nil && node != nil {
					err = repo.FinalizeNodeState(node, "failed", directory.listingErr.Error())
				}
				if err != nil {
					failures.Add(rootPath, err)
				}
			}
			continue
		}

		if snapshot != nil && snapshot.reused[rootKey] != nil {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			if err := repo.FinalizeNodeStateWithDepth(snapshot.reused[rootKey], "completed", "", scanDepth); err != nil {
				failures.Add(rootPath, err)
				continue
			}
			if reporter != nil {
				reporter.Advance(rootPath, i+1, len(resolvedPaths), map[string]interface{}{"items": 0, "unchanged": true})
			}
			continue
		}

		// An empty partition can still contain previously registered items.
		// Do not reconcile their absence until ancestor ownership is known.
		if force && rootPath != "" && !directory.containsParquet && !directory.lakeRoot {
			existing, err := repo.HasItemsWithin(ctx, tenantID, resource.ID, rootPath, true)
			if err == nil && existing {
				err = scanresource.VerifyLakeAncestors(ctx, resource, catalogProvider, "", scanresource.ParentDirectory(rootPath))
			}
			if err != nil {
				failures.Add(rootPath, err)
				continue
			}
		}

		catalogPath := directory.catalogPath
		_, scanNode, err := runtime.ensureFilesystemScanRootWithCatalogPath(tenantID, resource, enginePlugin, rootPath, catalogPath)
		if err != nil {
			failures.Add(rootPath, err)
			continue
		}

		previousStatus, previousError := scanNode.ScanStatus, scanNode.ScanError
		var nodeStateErr error
		if err := func() error {
			if scanresource.DirectDirectoryRefresh(ctx) {
				return nil
			}
			return repo.ResetNodeState(scanNode, "running")
		}(); err != nil {
			failures.Add(rootPath, err)
			nodeStateErr = err
		}
		result.CatalogNodes++

		items, pathExtractionStats, scanErr := runtime.scanPreparedDirectoryWithCatalogPath(ctx, contentReader, catalogProvider, connInfo, resource, tenantID, rootPath, catalogPath, scanNode, itemTerm, scanDepth, force, plan)
		result.Extraction = scanflow.MergeExtractionCounts(result.Extraction, pathExtractionStats)
		if stop := scanresource.CheckScanContinuation(ctx); errors.Is(stop, scanresource.ErrScanCancellationRequested) {
			if !scanresource.DirectDirectoryRefresh(ctx) {
				if err := repo.RestoreInterruptedNode(scanNode, previousStatus, previousError); err != nil {
					return result, errors.Join(stop, err)
				}
			}
			result.Items += items
			return result, stop
		} else if scanErr == nil {
			scanErr = stop
		}
		if scanErr != nil {
			failures.Add(rootPath, scanErr)
			nodeStateErr = scanErr
		}
		if scanresource.DirectDirectoryRefresh(ctx) {
			// The parent subtree was not scanned. Preserve its previous range facts.
		} else if nodeStateErr != nil {
			if err := repo.FinalizeNodeState(scanNode, "failed", nodeStateErr.Error()); err != nil {
				failures.Add(rootPath, err)
			}
		} else {
			if err := repo.FinalizeNodeStateWithDepth(scanNode, "completed", "", scanDepth); err != nil {
				failures.Add(rootPath, err)
			}
		}
		result.Items += items

		if reporter != nil {
			reporter.Advance(rootPath, i+1, len(resolvedPaths), map[string]interface{}{"items": items})
		}
	}

	if snapshot != nil && failures.Err() == nil && ctx.Err() == nil && plan.complete {
		changes = &snapshot.changes
	}
	return result, failures.Err()
}
