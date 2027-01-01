package scanruntime

import (
	"context"
	"fmt"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/common/resourcetree"
	"github.com/addp/meta/internal/metaattr"
	"github.com/addp/meta/internal/models"
	metarepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
)

// ScanNativeTables follows the authoritative catalog. Cleanup runs only after a
// complete listing of the selected branch; a single-table scan cannot prune siblings.
func (s *DatabaseRuntime) ScanNativeTables(ctx context.Context, p plugin.EnginePlugin, req scanflow.DispatchRequest, target plugin.EngineCatalogPath) (scanflow.DispatchResult, error) {
	result := scanflow.DispatchResult{}
	model := p.(plugin.EngineCatalogModelProvider).EngineCatalogModel()
	catalog := p.(plugin.EngineCatalogProvider)
	facts := p.(plugin.EngineCatalogFactsProvider)
	conn := plugin.ConnectionInfo(req.Resource.ConnectionInfo)
	root, err := metarepo.EnsureEngineCatalogRootNode(s.repo, req.TenantID, req.Resource, p)
	if err != nil {
		return result, err
	}
	storeTable := func(parent *models.MetaNode, path plugin.EngineCatalogPath) error {
		if err := scanresource.CheckRefreshContent(ctx, path); err != nil {
			return err
		}
		if err := scanresource.CheckCollectionRead(ctx, req.Resource); err != nil {
			return err
		}
		tableFacts, err := facts.DescribeEngineCatalogFacts(ctx, conn, path, plugin.EngineCatalogFactsOptions{})
		if err != nil {
			return err
		}
		info := plugin.EngineCatalogFactsTableInfo(tableFacts)
		if info == nil {
			return fmt.Errorf("catalog returned no native table facts")
		}
		identity, err := resourcetree.DataItemIdentityFromCatalogPath(model, path)
		if err != nil {
			return err
		}
		attrs := models.JSONMap{}
		if req.ScanDepth == models.ScannedDepthBasic {
			info = &datatype.TableInfo{Name: info.Name, Kind: info.Kind, Native: map[string]any{
				"table_uuid": info.Native["table_uuid"], "metadata_location": info.Native["metadata_location"],
			}}
		}
		metaattr.ApplyTableItemAttributes(attrs, info)
		metaattr.SetItem(attrs, "format", string(format.FormatIceberg))
		item, err := s.repo.UpsertItemWithDepth(req.TenantID, req.Resource.ID, parent, "table", info.Name, identity.FullName, attrs, nil, nil, nil, req.ScanDepth)
		if err == nil {
			result.Items++
			result.Fields += len(info.Fields)
			if s.tableIndexer != nil {
				s.tableIndexer.IndexTechnicalMetadata(ctx, req.Resource, req.TenantID, parent, item)
			}
		}
		return err
	}
	branch := func(parent *models.MetaNode, path plugin.EngineCatalogPath) (*models.MetaNode, error) {
		name, err := resourcetree.CatalogFullName(model, path)
		if err != nil {
			return nil, err
		}
		last := path.Segments[len(path.Segments)-1]
		return s.repo.UpsertNode(req.TenantID, req.Resource.ID, parent, last.Term, last.Name, &name, nil)
	}
	var walk func(*models.MetaNode, plugin.EngineCatalogPath) error
	walk = func(node *models.MetaNode, path plugin.EngineCatalogPath) error {
		recursive := !scanresource.DirectDirectoryRefresh(ctx)
		if err := scanresource.CheckRefreshEnumeration(ctx, path, recursive); err != nil {
			return err
		}
		if err := scanresource.CheckCollectionRead(ctx, req.Resource); err != nil {
			return err
		}
		children, err := catalog.ListChildren(ctx, conn, path, plugin.ListOptions{})
		if err != nil {
			return err
		}
		nodes, items := map[string]bool{}, map[string]bool{}
		for _, child := range children {
			fullName, err := resourcetree.CatalogFullName(model, child.Path)
			if err != nil {
				return err
			}
			if child.Role == plugin.EngineCatalogRoleLeaf {
				if err = storeTable(node, child.Path); err != nil {
					return err
				}
				items[fullName] = true
			} else {
				next, err := branch(node, child.Path)
				if err != nil {
					return err
				}
				if recursive {
					if err = walk(next, child.Path); err != nil {
						return err
					}
				}
				nodes[fullName] = true
			}
		}
		if !recursive {
			return nil
		}
		if _, err = s.repo.SoftDeleteItemsByNodeExceptFullNames(node.ID, items); err != nil {
			return err
		}
		if _, err = s.repo.SoftDeleteChildNodesExceptFullNames(ctx, node, nodes); err != nil {
			return err
		}
		result.CatalogNodes++
		return s.repo.FinalizeNodeStateWithDepth(node, "completed", "", req.ScanDepth)
	}
	parent := root
	for i, part := range target.Segments[1:] {
		path := target
		path.Segments = path.Segments[:i+2]
		if part.Term == "table" {
			err = storeTable(parent, path)
			return result, err
		}
		parent, err = branch(parent, path)
		if err != nil {
			return result, err
		}
	}
	err = walk(parent, target)
	return result, err
}
