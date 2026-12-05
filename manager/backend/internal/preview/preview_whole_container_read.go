package preview

import (
	"context"
	"strings"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/models"
)

type parquetDatasetAccess struct {
	root  plugin.EngineCatalogPath
	check func(context.Context, plugin.EngineCatalogPath) error
}

func (req *PreviewResolverRequest) IsMinIOParquetDataset() bool {
	if req.Engine.EngineType != "minio" || req.ItemType != "object" {
		return false
	}
	attrs := req.MetadataAttributes()
	return itemLayoutFromMetaAttributes(attrs) == "whole" && itemDataTypeFromMetaAttributes(attrs) == "table" &&
		formatNameFromMetaAttributes(attrs) == "parquet"
}

// Bind the current user's check to the same Meta item and typed scope that
// will be passed to the Parquet reader. A child or ref is a different request.
func (req *PreviewResolverRequest) BindParquetDatasetRead(check func(context.Context, plugin.EngineCatalogPath) error) error {
	if req.MetaItem == nil || req.Locator == nil || req.Locator.ItemID == nil || *req.Locator.ItemID != req.MetaItem.ID ||
		req.Locator.EngineID != req.Engine.ID || req.ScopePath != req.ItemFullName ||
		strings.Join(req.Locator.Path, "/") != req.ItemFullName || req.ItemFingerprint != models.GenerateItemFingerprint(req.Engine.ID, req.ItemFullName) ||
		req.ChildName != "" || req.RefPath != "" || req.NestedChildPath != "" || req.GridSlice != nil ||
		req.TrajectorySelection != nil || check == nil {
		return ErrEngineAccessDenied
	}
	bucket, prefix, _ := strings.Cut(req.ItemFullName, "/")
	root := plugin.ObjectDirectoryPath(req.Engine.ID, bucket, prefix)
	if !authorizationfacts.ValidParquetScopeRoot(root) || root.StringPath() != req.ItemFullName {
		return ErrEngineAccessDenied
	}
	req.parquetDataset = &parquetDatasetAccess{root: root, check: check}
	return nil
}

func (req *PreviewResolverRequest) CheckParquetDatasetRead(ctx context.Context) error {
	if req.parquetDataset == nil {
		return ErrEngineAccessDenied
	}
	return req.parquetDataset.check(ctx, req.parquetDataset.root)
}

// A parent index is committed Meta data. Every FileGDB content request must
// instead carry a current-user check before source resolution or runtime I/O.
func checkWholeContainerRead(ctx context.Context, req *PreviewResolverRequest, source *PreviewRequest) error {
	if string(formatTypeFromMetaAttributes(source.Attributes)) != "filegdb" {
		return nil
	}
	if itemLayoutFromMetaAttributes(source.Attributes) != "whole" || itemDataTypeFromMetaAttributes(source.Attributes) != "container" {
		return ErrEngineAccessDenied
	}
	if source.ChildName == "" && source.RefPath == "" && source.NestedChildPath == "" {
		return nil
	}
	if req.Engine.EngineType != "nfs" ||
		source.ChildName == "" || source.RefPath != "" || source.NestedChildPath != "" || req.CheckWholeContainerRead == nil {
		return ErrEngineAccessDenied
	}
	root := plugin.FileDirectoryPath(req.Engine.ID, source.ScopePath)
	if req.Locator == nil || req.Locator.EngineID != req.Engine.ID || strings.Join(req.Locator.Path, "/") != source.ScopePath || !authorizationfacts.ValidWholeScopeRoot(root) || root.StringPath() != source.ScopePath || req.ItemFullName != source.ScopePath ||
		req.ItemFingerprint != models.GenerateItemFingerprint(req.Engine.ID, source.ScopePath) {
		return ErrEngineAccessDenied
	}
	return req.CheckWholeContainerRead(ctx, root)
}
