package scanruntime

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/addp/common/dataitem"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metaenrich"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
)

// Reject a partial inventory inside a previously identified Parquet table.
// A request to scan one partition or member cannot refresh the owning table.
func checkParquetScanScope(repo *metaRepo.ScanRepository, tenantID, engineID uint, bucket, directory string, leaf bool) error {
	directory = strings.Trim(directory, "/")
	root, keys := dataitem.ParquetPartitionRoot(directory)
	if root == "" || (!leaf && len(keys) == 0) {
		return nil
	}
	fullName := root
	if bucket != "" {
		fullName = bucket + "/" + root
	}
	whole, err := repo.IsWholeParquet(tenantID, engineID, fullName)
	if err != nil {
		return err
	}
	if whole {
		return fmt.Errorf("partial scan inside a Parquet table requires scanning the table root")
	}
	return nil
}

// A leaf inventory cannot establish the removal of previously observed
// companions. Only a complete scan can replace that multi-file identity.
func checkLeafComposition(repo *metaRepo.ScanRepository, tenantID, engineID uint, fullName string) error {
	item, exists, err := repo.FindItemByFullName(tenantID, engineID, fullName)
	if err != nil || !exists {
		return err
	}
	descriptor := scanflow.KnownItemDescriptorFromAttributes(item.Attributes)
	if descriptor.Layout == format.LayoutMulti && len(descriptor.Refs) > 1 {
		return fmt.Errorf("partial scan of a multi-file item requires scanning the parent directory or submitting complete refs")
	}
	return nil
}

// ScanLeaf consumes resolved catalog facts through the full-scan processor,
// without enumerating a parent or finalizing its range scan state.
func (s *ObjectStorageCatalogRuntime) ScanLeaf(ctx context.Context, resource *commonModels.Engine, tenantID uint, entry plugin.EngineCatalogEntry, scanDepth string, force bool) (scanflow.DispatchResult, error) {
	if entry.Role != plugin.EngineCatalogRoleLeaf || entry.Path.EngineID != resource.ID {
		return scanflow.DispatchResult{}, fmt.Errorf("invalid exact object scan entry")
	}
	ref, err := plugin.RequireObjectLeafPath(entry.Path)
	if err != nil {
		return scanflow.DispatchResult{}, err
	}
	bucket, key, err := plugin.SplitObjectRefPath(ref)
	if err != nil {
		return scanflow.DispatchResult{}, err
	}
	if resource.CatalogOwnsObject(bucket, key) {
		return scanflow.DispatchResult{}, fmt.Errorf("storage path belongs to a catalog warehouse")
	}
	if err := checkParquetScanScope(s.repo, tenantID, resource.ID, bucket, scanresource.ParentObjectPath(key), true); err != nil {
		return scanflow.DispatchResult{}, err
	}
	enginePlugin, err := plugin.Get(resource.EngineType)
	if err != nil {
		return scanflow.DispatchResult{}, err
	}
	if err := scanresource.VerifyParquetLeaf(ctx, resource, enginePlugin, bucket, key); err != nil {
		return scanflow.DispatchResult{}, err
	}
	metaenrich.RegisterItemResolvers()
	resources := objectCatalogEntriesToStorageResources([]plugin.EngineCatalogEntry{entry}, bucket)
	if len(resources) == 0 {
		return scanflow.DispatchResult{}, nil
	}
	root, err := metaRepo.EnsureEngineCatalogRootNode(s.repo, tenantID, resource, enginePlugin)
	if err != nil {
		return scanflow.DispatchResult{}, err
	}
	parent, err := s.repo.UpsertNode(tenantID, resource.ID, root, plugin.EngineCatalogTermBucket, bucket, &bucket, scanresource.ObjectBucketNodeAttributes(bucket))
	if err != nil {
		return scanflow.DispatchResult{}, err
	}
	count, extraction, err := s.persistObjectResources(ctx, resource, tenantID, resource.ID, parent, resources, nil, false, scanflow.ScanDepthOrDefault(scanDepth, "deep"), force, scanresource.ParentObjectPath(resources[0].Path), nil, scanflow.EngineCatalogLeafTermForPlugin(enginePlugin, plugin.EngineCatalogTermObject))
	return scanflow.DispatchResult{Items: count, Extraction: extraction}, err
}

func (s *FilesystemCatalogRuntime) ScanLeaf(ctx context.Context, resource *commonModels.Engine, tenantID uint, entry plugin.EngineCatalogEntry, scanDepth string, force bool) (scanflow.DispatchResult, error) {
	if entry.Role != plugin.EngineCatalogRoleLeaf || entry.Path.EngineID != resource.ID {
		return scanflow.DispatchResult{}, fmt.Errorf("invalid exact file scan entry")
	}
	if resource.EngineType == "git" {
		if !authorizationfacts.IsGitFileTarget(entry.Path) {
			return scanflow.DispatchResult{}, fmt.Errorf("invalid Git file scan entry")
		}
	} else if _, err := plugin.RequireFileLeafPath(entry.Path); err != nil {
		return scanflow.DispatchResult{}, err
	}
	file, ok := scanresource.StorageFileRefFromEntry(entry)
	if !ok {
		return scanflow.DispatchResult{}, nil
	}
	if err := checkParquetScanScope(s.repo, tenantID, resource.ID, "", path.Dir(file.Path), true); err != nil {
		return scanflow.DispatchResult{}, err
	}
	enginePlugin, err := plugin.Get(resource.EngineType)
	if err != nil {
		return scanflow.DispatchResult{}, err
	}
	if err := checkLeafComposition(s.repo, tenantID, resource.ID, file.Path); err != nil {
		return scanflow.DispatchResult{}, err
	}
	if err := scanresource.VerifyParquetLeaf(ctx, resource, enginePlugin, "", file.Path); err != nil {
		return scanflow.DispatchResult{}, err
	}
	contentReader, ok := enginePlugin.(plugin.ContentReadableProvider)
	if !ok {
		return scanflow.DispatchResult{}, fmt.Errorf("engine %s does not implement ContentReadableProvider", resource.EngineType)
	}
	metaenrich.RegisterItemResolvers()
	parentCatalog := parentCatalogPath(file.EngineCatalogPath)
	if parentCatalog.Version == "" {
		parentCatalog = plugin.FileDirectoryPath(resource.ID, path.Dir(file.Path))
	}
	_, parent, err := s.ensureFilesystemScanRootWithCatalogPath(tenantID, resource, enginePlugin, path.Dir(file.Path), parentCatalog)
	if err != nil {
		return scanflow.DispatchResult{}, err
	}
	scanDepth = scanflow.ScanDepthOrDefault(scanDepth, "deep")
	scanned := s.scanSingleFileItem(fileSingleItemScanInput{
		ctx: ctx, contentReader: scanresource.BoundRefreshReader(ctx, resource, contentReader), connInfo: plugin.ConnectionInfo(resource.ConnectionInfo), resource: resource, tenantID: tenantID,
		parentNode: parent, file: file, itemTerm: scanflow.EngineCatalogLeafTermForPlugin(enginePlugin, plugin.EngineCatalogTermFile), scanDepth: scanDepth, force: force, isDeepScan: strings.EqualFold(scanDepth, "deep"),
	})
	result := scanflow.DispatchResult{Extraction: scanned.extraction}
	if scanned.persisted {
		result.Items = 1
	}
	return result, scanned.err
}
