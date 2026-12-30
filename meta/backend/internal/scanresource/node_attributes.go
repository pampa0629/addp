package scanresource

import (
	"github.com/addp/common/engine/plugin"
	"github.com/addp/meta/internal/models"
)

func ObjectBucketNodeAttributes(bucket string) models.JSONMap {
	return models.JSONMap{
		"schema_version": 1,
		"storage": map[string]interface{}{
			"bucket": bucket,
		},
	}
}

func ObjectPrefixNodeAttributes(bucket, prefix string) models.JSONMap {
	return models.JSONMap{
		"schema_version": 1,
		"storage": map[string]interface{}{
			"bucket": bucket,
			"path":   prefix,
		},
	}
}

func FileDirectoryNodeAttributes(path string) models.JSONMap {
	return models.JSONMap{
		"schema_version": 1,
		"storage": map[string]interface{}{
			"path": path,
		},
	}
}

// FileDirectoryNodeAttributesWithCatalogPath keeps the display path used by
// existing Meta queries while persisting the provider-specific path needed to
// reopen a Git ref without guessing whether it is a branch, tag, or commit.
func FileDirectoryNodeAttributesWithCatalogPath(path string, catalogPath plugin.EngineCatalogPath) models.JSONMap {
	attrs := FileDirectoryNodeAttributes(path)
	if catalogPath.Version == plugin.EngineCatalogPathVersion && catalogPath.EngineID != 0 && len(catalogPath.Segments) > 0 {
		attrs["storage"].(map[string]interface{})["catalog_path"] = catalogPath
	}
	return attrs
}
