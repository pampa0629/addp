package scanprocessor

import (
	"strings"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	commonJSON "github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metaattr"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanresource"
)

func FileSingleInput(
	resource *commonModels.Engine,
	tenantID uint,
	parentNode *models.MetaNode,
	file metaitem.StorageFileRef,
	detected *metaitem.DetectedItem,
	itemType string,
	itemName string,
	fullName string,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	scanDepth string,
) input {
	attrs := metaattr.JSONMap(metaattr.BuildAttributes(metaitem.AttributeInput(detected)))
	if file.GitBlobID != "" {
		metaattr.SetStorage(attrs, "git_blob", file.GitBlobID)
	}
	if file.ContentType != "" {
		metaattr.SetStorage(attrs, "content_type", file.ContentType)
	}
	return input{
		Resource:             resource,
		TenantID:             tenantID,
		EngineID:             resource.ID,
		ParentNode:           parentNode,
		ItemType:             itemType,
		ItemName:             itemName,
		FullName:             fullName,
		Attributes:           attrs,
		Detected:             detected,
		ContentReader:        contentReader,
		ConnInfo:             connInfo,
		EngineCatalogPath:    file.EngineCatalogPath,
		EngineCatalogPathFor: func(string) plugin.EngineCatalogPath { return file.EngineCatalogPath },
		PhysicalPath:         file.Path,
		IndexPath:            file.Path,
		IndexRelativePath:    file.Path,
		SizeBytes:            file.Size,
		DataUpdatedAt:        fileModifiedAtPtr(file.ModifiedAt),
		ScanDepth:            scanDepth,
		IncludeAccessIndex:   true,
		StrictDeepEnrich:     true,
	}
}

func FileDetectedInput(
	resource *commonModels.Engine,
	tenantID uint,
	parentNode *models.MetaNode,
	itemPlan scanresource.FileDetectedItemPlan,
	detected *metaitem.DetectedItem,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	scanDepth string,
) input {
	return FileDetectedInputWithCatalogPath(resource, tenantID, parentNode, itemPlan, detected, contentReader, connInfo, scanDepth, plugin.FileItemPath(resource.ID, itemPlan.FullName))
}

func FileDetectedInputWithCatalogPath(
	resource *commonModels.Engine,
	tenantID uint,
	parentNode *models.MetaNode,
	itemPlan scanresource.FileDetectedItemPlan,
	detected *metaitem.DetectedItem,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	scanDepth string,
	catalogPath plugin.EngineCatalogPath,
) input {
	return FileDetectedInputWithCatalogPaths(resource, tenantID, parentNode, itemPlan, detected, contentReader, connInfo, scanDepth, catalogPath, nil)
}

// FileDetectedInputWithCatalogPaths keeps the engine-native catalog identity
// for every file referenced by a composite item. Git-backed files need the
// service/namespace/repository/ref segments when a sidecar is opened.
func FileDetectedInputWithCatalogPaths(
	resource *commonModels.Engine,
	tenantID uint,
	parentNode *models.MetaNode,
	itemPlan scanresource.FileDetectedItemPlan,
	detected *metaitem.DetectedItem,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	scanDepth string,
	catalogPath plugin.EngineCatalogPath,
	files []metaitem.StorageFileRef,
) input {
	catalogPaths := make(map[string]plugin.EngineCatalogPath, len(files)+1)
	for _, file := range files {
		if file.EngineCatalogPath.Version == plugin.EngineCatalogPathVersion && len(file.EngineCatalogPath.Segments) > 0 {
			catalogPaths[strings.Trim(file.Path, "/")] = file.EngineCatalogPath
		}
	}
	return input{
		ClaimedFullNames:  detected.ClaimPaths,
		Resource:          resource,
		TenantID:          tenantID,
		EngineID:          resource.ID,
		ParentNode:        parentNode,
		ItemType:          itemPlan.ItemType,
		ItemName:          itemPlan.ItemName,
		FullName:          itemPlan.FullName,
		Attributes:        itemPlan.Attributes,
		Detected:          detected,
		ContentReader:     contentReader,
		ConnInfo:          connInfo,
		EngineCatalogPath: catalogPath,
		EngineCatalogPathFor: func(rawPath string) plugin.EngineCatalogPath {
			normalized := strings.Trim(rawPath, "/")
			if path, ok := catalogPaths[normalized]; ok {
				return path
			}
			if normalized == strings.Trim(itemPlan.FullName, "/") {
				return catalogPath
			}
			return plugin.FileItemPath(resource.ID, rawPath)
		},
		PhysicalPath:       detectedItemContentPath(detected, itemPlan.FullName),
		IndexPath:          itemPlan.FullName,
		IndexRelativePath:  itemPlan.FullName,
		SizeBytes:          itemPlan.SizeBytes,
		ScanDepth:          scanDepth,
		IncludeAccessIndex: true,
		StrictDeepEnrich:   true,
	}
}

func ObjectSingleInput(
	resource *commonModels.Engine,
	tenantID, engineID uint,
	parentNode *models.MetaNode,
	itemPlan scanresource.ObjectSingleItemPlan,
	catalogResource scanresource.StorageResource,
	attrs models.JSONMap,
	trimmedPath string,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	scanDepth string,
) input {
	// The resolved item may also own MTL/texture refs. Catalog facts
	// still describe the primary object, not the complete item size.
	return input{
		ClaimedFullNames:     itemPlan.DataItem.ClaimPaths,
		Resource:             resource,
		TenantID:             tenantID,
		EngineID:             engineID,
		ParentNode:           parentNode,
		ItemType:             itemPlan.ItemType,
		ItemName:             itemPlan.ItemName,
		FullName:             itemPlan.FullName,
		Attributes:           attrs,
		Detected:             itemPlan.DataItem,
		ContentReader:        contentReader,
		ConnInfo:             connInfo,
		EngineCatalogPath:    catalogResource.EngineCatalogPath,
		EngineCatalogPathFor: func(string) plugin.EngineCatalogPath { return catalogResource.EngineCatalogPath },
		PhysicalPath:         catalogResource.FullPath,
		IndexRootName:        catalogResource.RootName,
		IndexPath:            catalogResource.Path,
		IndexRelativePath:    trimmedPath,
		SizeBytes:            itemPlan.DataItem.Size(),
		DataUpdatedAt:        catalogResource.LastModified,
		ScanDepth:            scanDepth,
		IncludeAccessIndex:   true,
		StrictDeepEnrich:     true,
	}
}

func ObjectCompositeInput(
	resource *commonModels.Engine,
	tenantID, engineID uint,
	parentNode *models.MetaNode,
	itemPlan scanresource.ObjectCompositeItemPlan,
	composite scanresource.ObjectCompositeItem,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	scanDepth string,
) input {
	return input{
		ClaimedFullNames:     itemPlan.DataItem.ClaimPaths,
		Resource:             resource,
		TenantID:             tenantID,
		EngineID:             engineID,
		ParentNode:           parentNode,
		ItemType:             itemPlan.ItemType,
		ItemName:             itemPlan.ItemName,
		FullName:             itemPlan.FullName,
		Attributes:           itemPlan.Attributes,
		Detected:             itemPlan.DataItem,
		ContentReader:        contentReader,
		ConnInfo:             connInfo,
		EngineCatalogPathFor: plugin.ObjectItemPathForBucketRef(engineID, composite.Bucket),
		PhysicalPath:         itemPlan.FullName,
		IndexRootName:        composite.Bucket,
		IndexPath:            itemPlan.ObjectPath,
		IndexRelativePath:    strings.Trim(itemPlan.ObjectPath, "/"),
		SizeBytes:            itemPlan.SizeBytes,
		ScanDepth:            scanDepth,
		IncludeAccessIndex:   true,
		StrictDeepEnrich:     true,
	}
}

func KnownItemInput(
	resource *commonModels.Engine,
	tenantID uint,
	parentNode *models.MetaNode,
	item models.MetaItem,
	attrs models.JSONMap,
	detected *metaitem.DetectedItem,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	catalogPathFor func(string) plugin.EngineCatalogPath,
	physicalPath string,
	indexRootName string,
	indexPath string,
	sizeBytes int64,
	scanDepth string,
) input {
	return input{
		Resource:             resource,
		TenantID:             tenantID,
		EngineID:             resource.ID,
		ParentNode:           parentNode,
		ExistingItemID:       item.ID,
		ItemType:             item.ItemType,
		ItemName:             item.Name,
		FullName:             item.FullName,
		Attributes:           attrs,
		Detected:             detected,
		ContentReader:        contentReader,
		ConnInfo:             connInfo,
		EngineCatalogPathFor: catalogPathFor,
		PhysicalPath:         physicalPath,
		IndexRootName:        indexRootName,
		IndexPath:            indexPath,
		IndexRelativePath:    strings.Trim(indexPath, "/"),
		SizeBytes:            sizeBytes,
		DataUpdatedAt:        item.DataUpdatedAt,
		ScanDepth:            scanDepth,
		IncludeAccessIndex:   true,
		StrictDeepEnrich:     true,
	}
}

func detectedItemContentPath(item *metaitem.DetectedItem, fallback string) string {
	if item == nil {
		return strings.Trim(fallback, "/")
	}
	if item.Layout == format.LayoutWhole {
		if item.ScopePath != "" {
			return strings.Trim(item.ScopePath, "/")
		}
		if item.PhysicalPath != "" {
			return strings.Trim(item.PhysicalPath, "/")
		}
		return strings.Trim(fallback, "/")
	}
	if item.PrimaryContentPath != "" {
		return strings.Trim(item.PrimaryContentPath, "/")
	}
	if item.PhysicalPath != "" {
		return strings.Trim(item.PhysicalPath, "/")
	}
	return strings.Trim(fallback, "/")
}

func splitCatalogResourcePath(value string) (dir, name string) {
	value = strings.Trim(value, "/")
	if value == "" {
		return "", ""
	}
	idx := strings.LastIndex(value, "/")
	if idx < 0 {
		return "", value
	}
	return value[:idx+1], value[idx+1:]
}

func fileModifiedAtPtr(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	return &value
}

func itemRowCountFromMetaAttributes(attrs map[string]interface{}) *int64 {
	tableInfo := datatype.TableInfoFromPayload(commonJSON.Section(attrs, "type_info.table"), "")
	if tableInfo == nil || tableInfo.RowCount == nil || *tableInfo.RowCount < 0 {
		return nil
	}
	rowCount := *tableInfo.RowCount
	return &rowCount
}
