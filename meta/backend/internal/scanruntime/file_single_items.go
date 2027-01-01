package scanruntime

import (
	"context"
	"errors"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	commonJSON "github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/metapath"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanprocessor"
)

type fileSingleItemScanInput struct {
	ctx           context.Context
	contentReader plugin.ContentReadableProvider
	connInfo      plugin.ConnectionInfo
	resource      *commonModels.Engine
	tenantID      uint
	parentNode    *models.MetaNode
	file          metaitem.StorageFileRef
	itemTerm      string
	scanDepth     string
	force         bool
	isDeepScan    bool
}

// fileSingleItemScanResult carries the side effects of one file scan back to
// the directory coordinator. Keeping aggregation in the coordinator preserves
// stable progress, failure order, and reconciliation behavior while the actual
// remote I/O and persistence run in bounded workers.
type fileSingleItemScanResult struct {
	file       metaitem.StorageFileRef
	fullName   string
	persisted  bool
	extraction scanflow.ExtractionCounts
	err        error
}

func (s *FilesystemCatalogRuntime) scanSingleFileItem(input fileSingleItemScanInput) (string, bool, scanflow.ExtractionCounts, error) {
	itemName := input.file.Name
	fullName := metapath.JoinFSPath(input.parentNode.FullName, itemName)

	existingItem, itemExists, findErr := s.repo.FindItemByFullName(input.tenantID, input.resource.ID, fullName)
	if findErr != nil {
		s.log.Warn("查询文件对象失败", "path", input.file.Path, "error", findErr)
	}
	if itemExists && !input.force && input.resource.EngineType == "git" {
		path, ok := resourcetree.CatalogPathFromAttributes(existingItem.Attributes)
		if ok && existingItem.NodeID == input.parentNode.ID && catalogPathKey(*path) == catalogPathKey(input.file.EngineCatalogPath) &&
			input.file.GitBlobID != "" && commonJSON.String(existingItem.Attributes, "storage", "git_blob") == input.file.GitBlobID &&
			(!input.isDeepScan || existingItem.ScannedDepth == models.ScannedDepthDeep) {
			return fullName, true, scanflow.ExtractionCounts{}, nil
		}
	} else if itemExists && !input.force && !fileItemNeedsScan(existingItem, input.file, input.isDeepScan) {
		if s.indexer != nil {
			s.indexer.IndexTechnicalMetadata(input.ctx, input.resource, input.tenantID, input.parentNode, existingItem)
		}
		return fullName, true, scanflow.ExtractionCounts{}, findErr
	}

	// Keep authorization wrappers intact. Only a plain pinned Git reader can
	// share bytes across the different consumers of this one file.
	if reader, ok := input.contentReader.(gitSnapshotReader); ok && input.isDeepScan {
		input.contentReader = &gitFileReader{gitSnapshotReader: reader, key: catalogPathKey(input.file.EngineCatalogPath)}
	}

	detected := metaitem.ResolveSingleResourceItem(input.ctx, metaitem.DirectoryResolveInput{
		EngineID:        input.resource.ID,
		ConnInfo:        input.connInfo,
		StructureReader: modelStructureReader(input.resource, input.contentReader, input.scanDepth),
	}, input.file)
	result, err := scanprocessor.New(s.repo, s.indexer, s.log).WithContainerInspector(s.containerInspector).Process(input.ctx, scanprocessor.FileSingleInput(
		input.resource,
		input.tenantID,
		input.parentNode,
		input.file,
		detected,
		input.itemTerm,
		itemName,
		fullName,
		input.contentReader,
		input.connInfo,
		input.scanDepth,
	))
	if err != nil {
		s.log.Warn("保存 single 文件对象失败", "path", input.file.Path, "error", err)
		return fullName, false, result.Extraction, errors.Join(findErr, err)
	}

	if detected.DataType == datatype.Table && result.Item != nil {
		tableInfo := tableInfoFromMetaAttributes(result.Item.Attributes)
		if tableInfo != nil && len(tableInfo.Fields) > 0 {
			s.log.Info("识别到 single 文件表", "path", input.file.Path, "name", itemName, "format", detected.Format, "field_count", len(tableInfo.Fields))
		}
	}
	return fullName, true, result.Extraction, findErr
}

func fileItemNeedsScan(existing *models.MetaItem, file metaitem.StorageFileRef, isDeepScan bool) bool {
	if existing == nil {
		return true
	}
	if isDeepScan && existing.ScannedDepth != models.ScannedDepthDeep {
		return true
	}
	if existing.SizeBytes != nil && *existing.SizeBytes != file.Size {
		return true
	}
	if !file.ModifiedAt.IsZero() && existing.DataUpdatedAt != nil && file.ModifiedAt.After(*existing.DataUpdatedAt) {
		return true
	}
	if existing.DataUpdatedAt == nil && !file.ModifiedAt.IsZero() {
		return true
	}
	return false
}
