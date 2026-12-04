package engineaccess

import (
	"context"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
)

type ParquetContentChecker interface {
	CheckManagerParquetRead(context.Context, uint, string, plugin.EngineCatalogPath, int64) error
}

func IsMinIOSingleParquet(engineType, itemType, layout, formatName string) bool {
	return engineType == "minio" && itemType == plugin.EngineCatalogTermObject &&
		layout == "single" && formatName == string(format.FormatParquet)
}
