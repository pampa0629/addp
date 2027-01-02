package service

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	commonjson "github.com/addp/common/jsonmap"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

// Single-item internal consumers use the same committed batch projection.
func (s *MetadataQueryService) GetDataItemAuthorizationFacts(ctx context.Context, tenantID uint, fingerprint string) (*authorizationfacts.AuthorizationFacts, error) {
	batch, err := s.QueryDataItemAuthorizationFacts(ctx, tenantID, authorizationfacts.AuthorizationFactsQuery{Fingerprints: []string{fingerprint}})
	if err != nil {
		return nil, err
	}
	if batch.Data[0].Facts == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return batch.Data[0].Facts, nil
}

func projectDataItemAuthorizationFacts(item models.MetaItem, observedAt time.Time, lookup metadataNodeLookup, resolvedEngineType ...string) (*authorizationfacts.AuthorizationFacts, error) {
	facts := &authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1,
		ItemFingerprint: item.Fingerprint, EngineID: item.EngineID, ItemType: item.ItemType, FullName: item.FullName,
		AfterDeleteOperationID: item.IndexDeleteOperationID,
		ObservedAt:             observedAt, BasisState: authorizationfacts.AuthorizationBasisIncomplete}
	err := func() error {
		if handled, err := projectGitFileAuthorizationFacts(lookup, item, facts); handled || err != nil {
			return err
		}
		layout := commonjson.String(item.Attributes, "item", "layout")
		if item.ItemType == plugin.EngineCatalogTermFile || item.ItemType == plugin.EngineCatalogTermObject {
			externalTable := layout == "single" && commonjson.String(item.Attributes, "item", "data_type") == string(datatype.Table) &&
				commonjson.String(item.Attributes, "item.format_plugin", "id") != "" &&
				commonjson.String(item.Attributes, "item.format_plugin", "version") != ""
			if item.ItemType == plugin.EngineCatalogTermObject && (externalTable || singleNativeObjectFormat(item.Attributes)) {
				if err := projectSingleObjectAuthorizationFacts(lookup, item, facts); err != nil {
					return err
				}
				if facts.BasisState != authorizationfacts.AuthorizationBasisComplete {
					return projectMetadataAuthorizationFacts(lookup, item, facts)
				}
				return nil
			}
			engineType := commonjson.String(item.Attributes, "storage", "engine_type")
			if engineType == "" && len(resolvedEngineType) > 0 {
				engineType = resolvedEngineType[0]
			}
			identity := authorizationfacts.FileCompositionBoundary{Format: commonjson.String(item.Attributes, "item", "format")}
			if externalTable {
				identity.ExternalPlugin = &authorizationfacts.ExternalTablePlugin{
					ID:      commonjson.String(item.Attributes, "item.format_plugin", "id"),
					Version: commonjson.String(item.Attributes, "item.format_plugin", "version"),
				}
			}
			tableFile := identity.SingleTableFile()
			if (engineType == "hdfs" || (engineType == "ftp" && tableFile) || (engineType == "nfs" && externalTable)) && item.ItemType == plugin.EngineCatalogTermFile {
				content := *facts
				if err := projectMetadataAuthorizationFacts(lookup, item, facts); err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete {
					return err
				}
				if !tableFile {
					return nil
				}
				if err := projectFileAuthorizationFacts(lookup, item, &content, engineType); err != nil {
					return err
				}
				if content.BasisState == authorizationfacts.AuthorizationBasisComplete {
					binding, err := content.ApprovedBinding()
					if err != nil {
						return err
					}
					facts.SingleFileRead = &binding
				}
				return facts.Validate()
			}
			if err := projectFileAuthorizationFacts(lookup, item, facts, engineType); err != nil {
				return err
			}
			if facts.BasisState != authorizationfacts.AuthorizationBasisComplete {
				return projectMetadataAuthorizationFacts(lookup, item, facts)
			}
			return nil
		}
		tableKind := commonjson.String(item.Attributes, "type_info.table", "kind")
		dataset := commonjson.String(item.Attributes, "type_info.table.native", "scope_format") == datatype.NativeDatasetScope
		if dataset && (layout != "whole" || item.ItemType != "table" || tableKind != "table" || commonjson.String(item.Attributes, "item", "data_type") != "table") {
			facts.BasisState = authorizationfacts.AuthorizationBasisNeedsRefresh
			return facts.Validate()
		}
		if (item.ItemType == "table" && tableKind != "" && tableKind != "table") || (item.ItemType != "table" && item.ItemType != "collection") || (!dataset && layout != "" && layout != "single") {
			facts.BasisState = authorizationfacts.AuthorizationBasisUnsupported
			return projectMetadataAuthorizationFacts(lookup, item, facts)
		}
		if layout == "" || item.Name == "" {
			return projectMetadataAuthorizationFacts(lookup, item, facts)
		}
		if item.ItemType == "table" && commonjson.String(item.Attributes, "item", "format") == "iceberg" {
			target, err := metadataItemTarget(lookup, item)
			if err != nil && !errors.Is(err, errMetadataItemIdentity) {
				return err
			}
			id := commonjson.String(item.Attributes, "type_info.table.native", "table_uuid")
			if err == nil && authorizationfacts.IsIcebergTarget(target) {
				facts.TableUUID = id
				facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "single", NativeTarget: target}
				if hash, err := facts.ComputeBoundaryHash(); err == nil {
					facts.BoundaryHash, facts.BasisState = &hash, authorizationfacts.AuthorizationBasisComplete
					if info := datatype.TableInfoFromPayload(commonjson.Section(item.Attributes, "type_info.table"), item.Name); info != nil {
						if fields, ok := datatype.FreezeIcebergFields(id, info.Fields); ok {
							facts.IcebergFieldDigest = datatype.IcebergFieldDigest(id, fields)
						}
					}
					return facts.Validate()
				}
			}
			facts.TableUUID, facts.Boundary, facts.BasisState = "", nil, authorizationfacts.AuthorizationBasisNeedsRefresh
			return facts.Validate()
		}
		parent, err := lookup(item.TenantID, item.EngineID, item.NodeID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return projectMetadataAuthorizationFacts(lookup, item, facts)
		}
		if err != nil {
			return err
		}
		if (parent.NodeType != plugin.EngineCatalogTermSchema && parent.NodeType != plugin.EngineCatalogTermDatabase) ||
			(item.ItemType == "collection" && parent.NodeType != plugin.EngineCatalogTermDatabase) {
			facts.BasisState = authorizationfacts.AuthorizationBasisUnsupported
			return projectMetadataAuthorizationFacts(lookup, item, facts)
		}
		if parent.Name == "" || parent.ParentNodeID == nil {
			return projectMetadataAuthorizationFacts(lookup, item, facts)
		}
		root, err := lookup(item.TenantID, item.EngineID, *parent.ParentNodeID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return projectMetadataAuthorizationFacts(lookup, item, facts)
		}
		if err != nil {
			return err
		}
		if root.NodeType != plugin.EngineCatalogTermServer || root.ParentNodeID != nil || root.FullName != "" ||
			parent.FullName != parent.Name || item.FullName != parent.Name+"."+item.Name ||
			(item.ItemType == "table" && commonjson.String(item.Attributes, "storage", "schema_name") != parent.Name) {
			facts.BasisState = authorizationfacts.AuthorizationBasisNeedsRefresh
			return projectMetadataAuthorizationFacts(lookup, item, facts)
		}
		target := plugin.TabularItemPath(item.EngineID, parent.NodeType, parent.Name, item.Name)
		if item.ItemType == "collection" {
			target = plugin.EngineCatalogBranchLeafPath(plugin.DynamicSchemaCatalogModel(), item.EngineID, parent.NodeType, parent.Name, plugin.EngineCatalogTermCollection, plugin.EngineCatalogKindCollection, item.Name)
		}
		if dataset {
			if parent.NodeType != plugin.EngineCatalogTermSchema {
				facts.BasisState = authorizationfacts.AuthorizationBasisNeedsRefresh
				return facts.Validate()
			}
			facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "whole", Scope: &authorizationfacts.ScopeBoundary{Format: datatype.NativeDatasetScope, RuleVersion: 1, Root: target}}
		} else if item.ItemType == "table" && parent.NodeType == plugin.EngineCatalogTermSchema {
			binding, err := authorizationfacts.NativeTableBindingFromMeta(commonmodels.MetaItem{ID: item.ID, NodeID: item.NodeID, TenantID: item.TenantID, EngineID: item.EngineID, Name: item.Name, FullName: item.FullName, ItemType: item.ItemType, Fingerprint: item.Fingerprint, Attributes: item.Attributes}, target)
			if err != nil {
				facts.BasisState = authorizationfacts.AuthorizationBasisNeedsRefresh
				return projectMetadataAuthorizationFacts(lookup, item, facts)
			}
			facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "single", NativeTarget: binding.NativeTarget}
		} else {
			facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "single", NativeTarget: target}
		}
		hash, err := facts.ComputeBoundaryHash()
		if err != nil {
			return err
		}
		facts.BoundaryHash, facts.BasisState = &hash, authorizationfacts.AuthorizationBasisComplete
		return facts.Validate()
	}()
	if err != nil {
		return nil, err
	}
	// An offline reader must not infer item identity from a reusable path.
	_, stored := commonjson.Section(item.Attributes, "storage")["catalog_path"]
	_, topLevel := item.Attributes["catalog_path"]
	if stored || topLevel {
		path, ok := resourcetree.CatalogPathFromAttributes(item.Attributes)
		if !ok || (resourcetree.CatalogPathHasProviderSpecificSegments(*path) && !authorizationfacts.IsGitFileTarget(*path)) || facts.Boundary == nil || !reflect.DeepEqual(*path, facts.Boundary.NativeTarget) {
			return facts, nil
		}
	}
	if item.ID > 0 && facts.BasisState == authorizationfacts.AuthorizationBasisComplete && facts.Boundary != nil && facts.Boundary.NativeTarget.EngineID == item.EngineID &&
		(item.ItemType == "file" || item.ItemType == "object") && commonjson.String(item.Attributes, "item", "layout") == "single" && commonjson.String(item.Attributes, "item", "data_type") == "document" {
		switch format := commonjson.String(item.Attributes, "item", "format"); format {
		case "pdf", "text", "markdown":
			facts.Document = &authorizationfacts.DocumentIdentity{ItemID: int64(item.ID), Format: format}
			if err := facts.Validate(); err != nil {
				return nil, err
			}
		}
	}
	return facts, nil
}
