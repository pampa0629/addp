package scanruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"path"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/metapath"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
)

type fileDirectoryPlan struct {
	key                                     string
	path                                    string
	catalogPath                             plugin.EngineCatalogPath
	lakeRoot, containsLake, containsParquet bool
	files                                   []metaitem.StorageFileRef
	subdirs                                 []metaitem.StorageDirectoryRef
	ignored                                 []plugin.EngineCatalogEntry
	listingErr                              error
	detection                               *metaitem.DetectionResult
}

type fileScanPlan struct {
	// directories preserves the historical physical-path view used by tests and
	// diagnostics. catalogDirectories is authoritative for scan traversal.
	directories        map[string]*fileDirectoryPlan
	catalogDirectories map[string]*fileDirectoryPlan
	progress           *scanflow.FileProgress
	claimed            metaitem.ResourceClaimSet
	order              []string
	rootKeys           []string
	complete           bool
	nfsNode            bool
}

// prepareFileScan enumerates each physical directory once. Resolvers and processing
// consume this same inventory, including the descendants of a whole-layout item.
func (s *FilesystemCatalogRuntime) prepareFileScan(ctx context.Context, reader plugin.ContentReadableProvider, provider plugin.EngineCatalogProvider, conn plugin.ConnectionInfo, resource *commonModels.Engine, roots []string, depth string) (*fileScanPlan, error) {
	return s.prepareFileScanWithCatalogPaths(ctx, reader, provider, conn, resource, roots, nil, depth)
}

func (s *FilesystemCatalogRuntime) prepareFileScanWithCatalogPaths(ctx context.Context, reader plugin.ContentReadableProvider, provider plugin.EngineCatalogProvider, conn plugin.ConnectionInfo, resource *commonModels.Engine, roots []string, rootCatalogPaths []plugin.EngineCatalogPath, depth string) (*fileScanPlan, error) {
	plan := &fileScanPlan{directories: make(map[string]*fileDirectoryPlan), catalogDirectories: make(map[string]*fileDirectoryPlan), progress: scanflow.FileProgressFrom(ctx), complete: true}
	scope := scanresource.MetadataRefreshScope(ctx)
	plan.nfsNode = resource.EngineType == "nfs" && scope != nil && scope.Query.Kind == "node"
	plan.progress.Update(func(p *models.ScanProgress) { p.Phase = "discovering" })
	visiting := make(map[string]bool)
	var discover func(string, plugin.EngineCatalogPath) (string, error)
	discover = func(path string, catalogPath plugin.EngineCatalogPath) (string, error) {
		if err := scanresource.CheckScanContinuation(ctx); err != nil {
			return "", err
		}
		if catalogPath.Version == "" {
			catalogPath = plugin.FileDirectoryPath(resource.ID, path)
		}
		key := catalogPathKey(catalogPath)
		if visiting[key] {
			return "", fmt.Errorf("cyclic file catalog directory %q", path)
		}
		if _, found := plan.catalogDirectories[key]; found {
			return key, nil
		}
		visiting[key] = true
		defer delete(visiting, key)
		plan.progress.Operation("listing", path)
		files, dirs, ignored, err := s.listDirectoryWithCatalogPath(ctx, resource, provider, conn, path, catalogPath)
		for _, dir := range dirs {
			if plugin.IsLakeDirectoryMarker(dir.Name) {
				d := &fileDirectoryPlan{key: key, path: path, catalogPath: catalogPath, lakeRoot: true, containsLake: true}
				plan.catalogDirectories[key] = d
				if _, found := plan.directories[path]; !found {
					plan.directories[path] = d
				}
				return key, nil
			}
		}
		for _, entry := range ignored {
			if entry.Role == plugin.EngineCatalogRoleBranch && plugin.IsLakeDirectoryMarker(entry.Name) {
				d := &fileDirectoryPlan{key: key, path: path, catalogPath: catalogPath, lakeRoot: true, containsLake: true}
				plan.catalogDirectories[key] = d
				if _, found := plan.directories[path]; !found {
					plan.directories[path] = d
				}
				return key, nil
			}
		}
		// A worker writes by full name, while claims use the catalog path.
		// Refuse an ambiguous NFS inventory before resolution or any writes.
		if err == nil && plan.nfsNode {
			seen := make(map[string]bool, len(files))
			for _, file := range files {
				name := metapath.JoinFSPath(path, file.Name)
				if seen[name] || file.Path != name {
					return "", fmt.Errorf("ambiguous NFS file identity in directory %q", path)
				}
				seen[name] = true
			}
		}
		if scanresource.DirectDirectoryRefresh(ctx) {
			dirs = nil
		}
		d := &fileDirectoryPlan{key: key, path: path, catalogPath: catalogPath, files: files, subdirs: dirs, ignored: ignored, listingErr: err}
		plan.catalogDirectories[key] = d
		if _, found := plan.directories[path]; !found {
			plan.directories[path] = d
		}
		if err != nil {
			plan.complete = false
			return key, nil
		}
		plan.progress.Update(func(p *models.ScanProgress) { p.FilesDiscovered += int64(len(files)); p.DirectoriesDiscovered++ })
		for _, f := range files {
			if scanresource.ParquetPath(f.Path) {
				d.containsParquet = true
				break
			}
		}
		for _, dir := range dirs {
			childCatalogPath := dir.EngineCatalogPath
			if childCatalogPath.Version == "" {
				childCatalogPath = plugin.FileDirectoryPath(resource.ID, dir.Path)
			}
			childKey, err := discover(dir.Path, childCatalogPath)
			if err != nil {
				return "", err
			}
			child := plan.catalogDirectories[childKey]
			d.containsLake = d.containsLake || child.containsLake
			d.containsParquet = d.containsParquet || child.containsParquet
		}
		return key, nil
	}
	for i, root := range roots {
		catalogPath := plugin.EngineCatalogPath{}
		if i < len(rootCatalogPaths) {
			catalogPath = rootCatalogPaths[i]
		}
		rootKey, err := discover(root, catalogPath)
		if err != nil {
			return nil, err
		}
		plan.rootKeys = append(plan.rootKeys, rootKey)
		if d := plan.catalogDirectories[rootKey]; root != "" && d.containsParquet {
			if err := scanresource.VerifyLakeAncestors(ctx, resource, provider, "", scanresource.ParentDirectory(root)); err != nil {
				d.listingErr = err
				plan.complete = false
			}
		}
	}
	plan.progress.Update(func(p *models.ScanProgress) { p.FilesTotalKnown = plan.complete; p.Phase = "identifying" })
	var identify func(string, bool) error
	identify = func(key string, isRoot bool) error {
		if err := scanresource.CheckScanContinuation(ctx); err != nil {
			return err
		}
		d := plan.catalogDirectories[key]
		if d == nil || d.listingErr != nil || d.lakeRoot {
			return nil
		}
		plan.order = append(plan.order, key)
		plan.progress.Operation("identifying", d.path)
		// Git grants cover single versioned leaves. Directory composition claims
		// use physical paths and would combine files across independent refs.
		var detectionErr error
		if resource.EngineType != "git" {
			detectionReader := scanflow.ContentReaderForDepth(reader, depth)
			structureReader := modelStructureReader(resource, reader, depth)
			if isRoot || d.containsLake {
				candidates := scanflow.FileCatalogNonExclusiveCandidateSet(resource.ID, d.path, d.files, d.subdirs)
				candidates.StructureReader = structureReader
				d.detection, detectionErr = scanflow.ResolveNonExclusiveContentCandidates(ctx, detectionReader, conn, resource.ID, candidates)
			} else {
				var files []metaitem.StorageFileRef
				var dirs []metaitem.StorageDirectoryRef
				var err error
				if len(d.subdirs) > 0 {
					files, dirs, err = plan.recursive(d)
				}
				if err != nil {
					detectionErr = err
				} else {
					candidates := scanflow.FileCatalogDirectoryCandidateSet(resource.ID, d.path, d.files, d.subdirs, files, dirs)
					candidates.StructureReader = structureReader
					d.detection, detectionErr = scanflow.ResolveContentCandidates(ctx, detectionReader, conn, resource.ID, candidates)
				}
			}
		}
		if detectionErr != nil {
			// Never publish residual leaves or reconcile a partially observed composition.
			return detectionErr
		}

		if d.detection != nil && d.detection.Exclusive {
			return nil
		}
		for _, dir := range d.subdirs {
			childPath := dir.EngineCatalogPath
			if childPath.Version == "" {
				childPath = plugin.FileDirectoryPath(resource.ID, dir.Path)
			}
			if err := identify(catalogPathKey(childPath), false); err != nil {
				return err
			}
		}
		return nil
	}
	for i := range roots {
		refresh := scanresource.MetadataRefreshScope(ctx)
		if err := identify(plan.rootKeys[i], roots[i] == "" || (refresh != nil && refresh.Query.Kind == "node")); err != nil {
			return nil, err
		}
	}
	total, err := plan.normalizeItems(resource.ID)
	if err != nil {
		return nil, err
	}
	plan.progress.Update(func(p *models.ScanProgress) { p.ItemsPlanned = total })
	plan.progress.Update(func(p *models.ScanProgress) {
		p.ItemsTotalKnown = plan.complete
		p.Phase = "processing"
		p.Operation = ""
		p.CurrentPath = ""
	})
	return plan, nil
}

// recursive returns the cached subtree, preserving listing failures rather than
// passing an incomplete inventory to an exclusive dataset resolver.
func (p *fileScanPlan) recursive(d *fileDirectoryPlan) ([]metaitem.StorageFileRef, []metaitem.StorageDirectoryRef, error) {
	if d == nil {
		return nil, nil, fmt.Errorf("directory missing from file scan inventory")
	}
	if d.listingErr != nil {
		return nil, nil, d.listingErr
	}
	files := append([]metaitem.StorageFileRef(nil), d.files...)
	dirs := append([]metaitem.StorageDirectoryRef(nil), d.subdirs...)
	for _, child := range d.subdirs {
		childPath := child.EngineCatalogPath
		if childPath.Version == "" {
			childPath = plugin.FileDirectoryPath(d.catalogPath.EngineID, child.Path)
		}
		childFiles, childDirs, err := p.recursive(p.catalogDirectories[catalogPathKey(childPath)])
		if err != nil {
			return nil, nil, err
		}
		files = append(files, childFiles...)
		dirs = append(dirs, childDirs...)
	}
	return files, dirs, nil
}

func catalogPathKey(pathValue plugin.EngineCatalogPath) string {
	if pathValue.Version == "" || len(pathValue.Segments) == 0 {
		return ""
	}
	payload, err := json.Marshal(pathValue)
	if err != nil {
		return fmt.Sprintf("%s:%d:%s", pathValue.Version, pathValue.EngineID, pathValue.StringPath())
	}
	return string(payload)
}

func (p *fileScanPlan) directoryKeyFor(path string, catalogPath plugin.EngineCatalogPath) string {
	if catalogPath.Version != "" {
		return catalogPathKey(catalogPath)
	}
	for key, directory := range p.catalogDirectories {
		if directory.path == path {
			return key
		}
	}
	return ""
}

func (p *fileScanPlan) directoryKeyForPhysicalPath(path string, context *fileDirectoryPlan) string {
	var selected string
	selectedLength := -1
	for key, directory := range p.catalogDirectories {
		if directory.path != path || context == nil || !catalogPathIsPrefix(context.catalogPath, directory.catalogPath) {
			continue
		}
		if len(directory.catalogPath.Segments) > selectedLength {
			selected, selectedLength = key, len(directory.catalogPath.Segments)
		}
	}
	return selected
}

func catalogPathIsPrefix(prefix, value plugin.EngineCatalogPath) bool {
	if prefix.Version == "" || prefix.Version != value.Version || prefix.EngineID != value.EngineID || len(prefix.Segments) > len(value.Segments) {
		return false
	}
	for i, segment := range prefix.Segments {
		if segment != value.Segments[i] {
			return false
		}
	}
	return true
}

// normalizeItems assigns exactly one processing owner to each canonical identity.
// Ancestor claims remain effective across the inventory; processing and force
// reconciliation both consume the normalized owner directory.
func (p *fileScanPlan) normalizeItems(engineID uint) (int64, error) {
	type plannedItem struct {
		item   *metaitem.DetectedItem
		owner  string
		native bool
	}
	selected := map[string]plannedItem{}
	fingerprints := []string{}
	active := map[string]bool{}
	p.claimed = metaitem.ResourceClaimSet{}
	for _, dir := range p.order {
		active[dir] = true
	}
	for _, dir := range p.order {
		d := p.catalogDirectories[dir]
		if d.detection == nil {
			continue
		}
		for path, claimed := range d.detection.Claims {
			if claimed {
				p.claimed[path] = true
			}
		}
		for _, item := range d.detection.Items {
			planned, ok := scanresource.PlanFileDetectedItem(engineID, d.path, item, plugin.EngineCatalogTermFile)
			if !ok {
				continue
			}
			p.claimed[planned.FullName] = true
			owner := dir
			if item.Layout != format.LayoutWhole {
				ownerPath := path.Dir(planned.FullName)
				if ownerPath == "." {
					ownerPath = ""
				}
				owner = p.directoryKeyForPhysicalPath(ownerPath, d)
			}
			if !active[owner] {
				return 0, fmt.Errorf("logical file item %q has no owner directory in the scan plan", planned.FullName)
			}
			previous, exists := selected[planned.Fingerprint]
			if !exists {
				fingerprints = append(fingerprints, planned.Fingerprint)
			}
			if !exists || (!previous.native && dir == owner) {
				selected[planned.Fingerprint] = plannedItem{item: item, owner: owner, native: dir == owner}
			}
		}
		d.detection.Items = nil
	}
	for _, fingerprint := range fingerprints {
		selectedItem := selected[fingerprint]
		d := p.catalogDirectories[selectedItem.owner]
		if d.detection == nil {
			d.detection = &metaitem.DetectionResult{}
		}
		d.detection.Items = append(d.detection.Items, selectedItem.item)
	}
	total := int64(len(fingerprints))
	for _, dir := range p.order {
		d := p.catalogDirectories[dir]
		if d.detection != nil && d.detection.Exclusive {
			continue
		}
		for _, file := range d.files {
			if !p.claimed[file.Path] {
				total++
			}
		}
	}
	return total, nil
}
