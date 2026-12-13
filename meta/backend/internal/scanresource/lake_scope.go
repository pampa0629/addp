package scanresource

import (
	"context"
	"path"
	"strings"

	"github.com/addp/common/engine/plugin"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	metai18n "github.com/addp/meta/i18n"
)

// Empty means the engine root (or bucket root), not an unknown directory.
func ParentDirectory(dir string) string {
	if i := strings.LastIndexByte(dir, '/'); i >= 0 {
		return dir[:i]
	}
	return ""
}

func ParquetPath(name string) bool { return strings.EqualFold(path.Ext(name), ".parquet") }

// A partial inventory has no proof about its ancestors. Check only the two
// reserved names, never ListChildren(parent) or the contents of a marker.
func VerifyLakeAncestors(ctx context.Context, resource *commonModels.Engine, provider any, bucket, directory string) error {
	probe, ok := provider.(plugin.DirectoryMarkerProvider)
	if !ok {
		return commoni18n.NewMessageError(metai18n.MsgLakeUnknown)
	}
	for dir := strings.Trim(directory, "/"); ; dir = ParentDirectory(dir) {
		for _, name := range []string{plugin.DeltaLogDirectory, plugin.HudiMetadataDirectory} {
			if err := CheckCollectionRead(ctx, resource); err != nil {
				return err
			}
			key := strings.TrimPrefix(dir+"/"+name, "/")
			marker := plugin.FileDirectoryPath(resource.ID, key)
			if bucket != "" {
				if resource.CatalogOwnsObject(bucket, key) {
					return commoni18n.NewMessageError(metai18n.MsgLakeUnknown)
				}
				marker = plugin.ObjectDirectoryPath(resource.ID, bucket, key)
			}
			exists, err := probe.HasDirectoryMarker(ctx, plugin.ConnectionInfo(resource.ConnectionInfo), marker)
			if err != nil {
				return commoni18n.NewMessageError(metai18n.MsgLakeUnknown)
			}
			if exists {
				return commoni18n.NewMessageError(metai18n.MsgLakeExcluded)
			}
		}
		if dir == "" {
			return nil
		}
	}
}

func VerifyParquetLeaf(ctx context.Context, resource *commonModels.Engine, provider any, bucket, key string) error {
	if !ParquetPath(key) {
		return nil
	}
	target := plugin.FileItemPath(resource.ID, key)
	if bucket != "" {
		target = plugin.ObjectItemPath(resource.ID, bucket, key)
	}
	if err := CheckRefreshContent(ctx, target); err != nil {
		return err
	}
	return VerifyLakeAncestors(ctx, resource, provider, bucket, ParentDirectory(key))
}
