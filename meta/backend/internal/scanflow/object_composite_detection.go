package scanflow

import (
	"context"
	"sort"
	"strings"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/scanresource"
)

type ObjectCatalogCompositeDetectionError struct {
	Bucket string
	Prefix string
	Err    error
}

func DetectObjectCatalogCompositeItems(
	ctx context.Context,
	contentReader plugin.ContentReadableProvider,
	structureReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	engineID uint,
	resources []scanresource.StorageResource,
	scanPrefix string,
	deepScan bool,
	excludedParents map[string]bool,
) (map[string]bool, []scanresource.ObjectCompositeItem, []ObjectCatalogCompositeDetectionError) {
	skipPaths := map[string]bool{}
	// Manifest validation establishes the whole boundary at both depths. Keep
	// its bounded structural read separate from deep content enhancement.
	manifestReader := contentReader
	if !deepScan {
		contentReader = nil
	}

	scanPrefix = strings.Trim(scanPrefix, "/")
	groups := scanresource.ObjectResourcesByParentPrefix(resources)
	// Keep ordinary candidate groups directory-local. OBJ may refer to nested
	// images; match those only against this scan's observed same-bucket files.
	modelReferences := map[string]map[string]metaitem.StorageFileRef{}
	subtreeSize := map[string]int{}
	for _, resource := range resources {
		if resource.NodeType == plugin.EngineCatalogKindObject {
			for parent := scanresource.ParentObjectPath(resource.Path); parent != ""; parent = scanresource.ParentObjectPath(parent) {
				subtreeSize[resource.RootName+"\x00"+strings.TrimSuffix(parent, "/")]++
			}
			entry := resource.StorageFileRef()
			entry.Path = strings.Trim(resource.Path, "/")
			if modelReferences[resource.RootName] == nil {
				modelReferences[resource.RootName] = map[string]metaitem.StorageFileRef{}
			}
			modelReferences[resource.RootName][entry.Path] = entry
		}
	}
	for key, group := range scanresource.ObjectResourcesByPartitionRootPrefix(resources) {
		groups[key] = append(groups[key], group...)
	}
	items := make([]scanresource.ObjectCompositeItem, 0)
	warnings := make([]ObjectCatalogCompositeDetectionError, 0)
	rasterMosaicItems, rasterMosaicWarnings := detectRasterMosaicCompositeItems(ctx, manifestReader, connInfo, engineID, resources, skipPaths)
	items = append(items, rasterMosaicItems...)
	warnings = append(warnings, rasterMosaicWarnings...)
	groupKeys := make([]string, 0, len(groups))
	for groupKey := range groups {
		groupKeys = append(groupKeys, groupKey)
	}
	sort.Slice(groupKeys, func(i, j int) bool {
		_, leftPrefix := scanresource.SplitObjectCompositeGroupKey(groupKeys[i])
		_, rightPrefix := scanresource.SplitObjectCompositeGroupKey(groupKeys[j])
		leftDepth := strings.Count(strings.Trim(leftPrefix, "/"), "/")
		rightDepth := strings.Count(strings.Trim(rightPrefix, "/"), "/")
		if leftDepth != rightDepth {
			return leftDepth > rightDepth
		}
		return groupKeys[i] < groupKeys[j]
	})

	for _, groupKey := range groupKeys {
		group := scanresource.UnclaimedObjectResources(groups[groupKey], skipPaths)
		if len(group) == 0 {
			continue
		}
		bucket, prefix := scanresource.SplitObjectCompositeGroupKey(groupKey)
		if scanPrefix != "" && prefix != scanPrefix && !strings.HasPrefix(prefix, scanPrefix+"/") {
			continue
		}
		if len(group) == 1 && structureReader == nil && strings.Trim(scanresource.ParentObjectPath(group[0].Path), "/") == prefix {
			continue
		}
		candidates := ContentCandidateSet{
			ResolveOptions:       metaitem.ResolveOptions{IncompleteSubtree: subtreeSize[groupKey] != len(group)},
			DirPath:              prefix,
			StructureReader:      structureReader,
			Files:                scanresource.StorageResourcesToFileRefs(scanresource.ObjectResourcesByParentPrefix(group)[groupKey]),
			ModelReferenceFiles:  modelReferences[bucket],
			RecursiveFiles:       scanresource.StorageResourcesToFileRefs(group),
			EngineCatalogPathFor: plugin.ObjectItemPathForBucket(engineID, bucket),
		}
		resolve := ResolveContentCandidates
		if prefix == "" || excludedParents[bucket+"/"+prefix] {
			resolve = ResolveNonExclusiveContentCandidates
		}
		detection, err := resolve(ctx, contentReader, connInfo, engineID, candidates)
		if err != nil {
			warnings = append(warnings, ObjectCatalogCompositeDetectionError{
				Bucket: bucket,
				Prefix: prefix,
				Err:    err,
			})
			continue
		}
		if detection == nil || len(detection.Items) == 0 {
			continue
		}
		acceptedAny := false
		for _, detected := range detection.Items {
			if detected == nil {
				continue
			}
			if prefix == "" && detected.Layout != format.LayoutMulti && !(detected.Layout == format.LayoutSingle && (detected.Format == "3ds" || detected.Format == "dae" || detected.Format == "obj" || detected.Format == "glb") && structureReader != nil) {
				continue
			}
			for _, path := range detected.RefFilePaths() {
				skipPaths[strings.Trim(path, "/")] = true
			}
			acceptedAny = true
			items = append(items, scanresource.ObjectCompositeItem{
				Bucket: bucket,
				Prefix: prefix,
				Item:   detected,
				Claims: detection.Claims,
			})
		}
		if acceptedAny {
			for path, claimed := range detection.Claims {
				if claimed {
					skipPaths[strings.Trim(path, "/")] = true
				}
			}
		}
	}
	// Exclusive whole scopes own their auxiliary files and internal prefixes as
	// well as their content refs. None may be rebuilt as independent resources.
	for _, composite := range items {
		if composite.Item == nil || composite.Item.Layout != format.LayoutWhole {
			continue
		}
		prefix := strings.Trim(composite.Prefix, "/")
		if prefix == "" {
			continue
		}
		for _, resource := range resources {
			p := strings.Trim(resource.Path, "/")
			if resource.RootName == composite.Bucket && (p == prefix || strings.HasPrefix(p, prefix+"/")) {
				skipPaths[p] = true
			}
		}
	}
	return skipPaths, items, warnings
}
