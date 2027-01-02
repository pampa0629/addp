package scanruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/metapath"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
)

// scanPreparedDirectory consumes the shared inventory and its resolved logical items.
func (s *FilesystemCatalogRuntime) scanPreparedDirectory(
	ctx context.Context,
	contentReader plugin.ContentReadableProvider,
	catalogProvider plugin.EngineCatalogProvider,
	connInfo plugin.ConnectionInfo,
	resource *commonModels.Engine,
	tenantID uint,
	dirPath string,
	parentNode *models.MetaNode,
	itemTerm string,
	scanDepth string,
	force bool,
	plan *fileScanPlan,
) (int, scanflow.ExtractionCounts, error) {
	return s.scanPreparedDirectoryWithCatalogPath(ctx, contentReader, catalogProvider, connInfo, resource, tenantID, dirPath, plugin.FileDirectoryPath(resource.ID, dirPath), parentNode, itemTerm, scanDepth, force, plan)
}

func (s *FilesystemCatalogRuntime) scanPreparedDirectoryWithCatalogPath(
	ctx context.Context,
	contentReader plugin.ContentReadableProvider,
	catalogProvider plugin.EngineCatalogProvider,
	connInfo plugin.ConnectionInfo,
	resource *commonModels.Engine,
	tenantID uint,
	dirPath string,
	catalogPath plugin.EngineCatalogPath,
	parentNode *models.MetaNode,
	itemTerm string,
	scanDepth string,
	force bool,
	plan *fileScanPlan,
) (int, scanflow.ExtractionCounts, error) {
	if err := scanresource.CheckScanContinuation(ctx); err != nil {
		return 0, scanflow.ExtractionCounts{}, err
	}
	d := plan.catalogDirectories[plan.directoryKeyFor(dirPath, catalogPath)]
	if d == nil {
		return 0, scanflow.ExtractionCounts{}, fmt.Errorf("directory missing from file scan inventory: %q", dirPath)
	}
	if d.listingErr != nil {
		return 0, scanflow.ExtractionCounts{}, fmt.Errorf("failed to list directory %s: %w", dirPath, d.listingErr)
	}
	if d.containsLake && !d.lakeRoot {
		whole, err := s.repo.IsWholeParquet(tenantID, resource.ID, dirPath)
		if err != nil {
			return 0, scanflow.ExtractionCounts{}, err
		}
		if whole {
			return 0, scanflow.ExtractionCounts{}, lakeConflict(ctx, s.repo, tenantID, resource.ID, dirPath)
		}
	}
	if d.lakeRoot {
		return 0, scanflow.ExtractionCounts{}, lakeConflict(ctx, s.repo, tenantID, resource.ID, dirPath)
	}
	snapshot, _ := catalogProvider.(*gitSnapshot)
	files, subdirs, ignoredEntries := d.files, d.subdirs, d.ignored

	totalItems := 0
	extractionStats := scanflow.ExtractionCounts{}
	failures := &scanflow.FailedTargetCollector{}

	claimedPaths := plan.claimed
	// Count only actual file removals, including descendants of deleted directories.
	recordRemoved := func(count int64, err error) error {
		if snapshot != nil && err == nil {
			snapshot.changes.Deleted += count
		}
		return err
	}
	scannedFileFullNames := make(map[string]bool, len(files))
	for _, file := range files {
		scannedFileFullNames[metapath.JoinFSPath(parentNode.FullName, file.Name)] = true
	}
	ignoredFullNames := make(map[string]bool, len(ignoredEntries))
	for _, entry := range ignoredEntries {
		ignoredFullNames[metapath.JoinFSPath(parentNode.FullName, entry.Name)] = true
	}
	if err := s.repo.HardDeleteItemsByNodeFullNames(parentNode.ID, ignoredFullNames); err != nil {
		s.log.Warn("清理系统噪声文件数据项失败", "path", dirPath, "node_id", parentNode.ID, "error", err)
		failures.Add(dirPath, err)
	}
	if !scanresource.DirectDirectoryRefresh(ctx) {
		if err := recordRemoved(s.repo.SoftDeleteChildNodesByFullNames(ctx, parentNode, ignoredFullNames)); err != nil {
			s.log.Warn("清理系统噪声目录节点失败", "path", dirPath, "node_id", parentNode.ID, "error", err)
			failures.Add(dirPath, err)
		}
	}
	if !scanresource.DirectDirectoryRefresh(ctx) {
		if err := recordRemoved(s.repo.SoftDeleteChildNodesByFullNames(ctx, parentNode, scannedFileFullNames)); err != nil {
			s.log.Warn("清理文件路径冲突节点失败", "path", dirPath, "node_id", parentNode.ID, "error", err)
			failures.Add(dirPath, err)
		}
	}
	scannedItemFullNames := make(map[string]bool)
	scannedSubdirFullNames := make(map[string]bool)
	reconcileScannedDirectory := func() {
		if err := scanresource.CheckScanContinuation(ctx); err != nil {
			failures.Add(dirPath, err)
			return
		}
		if (!force && (snapshot == nil || gitRefIndex(catalogPath) < 0)) || failures.Err() != nil || ctx.Err() != nil {
			return
		}
		if err := recordRemoved(s.repo.SoftDeleteItemsByNodeExceptFullNames(parentNode.ID, scannedItemFullNames)); err != nil {
			s.log.Warn("标记已消失的文件数据项失败", "path", dirPath, "node_id", parentNode.ID, "error", err)
			failures.Add(dirPath, err)
		}
		if !scanresource.DirectDirectoryRefresh(ctx) {
			// Repository listings enumerate branches and tags only. An explicit
			// commit scan is independent of the current tips and their lifetimes.
			if resource.EngineType == "git" && parentNode.NodeType == "repository" {
				children, err := s.repo.GetChildNodes(parentNode.ID)
				if err != nil {
					failures.Add(dirPath, err)
					return
				}
				for _, child := range children {
					p, ok := resourcetree.CatalogPathFromAttributes(child.Attributes)
					if !ok || p.EngineID != resource.ID || len(p.Segments) != len(catalogPath.Segments)+1 || !catalogPathIsPrefix(catalogPath, *p) {
						continue
					}
					ref := p.Segments[len(p.Segments)-1]
					if child.NodeType == "ref" && ref.Kind == "commit" && ref.ValidGitRef() && child.FullName == p.StoragePath() {
						scannedSubdirFullNames[child.FullName] = true
					}
				}
			}
			if err := recordRemoved(s.repo.SoftDeleteChildNodesExceptFullNames(ctx, parentNode, scannedSubdirFullNames)); err != nil {
				s.log.Warn("清理已消失的子目录节点失败", "path", dirPath, "node_id", parentNode.ID, "error", err)
				failures.Add(dirPath, err)
			}
		}
	}
	applyDetection := func(detection *metaitem.DetectionResult) {
		if detection == nil {
			return
		}
		for path, claimed := range detection.Claims {
			if claimed {
				claimedPaths[path] = true
			}
		}
		for _, detected := range detection.Items {
			if err := scanresource.CheckScanContinuation(ctx); err != nil {
				failures.Add(dirPath, err)
				return
			}
			if detected == nil {
				continue
			}
			plan.progress.Operation("saving", detected.PhysicalPath)
			persisted, fullName, itemExtractionStats, persistErr := s.persistFileCatalogDetectedItem(ctx, resource, tenantID, parentNode, dirPath, detected, files, itemTerm, contentReader, connInfo, scanDepth)
			if fullName != "" {
				plan.progress.ItemDone(persisted && persistErr == nil)
				scannedItemFullNames[fullName] = true
			}
			if persisted {
				totalItems++
			}
			extractionStats = scanflow.MergeExtractionCounts(extractionStats, itemExtractionStats)
			if persistErr != nil {
				failures.Add(fullName, persistErr)
			}
		}
	}

	isDeepScan := strings.EqualFold(scanDepth, "deep")
	applyDetection(d.detection)
	if d.detection != nil && d.detection.Exclusive {
		reconcileScannedDirectory()
		return totalItems, extractionStats, failures.Err()
	}

	remainingFiles := make([]metaitem.StorageFileRef, 0, len(files))
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			failures.Add(dirPath, err)
			return totalItems, extractionStats, failures.Err()
		}
		if !claimedPaths[file.Path] {
			remainingFiles = append(remainingFiles, file)
		}
	}
	workerCount := 1
	if plan.nfsNode && plan.complete && failures.Err() == nil && len(remainingFiles) > 1 {
		workerCount = nfsDirectoryWorkers
	}
	if resource.EngineType == "git" {
		workerCount = scanFileItemConcurrency
	}
	fileResults, stopErr := scanFileItems(ctx, remainingFiles, workerCount, func(scanCtx context.Context, file metaitem.StorageFileRef) fileSingleItemScanResult {
		if snapshot != nil {
			file.GitBlobID = snapshot.objects[catalogPathKey(file.EngineCatalogPath)]
		}
		if workerCount > 1 {
			scanCtx = scanflow.WithFileItemProgress(scanCtx)
		}
		scanflow.FileProgressFrom(scanCtx).Operation("saving", file.Path)
		result := s.scanSingleFileItem(fileSingleItemScanInput{
			ctx:           scanCtx,
			contentReader: contentReader,
			connInfo:      connInfo,
			resource:      resource,
			tenantID:      tenantID,
			parentNode:    parentNode,
			file:          file,
			itemTerm:      itemTerm,
			scanDepth:     scanDepth,
			force:         force,
			isDeepScan:    isDeepScan,
		})
		// Report completion from the worker so cancellation and progress
		// observers react as soon as an item finishes. Aggregation below still
		// follows inventory order for stable reconciliation and failure order.
		plan.progress.ItemDone(result.persisted && result.err == nil)
		return result
	})
	for _, result := range fileResults {
		if result.file.Path == "" && result.fullName == "" && result.err == nil {
			continue
		}
		if result.fullName != "" {
			scannedItemFullNames[result.fullName] = true
		}
		if result.persisted {
			if snapshot != nil {
				snapshot.changes.Added += result.changes.Added
				snapshot.changes.Modified += result.changes.Modified
				snapshot.changes.Unchanged += result.changes.Unchanged
				snapshot.changes.Uncompared += result.changes.Uncompared
			}
			extractionStats = scanflow.MergeExtractionCounts(extractionStats, result.extraction)
			totalItems++
		}
		if result.err != nil {
			failures.Add(result.file.Path, result.err)
		}
	}

	if stopErr != nil {
		return totalItems, extractionStats, stopErr
	}
	for _, subdir := range subdirs {
		if err := scanresource.CheckScanContinuation(ctx); err != nil {
			failures.Add(dirPath, err)
			return totalItems, extractionStats, failures.Err()
		}
		subdirName := subdir.Name
		if resource.EngineType == "git" && len(subdir.EngineCatalogPath.Segments) > 0 {
			leaf := subdir.EngineCatalogPath.Segments[len(subdir.EngineCatalogPath.Segments)-1]
			if leaf.Term == "ref" {
				subdirName = leaf.GitRefNodeName()
			}
		}
		subdirAttrs := scanresource.FileDirectoryNodeAttributesWithCatalogPath(subdir.Path, subdir.EngineCatalogPath)
		subdirFullName := metapath.JoinFSPath(parentNode.FullName, subdirName)
		scannedSubdirFullNames[subdirFullName] = true
		if snapshot != nil && snapshot.reused[catalogPathKey(subdir.EngineCatalogPath)] != nil {
			continue
		}
		nodeType := "dir"
		if len(subdir.EngineCatalogPath.Segments) > 1 {
			nodeType = subdir.EngineCatalogPath.Segments[len(subdir.EngineCatalogPath.Segments)-1].Term
			if nodeType == plugin.EngineCatalogTermDirectory {
				nodeType = "dir"
			}
		}
		subdirNode, err := s.repo.UpsertNode(tenantID, resource.ID, parentNode, nodeType, subdirName, &subdirFullName, subdirAttrs)
		if err != nil {
			s.log.Warn("创建子目录节点失败", "path", subdir.Path, "error", err)
			failures.Add(subdir.Path, err)
			continue
		}

		previousStatus, previousError := subdirNode.ScanStatus, subdirNode.ScanError
		var nodeStateErr error
		if err := s.repo.ResetNodeState(subdirNode, "running"); err != nil {
			failures.Add(subdir.Path, err)
			nodeStateErr = err
		}
		childCatalogPath := subdir.EngineCatalogPath
		if childCatalogPath.Version == "" {
			childCatalogPath = plugin.FileDirectoryPath(resource.ID, subdir.Path)
		}
		items, subdirExtractionStats, scanErr := s.scanPreparedDirectoryWithCatalogPath(ctx, contentReader, catalogProvider, connInfo, resource, tenantID, subdir.Path, childCatalogPath, subdirNode, itemTerm, scanDepth, force, plan)
		extractionStats = scanflow.MergeExtractionCounts(extractionStats, subdirExtractionStats)
		if stop := scanresource.CheckScanContinuation(ctx); errors.Is(stop, scanresource.ErrScanCancellationRequested) {
			err := s.repo.RestoreInterruptedNode(subdirNode, previousStatus, previousError)
			return totalItems + items, extractionStats, errors.Join(stop, err)
		} else if scanErr == nil {
			scanErr = stop
		}
		if scanErr != nil {
			s.log.Warn("递归扫描子目录失败", "path", subdir.Path, "error", scanErr)
			failures.Add(subdir.Path, scanErr)
			nodeStateErr = scanErr
		}
		if nodeStateErr != nil {
			if err := s.repo.FinalizeNodeState(subdirNode, "failed", nodeStateErr.Error()); err != nil {
				failures.Add(subdir.Path, err)
			}
		} else {
			if err := s.repo.FinalizeNodeStateWithDepth(subdirNode, "completed", "", scanDepth); err != nil {
				failures.Add(subdir.Path, err)
			}
		}
		totalItems += items
	}

	if err := scanresource.CheckScanContinuation(ctx); err != nil {
		return totalItems, extractionStats, err
	}
	reconcileScannedDirectory()
	if snapshot != nil && failures.Err() == nil {
		snapshot.checkpoint(parentNode, d)
	}
	return totalItems, extractionStats, failures.Err()
}
