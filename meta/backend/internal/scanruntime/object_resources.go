package scanruntime

import (
	"context"
	"fmt"
	"strings"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format/plugins/gim"
	"github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metapath"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanchange"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanprocessor"
	"github.com/addp/meta/internal/scanresource"
)

// persistObjectResources 持久化对象 catalog leaf 到数据库。
func (s *ObjectStorageCatalogRuntime) persistObjectResources(
	ctx context.Context,
	resource *commonModels.Engine,
	tenantID, engineID uint,
	bucketNode *models.MetaNode,
	resources []scanresource.StorageResource,
	scanState *objectCatalogScanState,
	includeBucketScan bool,
	scanDepth string,
	force bool,
	scanPathPrefix string,
	scannedFingerprints map[string]bool,
	itemTerm string,
) (int, scanflow.ExtractionCounts, error) {
	objects := 0
	extractionStats := scanflow.ExtractionCounts{}
	failures := &scanflow.FailedTargetCollector{}
	addFailure := func(fullPath string, err error) {
		failures.Add(fullPath, err)
		scanState.fail(fullPath, err)
	}
	// Exact catalog leaves and explicit object keys have no parent inventory.
	if scanState == nil && len(resources) == 1 {
		if err := checkLeafComposition(s.repo, tenantID, engineID, resources[0].FullPath); err != nil {
			return 0, extractionStats, err
		}
	}
	connInfo := plugin.ConnectionInfo(resource.ConnectionInfo)
	enginePlugin, err := plugin.Get(resource.EngineType)
	if err != nil {
		return 0, extractionStats, fmt.Errorf("unsupported engine type: %s", resource.EngineType)
	}
	readableProvider, _ := enginePlugin.(plugin.ContentReadableProvider)
	readableProvider = scanresource.BoundRefreshReader(ctx, resource, readableProvider)
	if scanflow.ContentReaderForDepth(readableProvider, scanDepth) != nil {
		s.detectObjectCatalogResourceFormats(ctx, readableProvider, connInfo, resources)
	}

	if scanPathPrefix != "" {
		chain, err := s.repo.EnsureObjectCatalogPrefixChain(tenantID, engineID, bucketNode, scanPathPrefix)
		if err != nil {
			return objects, extractionStats, err
		}
		scanState.record(chain, scanPathPrefix, includeBucketScan)
	}
	var compositeWarnings []scanflow.ObjectCatalogCompositeDetectionError
	var excludedParents map[string]bool
	if scanState != nil {
		excludedParents = scanState.excludedParents
	}
	compositeSkipPaths, compositeItems, compositeWarnings := scanflow.DetectObjectCatalogCompositeItems(ctx, readableProvider, modelStructureReader(resource, readableProvider, scanDepth), connInfo, engineID, resources, scanPathPrefix, strings.EqualFold(scanDepth, "deep"), excludedParents)
	for _, warning := range compositeWarnings {
		s.log.Warn("对象 catalog 组合项检测失败", "bucket", warning.Bucket, "prefix", warning.Prefix, "error", warning.Err)
		addFailure(strings.Trim(strings.Join([]string{warning.Bucket, warning.Prefix}, "/"), "/"), warning.Err)
	}
	compositeCount, compositeExtractionStats, err := s.persistObjectCatalogCompositeItems(ctx, resource, tenantID, engineID, bucketNode, compositeItems, resources, scanState, includeBucketScan, scanPathPrefix, scannedFingerprints, itemTerm, readableProvider, connInfo, scanDepth)
	objects += compositeCount
	extractionStats = scanflow.MergeExtractionCounts(extractionStats, compositeExtractionStats)
	if err != nil {
		failures.Add(scanPathPrefix, err)
	}

	for _, catalogResource := range resources {
		if err := ctx.Err(); err != nil {
			return objects, extractionStats, err
		}
		if catalogResource.NodeType == "bucket" {
			if includeBucketScan {
				scanState.record([]*models.MetaNode{bucketNode}, "", true)
			}
			continue
		}
		if compositeSkipPaths[strings.Trim(catalogResource.Path, "/")] {
			continue
		}

		trimmed := metapath.SanitizeObjectPath(catalogResource.Path)
		var itemPlan scanresource.ObjectSingleItemPlan
		parentPath := trimmed
		if catalogResource.NodeType == "object" {
			itemPlan = scanresource.PlanObjectSingleItem(engineID, catalogResource, trimmed, itemTerm)
			parentPath = itemPlan.ParentPath
		}
		parentChain, err := s.repo.EnsureObjectCatalogPrefixChain(tenantID, engineID, bucketNode, parentPath)
		if err != nil {
			addFailure(catalogResource.FullPath, err)
			continue
		}
		currentParent := parentChain[len(parentChain)-1]
		scanState.record(parentChain, scanPathPrefix, includeBucketScan)

		if catalogResource.NodeType != "object" {
			continue
		}
		if scannedFingerprints != nil {
			scannedFingerprints[itemPlan.Fingerprint] = true
		}

		existingItem, itemExists, err := s.repo.FindItemByFingerprintUnscoped(itemPlan.Fingerprint)
		if err != nil {
			addFailure(catalogResource.FullPath, err)
			continue
		}
		needsUpdate := force || scanchange.ShouldUpdateStorageResource(existingItem, catalogResource) || !itemExists
		if existingItem != nil && (existingItem.DeletedAt.Valid || existingItem.NodeID != currentParent.ID) {
			needsUpdate = true
		}
		if !needsUpdate && strings.EqualFold(scanDepth, "deep") && existingItem != nil {
			// Older MinIO scans recorded the suffix and deep flag without running Model3D.
			needsUpdate = existingItem.ScannedDepth != models.ScannedDepthDeep ||
				(resource.EngineType == "minio" && jsonmap.String(existingItem.Attributes, "item", "format") == "gim" &&
					jsonmap.String(existingItem.Attributes, "item", "layout") == "single" && !gim.ValidFacts(existingItem.Attributes))
		}

		if itemExists && !needsUpdate {
			if s.indexer != nil {
				s.indexer.IndexTechnicalMetadata(ctx, resource, tenantID, currentParent, existingItem)
			}
			s.log.Debug("对象未变化，跳过更新",
				"bucket", catalogResource.RootName,
				"path", catalogResource.Path,
			)
			objects++
			continue
		}

		var enhancedAttrs models.JSONMap
		if strings.EqualFold(scanDepth, "deep") {
			enhancedAttrs = itemPlan.Attributes
		} else if itemExists {
			enhancedAttrs = existingItem.Attributes
			for k, v := range itemPlan.Attributes {
				enhancedAttrs[k] = v
			}
		} else {
			enhancedAttrs = itemPlan.Attributes
		}

		s.log.Info("计算fullName和父节点",
			"resource.RootName", catalogResource.RootName,
			"resource.Path", catalogResource.Path,
			"trimmed", trimmed,
			"scanPathPrefix", scanPathPrefix,
			"calculated_fullName", itemPlan.FullName,
			"currentParent_id", currentParent.ID,
			"currentParent_name", currentParent.Name,
			"objectName", itemPlan.ObjectName)

		result, err := scanprocessor.New(s.repo, s.indexer, s.log).WithContainerInspector(s.containerInspector).Process(ctx, scanprocessor.ObjectSingleInput(
			resource,
			tenantID,
			engineID,
			currentParent,
			itemPlan,
			catalogResource,
			enhancedAttrs,
			trimmed,
			readableProvider,
			connInfo,
			scanDepth,
		))
		if err != nil {
			extractionStats = scanflow.MergeExtractionCounts(extractionStats, result.Extraction)
			addFailure(catalogResource.FullPath, err)
			continue
		}
		extractionStats = scanflow.MergeExtractionCounts(extractionStats, result.Extraction)

		objects++
	}

	if includeBucketScan {
		scanState.record([]*models.MetaNode{bucketNode}, "", true)
	}
	return objects, extractionStats, failures.Err()
}
