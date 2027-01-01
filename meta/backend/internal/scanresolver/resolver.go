package scanresolver

import (
	"fmt"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/resourcetree"

	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanflow"
	"gorm.io/gorm"
)

type Resolver struct {
	db *gorm.DB
}

func New(db *gorm.DB) *Resolver {
	return &Resolver{db: db}
}

func (r *Resolver) ResolveScope(tenantID uint, opts scanflow.Options) (scanflow.Scope, error) {
	engineID, err := r.ResolveEngineID(tenantID, opts)
	if err != nil {
		return scanflow.Scope{}, err
	}

	scanDepth, err := scanflow.NormalizeScanDepth(opts.ScanDepth, scanflow.ScanDepthBasic)
	if err != nil {
		return scanflow.Scope{}, err
	}
	if len(opts.Targets) > 0 && (opts.NodeID > 0 || opts.ItemID > 0 || len(opts.CatalogPaths) > 0 || len(opts.RefGroups) > 0) {
		return scanflow.Scope{}, fmt.Errorf("%w: mixed locator selectors", scanflow.ErrInvalidScope)
	}
	for _, target := range opts.Targets {
		loc, err := resourcetree.ParseURI(target)
		if err != nil || loc.EngineID != engineID {
			return scanflow.Scope{}, fmt.Errorf("%w: malformed or cross-engine target", scanflow.ErrInvalidScope)
		}
	}
	for _, path := range opts.CatalogPaths {
		if len(scanflow.UniqueNonEmpty([]string{path})) == 0 {
			return scanflow.Scope{}, fmt.Errorf("%w: empty catalog path", scanflow.ErrInvalidScope)
		}
	}
	if len(opts.RefGroups) > 0 && len(scanflow.NormalizeRefGroups(opts.RefGroups)) == 0 {
		return scanflow.Scope{}, fmt.Errorf("%w: empty content references", scanflow.ErrInvalidScope)
	}
	if opts.ItemID > 0 {
		if opts.NodeID > 0 {
			return scanflow.Scope{}, fmt.Errorf("%w: mixed node and item selectors", scanflow.ErrInvalidScope)
		}
		selector := opts
		selector.EngineID = 0
		selectedEngineID, err := r.ResolveEngineID(tenantID, selector)
		if err != nil || selectedEngineID != engineID {
			return scanflow.Scope{}, fmt.Errorf("%w: selector engine mismatch", scanflow.ErrInvalidScope)
		}
		return scanflow.Scope{
			EngineID:  engineID,
			Mode:      scanflow.ModeItem,
			Source:    scanflow.NormalizeSource(opts.Source),
			ScanDepth: scanDepth,
			Force:     opts.Force,
		}, nil
	}

	if opts.NodeID > 0 {
		if r.db == nil {
			return scanflow.Scope{}, fmt.Errorf("%w: node target resolver requires database", scanflow.ErrInvalidScope)
		}
		var node models.MetaNode
		if err := r.db.Where("tenant_id = ? AND engine_id = ? AND id = ?", tenantID, engineID, opts.NodeID).First(&node).Error; err != nil {
			return scanflow.Scope{}, fmt.Errorf("%w: node target not found: %w", scanflow.ErrInvalidScope, err)
		}
		target, err := gitNodeTarget(node)
		if err != nil {
			return scanflow.Scope{}, err
		}
		if target != "" {
			if len(opts.CatalogPaths) > 0 || len(opts.RefGroups) > 0 {
				return scanflow.Scope{}, fmt.Errorf("%w: mixed locator selectors", scanflow.ErrInvalidScope)
			}
			opts.Targets = []string{target}
		} else {
			opts.CatalogPaths = append(opts.CatalogPaths, scanflow.TargetPathsFromNode(node)...)
		}
	}
	catalogPaths := scanflow.UniqueNonEmpty(opts.CatalogPaths)

	return scanflow.Scope{
		EngineID:     engineID,
		Targets:      scanflow.UniqueNonEmpty(opts.Targets),
		Mode:         scanflow.ModeFor(opts, catalogPaths),
		CatalogPaths: catalogPaths,
		RefGroups:    scanflow.NormalizeRefGroups(opts.RefGroups),
		Source:       scanflow.NormalizeSource(opts.Source),
		ScanDepth:    scanDepth,
		Force:        opts.Force,
	}, nil
}

func (r *Resolver) ResolveEngineID(tenantID uint, opts scanflow.Options) (uint, error) {
	if opts.EngineID > 0 {
		return opts.EngineID, nil
	}
	if opts.NodeID > 0 {
		if r.db == nil {
			return 0, fmt.Errorf("node target resolver requires database")
		}
		var node models.MetaNode
		if err := r.db.Select("engine_id").Where("tenant_id = ? AND id = ?", tenantID, opts.NodeID).First(&node).Error; err != nil {
			return 0, fmt.Errorf("node target not found: %w", err)
		}
		return node.EngineID, nil
	}
	if opts.ItemID > 0 {
		if r.db == nil {
			return 0, fmt.Errorf("item target resolver requires database")
		}
		var item models.MetaItem
		if err := r.db.Select("engine_id").Where("tenant_id = ? AND id = ?", tenantID, opts.ItemID).First(&item).Error; err != nil {
			return 0, fmt.Errorf("item target not found: %w", err)
		}
		return item.EngineID, nil
	}
	for _, target := range opts.Targets {
		if id, ok := scanflow.EngineIDFromLocator(target); ok {
			return id, nil
		}
	}
	if len(opts.Targets) > 0 {
		return 0, fmt.Errorf("%w: no valid target engine", scanflow.ErrInvalidScope)
	}
	return 0, fmt.Errorf("engine_id is required")
}

// A Git node's full_name is a storage key. Only the persisted catalog path
// preserves the provider root and ref kind across the worker queue.
func gitNodeTarget(node models.MetaNode) (string, error) {
	path, ok := resourcetree.CatalogPathFromAttributes(node.Attributes)
	if !ok || len(path.Segments) < 2 || path.Segments[0].Term != plugin.EngineCatalogTermService || path.Segments[1].Term != "namespace" {
		return "", nil
	}
	if !authorizationfacts.IsGitNodeIdentityTarget(*path) || path.EngineID != node.EngineID || path.StoragePath() != node.FullName {
		return "", fmt.Errorf("%w: invalid Git node catalog path", scanflow.ErrInvalidScope)
	}
	last := path.Segments[len(path.Segments)-1]
	nodeType, name := last.Term, last.Name
	switch last.Term {
	case plugin.EngineCatalogTermDirectory:
		nodeType = "dir"
	case "ref":
		name = last.GitRefNodeName()
	}
	if nodeType != node.NodeType || name != node.Name {
		return "", fmt.Errorf("%w: Git node identity mismatch", scanflow.ErrInvalidScope)
	}
	loc, err := resourcetree.LocatorFromCatalogPath(*path, resourcetree.ResourceType(node.NodeType), &node.ID, nil)
	if err != nil {
		return "", fmt.Errorf("%w: %w", scanflow.ErrInvalidScope, err)
	}
	return loc.ToURI(), nil
}
