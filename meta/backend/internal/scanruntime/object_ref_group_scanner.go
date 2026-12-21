package scanruntime

import (
	"context"
	"fmt"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
)

func scanObjectRefGroups(
	ctx context.Context,
	runtime *ObjectStorageCatalogRuntime,
	repo *metaRepo.ScanRepository,
	resource *commonModels.Engine,
	tenantID uint,
	groups []models.ScanRefGroup,
	scanDepth string,
	reporter scanflow.ProgressReporter,
) (scanflow.DispatchResult, error) {
	enginePlugin, err := plugin.Get(resource.EngineType)
	if err != nil {
		return scanflow.DispatchResult{}, fmt.Errorf("unsupported engine type: %s", resource.EngineType)
	}
	contentReader, ok := enginePlugin.(plugin.ContentReadableProvider)
	if !ok {
		return scanflow.DispatchResult{}, fmt.Errorf("engine %s does not implement ContentReadableProvider", resource.EngineType)
	}
	contentReader = scanresource.BoundRefreshReader(ctx, resource, contentReader)
	catalogProvider, ok := enginePlugin.(plugin.EngineCatalogProvider)
	if !ok {
		return scanflow.DispatchResult{}, fmt.Errorf("engine %s does not implement EngineCatalogProvider", resource.EngineType)
	}
	itemTerm := scanflow.EngineCatalogLeafTermForPlugin(enginePlugin, plugin.EngineCatalogTermObject)
	connInfo := plugin.ConnectionInfo(resource.ConnectionInfo)

	rootNode, err := metaRepo.EnsureEngineCatalogRootNode(repo, tenantID, resource, enginePlugin)
	if err != nil {
		return scanflow.DispatchResult{}, err
	}

	result := scanflow.DispatchResult{}
	seenBuckets := map[string]*models.MetaNode{}
	scannedFingerprints := map[string]bool{}

	for i, group := range groups {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		primary := scanflow.ScanRefGroupPrimaryPath(group)
		if primary == "" {
			continue
		}
		bucket, objectPath, err := plugin.SplitObjectRefPath(primary)
		if err != nil {
			return result, err
		}
		resources, err := scanflow.ObjectResourcesFromScanRefGroup(resource.ID, bucket, group)
		if err != nil {
			return result, err
		}
		for _, ref := range resources {
			if resource.CatalogOwnsObject(bucket, ref.Path) {
				return result, fmt.Errorf("object reference belongs to a catalog warehouse")
			}
		}
		if err := ensureObjectRefGroupBucket(ctx, catalogProvider, connInfo, resource.ID, bucket); err != nil {
			return result, err
		}
		if reporter != nil {
			reporter.Message(fmt.Sprintf("扫描对象引用组 %s", primary))
		}

		bucketNode := seenBuckets[bucket]
		if bucketNode == nil {
			attrs := scanresource.ObjectBucketNodeAttributes(bucket)
			bucketNode, err = repo.UpsertNode(tenantID, resource.ID, rootNode, "bucket", bucket, &bucket, attrs)
			if err != nil {
				return result, err
			}
			seenBuckets[bucket] = bucketNode
			result.CatalogNodes++
		}

		for j, ref := range resources {
			if err := scanresource.VerifyParquetLeaf(ctx, resource, catalogProvider, bucket, ref.Path); err != nil {
				return result, err
			}
			entry, err := resolveRefGroupSource(ctx, catalogProvider, connInfo, ref.EngineCatalogPath)
			if err != nil {
				return result, err
			}
			resolved := scanresource.ObjectStorageResourceFromNode(bucket, *entry)
			if resolved.FullPath != ref.FullPath || scanresource.IgnoreSystemEngineCatalogEntry(*entry) {
				return result, fmt.Errorf("invalid object ref group source facts for %s", ref.FullPath)
			}
			resources[j] = resolved
		}
		if scanflow.ContentReaderForDepth(contentReader, scanDepth) != nil {
			runtime.detectObjectCatalogResourceFormats(ctx, contentReader, connInfo, resources)
		}

		candidates := scanflow.ObjectRefGroupCandidateSet(resource.ID, bucket, objectPath, resources)
		candidates.StructureReader = modelStructureReader(resource, contentReader, scanDepth)
		detection, err := scanflow.ResolveContentCandidates(ctx, scanflow.ContentReaderForDepth(contentReader, scanDepth), connInfo, resource.ID, candidates)
		if err != nil {
			return result, err
		}
		composites := make([]scanresource.ObjectCompositeItem, 0, len(detection.Items))
		for _, detected := range detection.Items {
			if detected == nil {
				continue
			}
			composites = append(composites, scanresource.ObjectCompositeItem{
				Bucket: bucket,
				Prefix: candidates.DirPath,
				Item:   detected,
				Claims: detection.Claims,
			})
		}
		// 引用组没有枚举完整目录，不更新目录扫描统计。
		count, extractionStats, err := runtime.persistObjectCatalogCompositeItems(ctx, resource, tenantID, resource.ID, bucketNode, composites, resources, nil, false, "", scannedFingerprints, itemTerm, contentReader, connInfo, scanDepth)
		if err != nil {
			return result, err
		}
		result.Items += count
		result.Extraction = scanflow.MergeExtractionCounts(result.Extraction, extractionStats)
		if reporter != nil {
			reporter.Advance(primary, i+1, len(groups), map[string]interface{}{"items": result.Items})
		}
	}
	return result, nil
}

func ensureObjectRefGroupBucket(ctx context.Context, catalogProvider plugin.EngineCatalogProvider, connInfo plugin.ConnectionInfo, engineID uint, bucket string) error {
	if catalogProvider == nil {
		return fmt.Errorf("object ref group scan requires EngineCatalogProvider")
	}
	entry, err := catalogProvider.ResolvePath(ctx, connInfo, plugin.ObjectDirectoryPath(engineID, bucket, ""))
	if err != nil {
		return fmt.Errorf("resolve object ref group bucket %q: %w", bucket, err)
	}
	if entry == nil {
		return fmt.Errorf("object ref group bucket %q does not exist", bucket)
	}
	if entry.Kind != plugin.EngineCatalogKindBucket && entry.Term != plugin.EngineCatalogTermBucket {
		return fmt.Errorf("object ref group bucket %q resolved to %s/%s", bucket, entry.Term, entry.Kind)
	}
	return nil
}
