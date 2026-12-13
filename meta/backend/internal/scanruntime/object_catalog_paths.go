package scanruntime

import (
	"context"
	"fmt"
	"strings"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metapath"
	"github.com/addp/meta/internal/scanresource"
)

type objectCatalogPathTarget struct {
	Bucket string
	Prefix string
	Object string
}

func listObjectCatalogBucketNodes(ctx context.Context, resource *commonModels.Engine, catalogProvider plugin.EngineCatalogProvider) ([]plugin.EngineCatalogEntry, error) {
	path := plugin.ObjectRootPath(resource.ID)
	if err := scanresource.CheckRefreshEnumeration(ctx, path, false); err != nil {
		return nil, err
	}
	if err := scanresource.CheckCollectionRead(ctx, resource); err != nil {
		return nil, err
	}
	nodes, err := catalogProvider.ListChildren(ctx, plugin.ConnectionInfo(resource.ConnectionInfo), path, plugin.ListOptions{})
	if err != nil {
		return nil, err
	}

	buckets := make([]plugin.EngineCatalogEntry, 0, len(nodes))
	for _, node := range nodes {
		if node.Kind == plugin.EngineCatalogKindBucket {
			buckets = append(buckets, node)
		}
	}
	return buckets, nil
}

func listObjectCatalogLeaves(
	ctx context.Context,
	resource *commonModels.Engine,
	catalogProvider plugin.EngineCatalogProvider,
	bucketName, prefix string,
	recursive bool,
) ([]plugin.EngineCatalogEntry, error) {
	if resource.CatalogOwnsObject(bucketName, prefix) {
		return nil, nil
	}
	path := plugin.ObjectDirectoryPath(resource.ID, bucketName, prefix)
	if err := scanresource.CheckRefreshEnumeration(ctx, path, recursive); err != nil {
		return nil, err
	}
	if err := scanresource.CheckCollectionRead(ctx, resource); err != nil {
		return nil, err
	}
	nodes, err := catalogProvider.ListChildren(ctx, plugin.ConnectionInfo(resource.ConnectionInfo), path, plugin.ListOptions{Recursive: recursive})
	if err != nil {
		return nil, err
	}

	objects := make([]plugin.EngineCatalogEntry, 0, len(nodes))
	for _, node := range nodes {
		if (node.Role == plugin.EngineCatalogRoleLeaf || plugin.IsLakeDirectoryMarker(node.Name)) && !resource.CatalogOwnsObject(bucketName, strings.TrimPrefix(node.Path.StringPath(), bucketName+"/")) {
			objects = append(objects, node)
		}
	}
	return objects, nil
}

func resolveObjectCatalogTarget(
	ctx context.Context,
	resource *commonModels.Engine,
	catalogProvider plugin.EngineCatalogProvider,
	rawPath string,
) (objectCatalogPathTarget, error) {
	bucketName, objectPath := metapath.SplitObjectPath(rawPath)
	target := objectCatalogPathTarget{Bucket: bucketName}
	if objectPath != "" && resource.CatalogOwnsObject(bucketName, strings.TrimSuffix(objectPath, "/")) {
		return target, fmt.Errorf("storage path belongs to a catalog warehouse")
	}
	if bucketName == "" {
		return target, nil
	}
	if objectPath == "" {
		return target, nil
	}
	if strings.HasSuffix(rawPath, "/") {
		target.Prefix = objectPath
		return target, nil
	}
	path := plugin.ObjectItemPath(resource.ID, bucketName, objectPath)
	if err := scanresource.CheckRefreshContent(ctx, path); err != nil {
		return target, err
	}
	if err := scanresource.CheckCollectionRead(ctx, resource); err != nil {
		return target, err
	}
	node, err := catalogProvider.ResolvePath(ctx, plugin.ConnectionInfo(resource.ConnectionInfo), path)
	if err == nil && node != nil && node.Role == plugin.EngineCatalogRoleLeaf {
		target.Object = objectPath
		return target, nil
	}
	target.Prefix = objectPath
	return target, nil
}

func readObjectCatalogLeaf(
	ctx context.Context,
	resource *commonModels.Engine,
	catalogProvider plugin.EngineCatalogProvider,
	bucketName, objectPath string,
) ([]plugin.EngineCatalogEntry, error) {
	path := plugin.ObjectItemPath(resource.ID, bucketName, objectPath)
	if err := scanresource.CheckRefreshContent(ctx, path); err != nil {
		return nil, err
	}
	if err := scanresource.CheckCollectionRead(ctx, resource); err != nil {
		return nil, err
	}
	node, err := catalogProvider.ResolvePath(ctx, plugin.ConnectionInfo(resource.ConnectionInfo), path)
	if err != nil {
		return nil, err
	}
	if node == nil || node.Role != plugin.EngineCatalogRoleLeaf {
		return nil, nil
	}
	return []plugin.EngineCatalogEntry{*node}, nil
}

func objectCatalogEntriesToStorageResources(
	objects []plugin.EngineCatalogEntry,
	bucket string,
) []scanresource.StorageResource {
	resources := make([]scanresource.StorageResource, 0, len(objects))
	for _, obj := range objects {
		if scanresource.IgnoreSystemEngineCatalogEntry(obj) {
			continue
		}
		resources = append(resources, scanresource.ObjectStorageResourceFromNode(bucket, obj))
	}
	return resources
}
