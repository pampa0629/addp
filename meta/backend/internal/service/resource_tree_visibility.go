package service

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/resourcetree"
	"gorm.io/gorm"
)

type MetadataVisibilityCheck func(context.Context, []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error)
type metadataVisibilityKey struct{}
type navigationVisibilityKey struct{}
type expandedFileKey struct{}
type NavigationVisibilityCheck func(context.Context, authorization.SourceNavigationCheckRequest) (*authorization.SourceMetadataCheck, error)

func WithNavigationVisibility(ctx context.Context, check NavigationVisibilityCheck) context.Context {
	return context.WithValue(ctx, navigationVisibilityKey{}, check)
}

// WithMetadataVisibility scopes the check to one user request. Expanded file
// paths can invoke it for two independent batches at once.
// Runtime facts and scan readers retain their separately guarded machine paths.
func WithMetadataVisibility(ctx context.Context, check MetadataVisibilityCheck) context.Context {
	return context.WithValue(ctx, metadataVisibilityKey{}, check)
}

func metadataVisibility(ctx context.Context) (MetadataVisibilityCheck, bool) {
	check, ok := ctx.Value(metadataVisibilityKey{}).(MetadataVisibilityCheck)
	return check, ok
}

func filterMetadataResourceTree(ctx context.Context, root *resourcetree.TreeNode, engineID uint, resolve func(context.Context, uint) (plugin.EngineCatalogPath, error), check MetadataVisibilityCheck) (*resourcetree.TreeNode, error) {
	if root == nil || check == nil || resolve == nil {
		return nil, commonapi.ErrForbidden
	}
	targets := []plugin.EngineCatalogPath{}
	keys := map[string]string{}
	nodeCheck, checkNodes := ctx.Value(navigationVisibilityKey{}).(NavigationVisibilityCheck)
	engineType, _ := root.Metadata["engine_type"].(string)
	rootPath, managedRoot := authorizationfacts.NavigationRoot(engineType, engineID)
	nodes := []*resourcetree.TreeNode{}
	paths := []plugin.EngineCatalogPath{}
	var collect func(*resourcetree.TreeNode, plugin.EngineCatalogPath) error
	collect = func(node *resourcetree.TreeNode, parent plugin.EngineCatalogPath) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if node == nil {
			return nil
		}
		loc, err := resourcetree.ParseURI(node.Locator)
		if err != nil || loc.EngineID != engineID {
			return commonapi.ErrForbidden
		}
		if loc.ItemID != nil {
			target, err := resolve(ctx, *loc.ItemID)
			if errors.Is(err, errMetadataItemIdentity) || errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if target.EngineID != engineID {
				return commonapi.ErrForbidden
			}
			key, err := authorization.EncodeSharingTarget(target)
			if err != nil {
				return commonapi.ErrForbidden
			}
			keys[node.Locator] = string(key)
			targets = append(targets, target)
		}
		var path plugin.EngineCatalogPath
		if checkNodes && managedRoot && loc.NodeID != nil && loc.ItemID == nil {
			if node == root {
				path = rootPath
			} else if parent.EngineID != 0 {
				// Provider-owned catalog attributes preserve kinds that a ResourceType
				// cannot carry. Git refs are the important case because `ref` is the
				// locator type while the authorization segment must be branch, tag or
				// commit. Use the structured path when it is a direct child of the
				// trusted parent, then retain the generic mapping for legacy engines.
				if catalogPath, ok := resourcetree.CatalogPathFromAttributes(node.Metadata); ok &&
					catalogPath.EngineID == engineID && len(catalogPath.Segments) == len(parent.Segments)+1 &&
					len(parent.Segments) <= len(catalogPath.Segments) && slices.Equal(catalogPath.Segments[:len(parent.Segments)], parent.Segments) &&
					authorizationfacts.ValidNodeIdentityTarget(*catalogPath) {
					path = *catalogPath
				} else {
					part := plugin.EngineCatalogSegment{Term: node.Type, Kind: node.Type, Name: node.Label}
					switch node.Type {
					case "schema", "database":
						part.Kind = "namespace"
					case "dir":
						part.Term = "directory"
						part.Kind = "directory"
					}
					path = parent
					path.Segments = append(slices.Clone(parent.Segments), part)
				}
			}
			fullName, _ := node.Metadata["full_name"].(string)
			expected, nameErr := nodeIdentityFullName(path)
			if nameErr == nil && authorizationfacts.NodeIdentityMatchesEngine(engineType, path) && expected == fullName {
				paths = append(paths, path)
				nodes = append(nodes, node)
			} else {
				path = plugin.EngineCatalogPath{}
			}
		}
		for _, child := range node.Children {
			if err := collect(child, path); err != nil {
				return err
			}
		}
		return nil
	}
	if err := collect(root, plugin.EngineCatalogPath{}); err != nil {
		return nil, err
	}
	observe := observeMetadataVisibility
	if ctx.Value(expandedFileKey{}) == true && len(targets) > metadataBatchSize {
		observe = observeExpandedFileVisibility
	}
	visible, err := observe(ctx, targets, check)
	if err != nil {
		return nil, err
	}
	navigation := map[string]bool{}
	if checkNodes && managedRoot {
		for offset := 0; offset < len(paths); offset += 200 {
			end := offset + 200
			if end > len(paths) {
				end = len(paths)
			}
			query := authorization.SourceNavigationCheckRequest{Targets: paths[offset:end]}
			result, err := nodeCheck(ctx, query)
			if err != nil {
				return nil, err
			}
			if !result.MatchesNavigation(query) {
				return nil, commonapi.ErrForbidden
			}
			for i, target := range result.Targets {
				navigation[nodes[offset+i].Locator] = target.Visible
			}
		}
	}
	var prune func(*resourcetree.TreeNode) (*resourcetree.TreeNode, int)
	prune = func(node *resourcetree.TreeNode) (*resourcetree.TreeNode, int) {
		if node == nil {
			return nil, 0
		}
		loc, _ := resourcetree.ParseURI(node.Locator)
		isItem := loc.ItemID != nil
		if isItem && !visible[keys[node.Locator]] {
			return nil, 0
		}
		children := []*resourcetree.TreeNode{}
		count := 0
		for _, child := range node.Children {
			safe, n := prune(child)
			if safe != nil {
				children = append(children, safe)
				count += n
			}
		}
		if !isItem && len(children) == 0 && !navigation[node.Locator] {
			return nil, 0
		}
		if isItem {
			count = 1
		}
		// Explicit navigation/identity projection. Never copy arbitrary attributes,
		// source statistics, samples, comments or a pre-filter item count.
		safe := &resourcetree.TreeNode{ID: node.ID, Locator: node.Locator, Label: node.Label, Type: node.Type, TypeLabel: node.TypeLabel, Icon: node.Icon, Children: children, HasChildren: len(children) > 0, Metadata: map[string]interface{}{}}
		for _, key := range []string{"engine_id", "engine_type", "engine_family", "node_id", "item_id", "full_name", "data_type", "format", "layout"} {
			if value, ok := node.Metadata[key]; ok {
				safe.Metadata[key] = value
			}
		}
		// Extraction facts are safe capability metadata. Keep only the fields
		// needed by consumers to distinguish an identified document from one
		// that has no complete text reader result. Never copy excerpts, errors,
		// or arbitrary capability attributes into a user resource tree.
		if capabilities, ok := node.Metadata["capabilities"].(map[string]interface{}); ok {
			if extraction, ok := capabilities["extraction"].(map[string]interface{}); ok {
				projected := map[string]interface{}{}
				for _, key := range []string{"status", "extractor_available", "text_extracted", "text_truncated"} {
					if value, exists := extraction[key]; exists {
						projected[key] = value
					}
				}
				if len(projected) > 0 {
					safe.Metadata["capabilities"] = map[string]interface{}{"extraction": projected}
				}
			}
		}
		if !isItem {
			safe.Metadata["item_count"] = count
			// An exact item can keep ancestors in the tree without granting
			// node navigation. Do not expose range facts on those ancestors.
			if navigation[node.Locator] {
				for _, key := range []string{"scan_status", "scanned_depth", "scanned_at"} {
					if value, ok := node.Metadata[key].(string); ok && value != "" {
						safe.Metadata[key] = value
					}
				}
			}
		}
		safe.Metadata["has_children"] = safe.HasChildren
		return safe, count
	}
	safe, _ := prune(root)
	return safe, nil
}

func limitVisibleTreeDepth(node *resourcetree.TreeNode, depth int) {
	if node == nil || depth < 0 {
		return
	}
	if depth == 0 {
		node.Children = []*resourcetree.TreeNode{}
		return
	}
	for _, child := range node.Children {
		limitVisibleTreeDepth(child, depth-1)
	}
}

func findVisibleTreePath(root *resourcetree.TreeNode, locator string) []*resourcetree.TreeNode {
	requested, err := resourcetree.ParseURI(locator)
	if err != nil {
		return nil
	}
	var find func(*resourcetree.TreeNode) []*resourcetree.TreeNode
	find = func(node *resourcetree.TreeNode) []*resourcetree.TreeNode {
		if node == nil {
			return nil
		}
		loc, err := resourcetree.ParseURI(node.Locator)
		if err != nil || loc.EngineID != requested.EngineID {
			return nil
		}
		matches := node.Locator == locator
		if requested.ItemID != nil {
			matches = loc.ItemID != nil && *requested.ItemID == *loc.ItemID
		} else if requested.NodeID != nil {
			matches = loc.NodeID != nil && *requested.NodeID == *loc.NodeID
		}
		if matches {
			return []*resourcetree.TreeNode{node}
		}
		for _, child := range node.Children {
			if tail := find(child); len(tail) > 0 {
				return append([]*resourcetree.TreeNode{node}, tail...)
			}
		}
		return nil
	}
	return find(root)
}

const (
	metadataBatchSize    = 200
	alignedFileBatchSize = metadataBatchSize - metadataBatchSize%authorizationfacts.MaxAuthorizationFactsQueryItems
)

// Keep the minimum number of System checks. A 200-target check costs four
// facts reads (64+64+64+8). Pack 192 where possible and use the spare slots
// in the earliest checks only when needed to avoid adding a System call.
func expandedFileBatchSizes(total int) []int {
	count := (total + metadataBatchSize - 1) / metadataBatchSize
	extra := max(0, total-count*alignedFileBatchSize)
	sizes := make([]int, count)
	remaining := total
	for i := range sizes {
		add := min(extra, metadataBatchSize-alignedFileBatchSize)
		sizes[i] = min(remaining, alignedFileBatchSize+add)
		extra -= add
		remaining -= sizes[i]
	}
	return sizes
}

func expandedFileBatches(targets []plugin.EngineCatalogPath) [][]plugin.EngineCatalogPath {
	batches := slices.Collect(slices.Chunk(targets, metadataBatchSize))
	// With an already aligned or larger tail, no batch boundary moves.
	// Fingerprints are needed only to decide whether regrouping is safe.
	if len(batches) < 2 || len(batches[len(batches)-1]) >= alignedFileBatchSize {
		return batches
	}
	// Invalid or shared fingerprints can change per-check validation or
	// deduplication when moved across boundaries. Leave those batches intact.
	seen := make(map[string]struct{}, len(targets))
	for _, target := range targets {
		fp, err := authorizationfacts.PrimaryCandidateFingerprint(target)
		if _, duplicate := seen[fp]; err != nil || duplicate {
			return batches
		}
		seen[fp] = struct{}{}
	}
	for i, size := range expandedFileBatchSizes(len(targets)) {
		batches[i] = targets[:size:size]
		targets = targets[size:]
	}
	return batches
}

// Only the System calls overlap. Identity resolution is already complete and
// navigation waits for every validated batch. Merge in candidate order even
// if the same identity occurs in different batches.
func observeExpandedFileVisibility(ctx context.Context, targets []plugin.EngineCatalogPath, check MetadataVisibilityCheck) (map[string]bool, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	batches := expandedFileBatches(targets)
	parts := make([]map[string]bool, len(batches))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(parts) {
					return
				}
				part, err := observeMetadataVisibility(ctx, batches[i], check)
				if err != nil {
					cancel(err)
					return
				}
				parts[i] = part
			}
		}()
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	visible := make(map[string]bool, len(targets))
	for _, part := range parts {
		maps.Copy(visible, part)
	}
	return visible, nil
}

// Shared by tree, list and detail consumers. No partial result or cached Allow.
func observeMetadataVisibility(ctx context.Context, targets []plugin.EngineCatalogPath, check MetadataVisibilityCheck) (map[string]bool, error) {
	if check == nil {
		return nil, commonapi.ErrForbidden
	}
	visible := map[string]bool{}
	for offset := 0; offset < len(targets); offset += metadataBatchSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(offset+metadataBatchSize, len(targets))
		batch := targets[offset:end]
		result, err := check(ctx, batch)
		if err != nil {
			return nil, err
		}
		if !result.Matches(authorization.SourceMetadataCheckRequest{Targets: batch}) {
			return nil, commonapi.ErrForbidden
		}
		for _, item := range result.Targets {
			key, _ := authorization.EncodeSharingTarget(item.Target)
			visible[string(key)] = item.Visible
		}
	}
	return visible, nil
}
