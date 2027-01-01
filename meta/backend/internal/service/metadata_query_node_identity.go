package service

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/resourcetree"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

// ResolveNodeIdentity reads only node identity columns in one committed snapshot.
// It does not query an engine, read item attributes or make a permission decision.
func (s *MetadataQueryService) ResolveNodeIdentity(ctx context.Context, tenantID uint, input authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, error) {
	if tenantID == 0 || input.Validate() != nil {
		return nil, commonapi.ErrBadRequest
	}
	var result *authorizationfacts.NodeIdentity
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		result, _, err = resolveNodeIdentitySnapshot(tx, tenantID, input)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return result, result.Validate(tenantID, input)
}

func resolveNodeIdentitySnapshot(tx *gorm.DB, tenantID uint, input authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, uint, error) {
	target := input.Target
	target.Segments = append([]plugin.EngineCatalogSegment(nil), target.Segments...)
	result := &authorizationfacts.NodeIdentity{TenantID: tenantID, Target: target}
	rootType, childType := "server", "schema"
	if target.Segments[0].Term == "service" {
		rootType, childType = "service", "bucket"
	}
	if target.Segments[0].Term == "root" {
		rootType, childType = "root", "dir"
	}
	var roots []models.MetaNode
	query := tx.Model(&models.MetaNode{}).Select("id,tenant_id,engine_id,node_type,parent_node_id,name,full_name").
		Where("tenant_id=? AND engine_id=? AND node_type=? AND parent_node_id IS NULL AND deleted_at IS NULL", tenantID, target.EngineID, rootType)
	if err := query.Limit(2).Find(&roots).Error; err != nil {
		return nil, 0, err
	}
	if len(roots) == 0 {
		return result, 0, nil
	}
	if len(roots) != 1 || roots[0].FullName != "" {
		return nil, 0, errors.New("ambiguous node root identity")
	}
	parent := roots[0].ID
	gitPath := authorizationfacts.IsGitNodeIdentityTarget(target)
	for i, segment := range target.Segments[1:] {
		if rootType == "server" {
			childType = segment.Term
		}
		if gitPath {
			childType = segment.Term
			if childType == "directory" {
				childType = "dir"
			}
		} else if rootType == "service" && i > 0 {
			childType = "prefix"
		}
		var nodes []models.MetaNode
		name := segment.Name
		columns := "id,name,full_name"
		if gitPath && childType == "ref" {
			columns += ",attributes"
			name = segment.GitRefNodeName()
		}
		if err := tx.Model(&models.MetaNode{}).Select(columns).Where("tenant_id=? AND engine_id=? AND parent_node_id=? AND node_type=? AND name=? AND deleted_at IS NULL", tenantID, target.EngineID, parent, childType, name).Limit(2).Find(&nodes).Error; err != nil {
			return nil, 0, err
		}
		if len(nodes) == 0 {
			return result, 0, nil
		}
		prefix := target
		prefix.Segments = target.Segments[:i+2]
		expected, err := nodeIdentityFullName(prefix)
		if err != nil {
			return nil, 0, err
		}
		if len(nodes) != 1 || nodes[0].FullName != expected {
			return nil, 0, errors.New("ambiguous node identity")
		}
		// A display name cannot prove whether this is a branch, tag or commit.
		if gitPath && childType == "ref" {
			actual, ok := resourcetree.CatalogPathFromAttributes(nodes[0].Attributes)
			if !ok || actual.EngineID != target.EngineID || !slices.Equal(actual.Segments, prefix.Segments) {
				return result, 0, nil
			}
		}
		parent = nodes[0].ID
		if childType == "dir" || childType == "prefix" || childType == "bucket" {
			var whole int64
			if err := tx.Model(&models.MetaItem{}).Where("tenant_id=? AND engine_id=? AND node_id=? AND attributes -> 'item' ->> 'layout'='whole' AND deleted_at IS NULL", tenantID, target.EngineID, parent).Count(&whole).Error; err != nil {
				return nil, 0, err
			}
			if whole > 0 {
				return result, 0, nil
			}
		}
	}
	result.Exists = true
	return result, parent, nil
}

func nodeIdentityFullName(path plugin.EngineCatalogPath) (string, error) {
	if len(path.Segments) == 0 {
		return "", errors.New("missing node identity")
	}
	if authorizationfacts.IsGitNodeIdentityTarget(path) {
		return path.StoragePath(), nil
	}
	last := path.Segments[len(path.Segments)-1]
	switch last.Term {
	case "namespace":
		return resourcetree.CatalogFullName(plugin.IcebergCatalogModel(), path)
	case "directory", "prefix":
		return path.StringPath(), nil
	default:
		return last.Name, nil
	}
}

// QueryNodeIdentities enumerates only direct owner nodes in one read-only
// snapshot. Whole-container ownership is checked internally, but item identities,
// technical attributes, item counts and source IO are never returned.
func (s *MetadataQueryService) QueryNodeIdentities(ctx context.Context, tenantID uint, input authorizationfacts.NodeIdentityOwnerPageQuery) (*authorizationfacts.NodeIdentityPage, error) {
	if tenantID == 0 || input.Validate() != nil {
		return nil, commonapi.ErrBadRequest
	}
	result := &authorizationfacts.NodeIdentityPage{Page: input.Page, PageSize: input.PageSize, Nodes: []authorizationfacts.NodeIdentity{}}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		parent, id, err := resolveNodeIdentitySnapshot(tx, tenantID, authorizationfacts.NodeIdentityQuery{Target: input.Target})
		if err != nil {
			return err
		}
		result.Parent = *parent
		if !parent.Exists || (input.Target.Segments[0].Term == "server" && input.NamespaceTerm != "namespace" && len(input.Target.Segments) != 1) {
			return nil
		}
		childType := input.NamespaceTerm
		if input.Target.Segments[0].Term == "service" {
			if len(input.Target.Segments) == 1 {
				// Object and Git engines share the service root shape. Inspect both
				// root child kinds and map each row to its canonical target below.
				childType = "service-root"
			} else if authorizationfacts.IsGitNodeIdentityTarget(input.Target) {
				childType = "namespace"
				if len(input.Target.Segments) > 1 {
					switch input.Target.Segments[len(input.Target.Segments)-1].Term {
					case "namespace":
						childType = "repository"
					case "repository":
						childType = "ref"
					case "ref", "directory":
						childType = "dir"
					}
				}
			} else {
				childType = "bucket"
				if len(input.Target.Segments) > 1 {
					childType = "prefix"
				}
			}
		}
		if input.Target.Segments[0].Term == "root" {
			childType = "dir"
		}
		query := tx.Model(&models.MetaNode{}).Where("tenant_id=? AND engine_id=? AND parent_node_id=? AND deleted_at IS NULL", tenantID, input.Target.EngineID, id)
		if childType == "service-root" {
			query = query.Where("node_type IN ?", []string{"bucket", "namespace"})
		} else {
			query = query.Where("node_type=?", childType)
		}
		if childType == "dir" || childType == "prefix" || childType == "bucket" {
			query = query.Where("NOT EXISTS (SELECT 1 FROM meta.meta_item i WHERE i.tenant_id=meta.meta_node.tenant_id AND i.engine_id=meta.meta_node.engine_id AND i.node_id=meta.meta_node.id AND i.attributes -> 'item' ->> 'layout'='whole' AND i.deleted_at IS NULL)")
		}
		var total int64
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		result.Total = int(total)
		var nodes []models.MetaNode
		if err := query.Select("id,name,full_name,node_type,attributes").Order("name ASC,id ASC").Limit(input.PageSize).Offset((input.Page - 1) * input.PageSize).Find(&nodes).Error; err != nil {
			return err
		}
		for _, node := range nodes {
			target := input.Target
			term, kind := childType, childType
			switch childType {
			case "service-root":
				term, kind = node.NodeType, node.NodeType
				if node.NodeType == "bucket" {
					term, kind = "bucket", "bucket"
				}
			case "dir":
				term, kind = "directory", "directory"
			case "database", "schema":
				kind = "namespace"
			case "namespace", "repository", "ref":
				kind = childType
				term = childType
				if childType == "ref" {
					catalogPath, ok := resourcetree.CatalogPathFromAttributes(node.Attributes)
					if !ok || len(catalogPath.Segments) == 0 || catalogPath.Segments[len(catalogPath.Segments)-1].Term != "ref" {
						return errors.New("inconsistent Git ref node identity")
					}
					ref := catalogPath.Segments[len(catalogPath.Segments)-1]
					if catalogPath.EngineID != target.EngineID || !slices.Equal(catalogPath.Segments[:len(catalogPath.Segments)-1], target.Segments) || node.Name != ref.GitRefNodeName() {
						return errors.New("inconsistent Git ref scope")
					}
					kind, node.Name = ref.Kind, ref.Name
				}
			}
			target.Segments = append(slices.Clone(input.Target.Segments), plugin.EngineCatalogSegment{Term: term, Kind: kind, Name: node.Name})
			expected, err := nodeIdentityFullName(target)
			if err != nil || expected != node.FullName {
				return errors.New("inconsistent child node identity")
			}
			result.Nodes = append(result.Nodes, authorizationfacts.NodeIdentity{TenantID: tenantID, Target: target, Exists: true})
		}
		return input.ValidatePage(tenantID, result)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return result, input.ValidatePage(tenantID, result)
}
