package scanruntime

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataitem"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	metai18n "github.com/addp/meta/i18n"
	metaErrors "github.com/addp/meta/internal/errors"
	"github.com/addp/meta/internal/metaattr"
	"github.com/addp/meta/internal/metaenrich"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/metapath"
	"github.com/addp/meta/internal/metatext"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanprocessor"
	"github.com/addp/meta/internal/scanresource"
)

type ItemRefreshRuntime struct {
	repo               *metaRepo.ScanRepository
	indexer            scanprocessor.AssetIndexer
	log                *slog.Logger
	containerInspector metaenrich.ContainerInspector
}

func (r *ItemRefreshRuntime) ReadDocumentSecuritySampleByIDWithPlugin(
	ctx context.Context,
	p plugin.EnginePlugin,
	resource *commonModels.Engine,
	tenantID uint,
	itemID uint,
) (*dataprotection.DataItemSecuritySample, error) {
	if resource == nil || itemID == 0 {
		return nil, fmt.Errorf("document security sample target is required")
	}
	item, err := r.repo.GetItemByID(tenantID, itemID)
	if err != nil {
		return nil, fmt.Errorf("document security sample target not found: %w", err)
	}
	if item.EngineID != resource.ID {
		return nil, fmt.Errorf("document security sample engine mismatch")
	}
	if p == nil {
		p, err = plugin.Get(resource.EngineType)
		if err != nil {
			return nil, fmt.Errorf("unsupported engine type: %s", resource.EngineType)
		}
	}
	contentReader, ok := p.(plugin.ContentReadableProvider)
	if !ok {
		return nil, fmt.Errorf("engine %s does not implement ContentReadableProvider", resource.EngineType)
	}
	descriptor := scanflow.KnownItemDescriptorFromAttributes(item.Attributes)
	if descriptor.DataType != datatype.Document {
		return nil, fmt.Errorf("DataItem is not a document")
	}
	if err := scanflow.ValidateKnownItemRefreshDescriptor(descriptor, item); err != nil {
		return nil, err
	}
	formatType := format.NormalizeFormat(descriptor.Format)
	textReader, err := format.GetDocumentTextReader(formatType)
	if err != nil {
		return nil, fmt.Errorf("document text reader is unavailable: %w", err)
	}
	physicalPath := scanflow.KnownItemPhysicalPath(descriptor, item)
	catalogPathFor := scanflow.KnownItemCatalogPathResolverWithAttributes(resource.ID, p, descriptor, item.Attributes)
	content, err := contentReader.OpenContent(ctx, plugin.ConnectionInfo(resource.ConnectionInfo), catalogPathFor(physicalPath), plugin.ReadOptions{})
	if err != nil {
		return nil, fmt.Errorf("open document security sample: %w", err)
	}
	defer content.Close()
	text, truncated, err := textReader.ReadDocumentText(ctx, content, int64(metatext.DocumentContentRuneLimit), nil)
	if err != nil {
		return nil, fmt.Errorf("read document security sample: %w", err)
	}
	hash, err := dataprotection.DocumentTextSnapshotHash(text, truncated)
	if err != nil {
		return nil, err
	}
	observedAt := time.Now().UTC()
	sample := &dataprotection.DataItemSecuritySample{
		SchemaVersion:   dataprotection.DataItemSecuritySampleSchemaV1,
		ItemFingerprint: item.Fingerprint, ItemType: item.ItemType,
		Text: text, Truncated: truncated, SourceSnapshotHash: hash, ObservedAt: observedAt,
	}
	if err := sample.Validate(); err != nil {
		return nil, err
	}
	return sample, nil
}

func NewItemRefreshRuntime(repo *metaRepo.ScanRepository, indexer scanprocessor.AssetIndexer, log *slog.Logger) *ItemRefreshRuntime {
	return &ItemRefreshRuntime{
		repo:    repo,
		indexer: indexer,
		log:     log,
	}
}

func (r *ItemRefreshRuntime) RefreshKnownItemByID(
	ctx context.Context,
	resource *commonModels.Engine,
	tenantID uint,
	itemID uint,
) (scanprocessor.Result, error) {
	return r.RefreshKnownItemByIDWithPlugin(ctx, nil, resource, tenantID, itemID, "", nil, scanflow.ScanDepthDeep)
}

func (r *ItemRefreshRuntime) RefreshKnownItemByIDWithPlugin(
	ctx context.Context,
	p plugin.EnginePlugin,
	resource *commonModels.Engine,
	tenantID uint,
	itemID uint,
	encoding string,
	hasHeader *bool,
	scanDepth string,
) (scanprocessor.Result, error) {
	if resource == nil || itemID == 0 {
		return scanprocessor.Result{}, fmt.Errorf("item refresh resource and item_id are required")
	}
	item, err := r.repo.GetItemByID(tenantID, itemID)
	if err != nil {
		return scanprocessor.Result{}, fmt.Errorf("item target not found: %w", err)
	}
	if item.EngineID != resource.ID {
		return scanprocessor.Result{}, fmt.Errorf("item engine_id does not match request engine_id")
	}
	parentNode, err := r.repo.GetNodeByIDForTenant(tenantID, item.NodeID)
	if err != nil {
		return scanprocessor.Result{}, fmt.Errorf("item parent node not found: %w", err)
	}
	return r.RefreshKnownItemWithPlugin(ctx, p, resource, tenantID, *item, *parentNode, encoding, hasHeader, scanDepth)
}

func (r *ItemRefreshRuntime) RefreshKnownItem(
	ctx context.Context,
	resource *commonModels.Engine,
	tenantID uint,
	item models.MetaItem,
	parentNode models.MetaNode,
) (scanprocessor.Result, error) {
	return r.RefreshKnownItemWithPlugin(ctx, nil, resource, tenantID, item, parentNode, "", nil, scanflow.ScanDepthDeep)
}

func (r *ItemRefreshRuntime) RefreshKnownItemWithPlugin(
	ctx context.Context,
	p plugin.EnginePlugin,
	resource *commonModels.Engine,
	tenantID uint,
	item models.MetaItem,
	parentNode models.MetaNode,
	encoding string,
	hasHeader *bool,
	scanDepth string,
) (scanprocessor.Result, error) {
	if resource == nil || tenantID == 0 || item.TenantID != tenantID || item.EngineID != resource.ID ||
		parentNode.ID != item.NodeID || parentNode.TenantID != tenantID || parentNode.EngineID != resource.ID {
		return scanprocessor.Result{}, fmt.Errorf("item refresh identity does not match its engine and parent")
	}
	if err := scanresource.CheckCollectionRead(ctx, resource); err != nil {
		return scanprocessor.Result{}, err
	}
	if scanDepth != scanflow.ScanDepthBasic && scanDepth != scanflow.ScanDepthDeep {
		return scanprocessor.Result{}, fmt.Errorf("item refresh scan depth is invalid")
	}
	if encoding != "" || hasHeader != nil {
		descriptor := scanflow.KnownItemDescriptorFromAttributes(item.Attributes)
		if descriptor.Layout != format.LayoutSingle || descriptor.DataType != datatype.Table || (descriptor.Format != "csv" && descriptor.Format != "tsv") {
			return scanprocessor.Result{}, metaErrors.ErrInvalidDelimitedOptions
		}
	}
	if p == nil {
		var err error
		p, err = plugin.Get(resource.EngineType)
		if err != nil {
			return scanprocessor.Result{}, fmt.Errorf("unsupported engine type: %s", resource.EngineType)
		}
	}
	// The GIM processor probes and inspects the same bounded snapshot.
	// A generic peek here would read before the GIM scope checks and open it twice.
	gimObject := resource.EngineType == "minio" && scanDepth == scanflow.ScanDepthDeep && strings.EqualFold(path.Ext(item.FullName), ".gim")
	if gimObject && !scanresource.HasDelegatedContentScope(ctx) {
		return scanprocessor.Result{}, commonapi.ErrForbidden
	}
	if target, ok := scanresource.ExactRefreshObject(ctx); ok {
		desc := scanflow.KnownItemDescriptorFromAttributes(item.Attributes)
		if !gimObject || target.EngineID != item.EngineID || target.StringPath() != item.FullName ||
			item.ItemType != plugin.EngineCatalogTermObject || desc.Layout != format.LayoutSingle || len(desc.Refs) != 0 || desc.PhysicalPath != item.FullName ||
			item.Fingerprint != commonModels.GenerateItemFingerprint(item.EngineID, item.FullName) {
			return scanprocessor.Result{}, commonapi.ErrForbidden
		}
	}
	if result, handled, err := r.refreshKnownDynamicSchemaItem(ctx, resource, tenantID, p, item, parentNode, scanDepth); handled || err != nil {
		return result, err
	}
	if result, handled, err := r.refreshKnownCatalogFactsItem(ctx, resource, tenantID, p, item, parentNode, scanDepth); handled || err != nil {
		return result, err
	}

	contentReader, ok := p.(plugin.ContentReadableProvider)
	if !ok && scanDepth == scanflow.ScanDepthDeep {
		return scanprocessor.Result{}, fmt.Errorf("engine %s does not implement ContentReadableProvider", resource.EngineType)
	}
	contentReader = scanresource.BoundRefreshReader(ctx, resource, contentReader)

	descriptor := scanflow.KnownItemDescriptorFromAttributes(item.Attributes)
	if err := scanflow.ValidateKnownItemRefreshDescriptor(descriptor, &item); err != nil {
		return scanprocessor.Result{}, err
	}

	connInfo := plugin.ConnectionInfo(resource.ConnectionInfo)
	catalogPathFor := scanflow.KnownItemCatalogPathResolverWithAttributes(resource.ID, p, descriptor, item.Attributes)
	physicalPath := scanflow.KnownItemPhysicalPath(descriptor, &item)
	if descriptor.Format == "parquet" || scanresource.ParquetPath(physicalPath) {
		dir := physicalPath
		if descriptor.StorageBucket != "" {
			dir = scanflow.KnownItemObjectPath(descriptor, physicalPath)
		}
		if descriptor.Layout != format.LayoutWhole {
			dir = scanresource.ParentDirectory(dir)
		}
		if err := scanresource.VerifyLakeAncestors(ctx, resource, p, descriptor.StorageBucket, dir); err != nil {
			return scanprocessor.Result{}, err
		}
	}
	var detected *metaitem.DetectedItem
	var attrs models.JSONMap
	var redetected *metaitem.DetectedItem
	if scanDepth == scanflow.ScanDepthDeep {
		var err error
		redetected, _, err = r.reDetectKnownWholeScopeItem(ctx, resource, p, contentReader, connInfo, descriptor, physicalPath)
		if err != nil {
			return scanprocessor.Result{}, err
		}
	}
	if redetected != nil {
		descriptor = knownItemDescriptorFromDetected(redetected, descriptor)
		physicalPath = scanflow.KnownItemPhysicalPath(descriptor, &item)
		attrs = metaattr.JSONMap(metaattr.BuildAttributes(metaitem.AttributeInput(redetected)))
		restoreKnownItemStorage(attrs, descriptor)
		detected = redetected
	} else {
		if scanDepth == scanflow.ScanDepthDeep && !gimObject {
			descriptor = r.reDetectKnownSingleItemFormat(ctx, contentReader, connInfo, catalogPathFor, descriptor, physicalPath)
		}
		attrs = metaattr.JSONMap(cloneJSONMap(item.Attributes))
		restoreKnownItemStorage(attrs, descriptor)
		detected = scanflow.KnownItemDetectedItem(&item, descriptor)
		metaattr.MergeDataItemAttributes(attrs, metaitem.AttributeInput(detected))
	}
	indexPath := scanflow.KnownItemPhysicalPath(descriptor, &item)
	if descriptor.StorageBucket != "" {
		indexPath = scanflow.KnownItemObjectPath(descriptor, physicalPath)
	}

	input := scanprocessor.KnownItemInput(
		resource,
		tenantID,
		&parentNode,
		item,
		attrs,
		detected,
		contentReader,
		connInfo,
		catalogPathFor,
		physicalPath,
		descriptor.StorageBucket,
		indexPath,
		scanflow.KnownItemSize(descriptor, &item),
		scanDepth,
	)
	input.Encoding = encoding
	input.HasHeader = hasHeader
	return scanprocessor.New(r.repo, r.indexer, r.log).WithContainerInspector(r.containerInspector).Process(ctx, input)
}

func (r *ItemRefreshRuntime) refreshKnownDynamicSchemaItem(
	ctx context.Context,
	resource *commonModels.Engine,
	tenantID uint,
	p plugin.EnginePlugin,
	item models.MetaItem,
	parentNode models.MetaNode,
	scanDepth string,
) (scanprocessor.Result, bool, error) {
	samplingProvider, ok := p.(plugin.DynamicSchemaSamplingProvider)
	if item.ItemType != plugin.EngineCatalogTermCollection {
		return scanprocessor.Result{}, false, nil
	}
	model := scanflow.EngineCatalogModelForPlugin(p)
	if model == nil || len(model.Levels) != 2 {
		return scanprocessor.Result{}, true, fmt.Errorf("dynamic schema item refresh requires a branch-leaf catalog model")
	}
	branchLevel, leafLevel := model.Levels[0], model.Levels[1]
	if branchLevel.Role != plugin.EngineCatalogRoleBranch || leafLevel.Role != plugin.EngineCatalogRoleLeaf ||
		leafLevel.Term != item.ItemType || len(leafLevel.Kinds) != 1 || strings.TrimSpace(leafLevel.Kinds[0]) == "" {
		return scanprocessor.Result{}, true, fmt.Errorf("dynamic schema item refresh target does not match catalog model")
	}
	branchName := parentNode.Name
	if strings.TrimSpace(branchName) == "" || strings.TrimSpace(item.Name) == "" || parentNode.NodeType != branchLevel.Term {
		return scanprocessor.Result{}, true, fmt.Errorf("dynamic schema item refresh target is incomplete; rescan the parent node")
	}

	itemPath := plugin.EngineCatalogBranchLeafPath(*model, resource.ID, branchLevel.Term, branchName, leafLevel.Term, leafLevel.Kinds[0], item.Name)
	if scanDepth == scanflow.ScanDepthBasic {
		result, err := r.refreshKnownCatalogSummary(ctx, resource, tenantID, p, item, parentNode, itemPath)
		return result, true, err
	}
	if !ok {
		return scanprocessor.Result{}, true, fmt.Errorf("deep collection refresh requires DynamicSchemaSamplingProvider")
	}
	facts, err := samplingProvider.SampleDynamicSchema(ctx, plugin.ConnectionInfo(resource.ConnectionInfo), itemPath, plugin.EngineCatalogFactsOptions{
		IncludeSamples:    true,
		IncludeStatistics: true,
		IncludeIndexes:    true,
		SampleSize:        100,
	})
	if err != nil {
		return scanprocessor.Result{}, true, fmt.Errorf("dynamic schema sampling failed: %w", err)
	}
	if facts == nil {
		return scanprocessor.Result{}, true, fmt.Errorf("dynamic schema sampling returned no facts")
	}

	attrs := metaattr.BuildDynamicSchemaAttributes(dynamicSchemaAttributesInput(facts))
	var rowCount *int64
	var estimatedRowCount *int64
	var dataUpdatedAt = item.DataUpdatedAt
	var sizeBytes int64
	fieldCount := 0
	if tableInfo := plugin.EngineCatalogFactsTableInfo(facts); tableInfo != nil {
		rowCount = tableInfo.RowCount
		estimatedRowCount = tableInfo.EstimatedRowCount
		dataUpdatedAt = tableInfo.UpdatedAt
		fieldCount = len(tableInfo.Fields)
		if tableInfo.SizeBytes != nil {
			sizeBytes = *tableInfo.SizeBytes
		}
	}
	metaattr.ApplyDynamicSchemaStatistics(attrs, rowCount, estimatedRowCount, sizeBytes)
	metaattr.ApplyBranchLeafItemAttributes(attrs, item.ItemType)

	fullName := item.FullName
	if fullName == "" {
		fullName = metapath.ComposeNodeFullName(item.Name, &parentNode, ".")
	}
	refreshed, err := r.repo.UpdateItemByIDWithDepth(
		tenantID,
		item.ID,
		resource.ID,
		&parentNode,
		item.ItemType,
		item.Name,
		fullName,
		attrs,
		rowCount,
		&sizeBytes,
		dataUpdatedAt,
		scanflow.ScanDepthDeep,
	)
	if err != nil {
		return scanprocessor.Result{}, true, err
	}
	if r.indexer != nil {
		r.indexer.IndexTechnicalMetadata(ctx, resource, tenantID, &parentNode, refreshed)
	}
	return scanprocessor.Result{Item: refreshed, Fields: fieldCount}, true, nil
}

func (r *ItemRefreshRuntime) reDetectKnownWholeScopeItem(
	ctx context.Context,
	resource *commonModels.Engine,
	enginePlugin plugin.EnginePlugin,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	descriptor dataitem.ItemDescriptor,
	physicalPath string,
) (*metaitem.DetectedItem, bool, error) {
	if resource == nil || descriptor.Layout != format.LayoutWhole || contentReader == nil || strings.TrimSpace(physicalPath) == "" {
		return nil, false, nil
	}
	catalogProvider, ok := enginePlugin.(plugin.EngineCatalogProvider)
	if !ok || scanflow.EngineCatalogLeafTermForPlugin(enginePlugin, "") != plugin.EngineCatalogTermFile {
		return nil, false, nil
	}

	scopePath := strings.Trim(physicalPath, "/")
	files, subdirs, err := listKnownFileDirectory(ctx, resource, catalogProvider, connInfo, scopePath, false)
	if err != nil {
		return nil, true, err
	}
	var recursiveFiles []metaitem.StorageFileRef
	var recursiveSubdirs []metaitem.StorageDirectoryRef
	if len(subdirs) > 0 {
		recursiveFiles, recursiveSubdirs, err = listKnownFileDirectory(ctx, resource, catalogProvider, connInfo, scopePath, true)
		if err != nil {
			return nil, true, err
		}
	}

	if descriptor.Format == "parquet" {
		for _, dir := range recursiveSubdirs {
			if plugin.IsLakeDirectoryMarker(dir.Name) {
				return nil, true, commoni18n.NewMessageError(metai18n.MsgLakeConflict)
			}
		}
	}
	detection, err := scanflow.DetectFileCatalogDirectoryItems(
		ctx,
		contentReader,
		connInfo,
		resource.ID,
		scopePath,
		files,
		subdirs,
		recursiveFiles,
		recursiveSubdirs,
	)
	if err != nil {
		return nil, true, err
	}
	if detection == nil {
		return nil, true, nil
	}
	for _, item := range detection.Items {
		if item == nil || item.Layout != format.LayoutWhole {
			continue
		}
		if strings.Trim(item.ScopePath, "/") == scopePath || strings.Trim(item.PhysicalPath, "/") == scopePath {
			return item, true, nil
		}
	}
	return nil, false, nil
}

func listKnownFileDirectory(
	ctx context.Context,
	resource *commonModels.Engine,
	catalogProvider plugin.EngineCatalogProvider,
	connInfo plugin.ConnectionInfo,
	dirPath string,
	recursive bool,
) ([]metaitem.StorageFileRef, []metaitem.StorageDirectoryRef, error) {
	if err := scanresource.CheckCollectionRead(ctx, resource); err != nil {
		return nil, nil, err
	}
	if err := scanresource.CheckRefreshEnumeration(ctx, plugin.FileDirectoryPath(resource.ID, dirPath), recursive); err != nil {
		return nil, nil, err
	}
	nodes, err := catalogProvider.ListChildren(ctx, connInfo, plugin.FileDirectoryPath(resource.ID, dirPath), plugin.ListOptions{Recursive: recursive})
	if err != nil {
		return nil, nil, err
	}
	files := make([]metaitem.StorageFileRef, 0, len(nodes))
	subdirs := make([]metaitem.StorageDirectoryRef, 0, len(nodes))
	for _, node := range nodes {
		if node.Role == plugin.EngineCatalogRoleBranch {
			if dir, ok := scanresource.StorageDirectoryRefFromEntry(node); ok {
				subdirs = append(subdirs, dir)
			}
			continue
		}
		if file, ok := scanresource.StorageFileRefFromEntry(node); ok {
			files = append(files, file)
		}
	}
	return files, subdirs, nil
}

func knownItemDescriptorFromDetected(item *metaitem.DetectedItem, previous dataitem.ItemDescriptor) dataitem.ItemDescriptor {
	if item == nil {
		return previous
	}
	return dataitem.ItemDescriptor{
		Layout:             item.Layout,
		DataType:           item.DataType,
		Format:             item.Format,
		PrimaryContentPath: item.PrimaryContentPath,
		ScopePath:          item.ScopePath,
		PhysicalPath:       item.PhysicalPath,
		StorageBucket:      previous.StorageBucket,
		Refs:               item.RefList,
		SizeBytes:          item.SizeBytes,
	}
}

func (r *ItemRefreshRuntime) reDetectKnownSingleItemFormat(
	ctx context.Context,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	catalogPathFor func(string) plugin.EngineCatalogPath,
	descriptor dataitem.ItemDescriptor,
	physicalPath string,
) dataitem.ItemDescriptor {
	if descriptor.Layout != format.LayoutSingle || contentReader == nil || catalogPathFor == nil || physicalPath == "" {
		return descriptor
	}
	detectedFormat, err := metaenrich.DetectSingleFileFormat(ctx, contentReader, connInfo, catalogPathFor(physicalPath), physicalPath)
	if err != nil || detectedFormat == format.FormatUnknown {
		return descriptor
	}
	if descriptor.Format == string(detectedFormat) {
		return descriptor
	}
	descriptor.Format = string(detectedFormat)
	descriptor.DataType = dataitem.DefaultDataTypeForFormat(descriptor.Format)
	return descriptor
}

func (r *ItemRefreshRuntime) refreshKnownCatalogFactsItem(
	ctx context.Context,
	resource *commonModels.Engine,
	tenantID uint,
	p plugin.EnginePlugin,
	item models.MetaItem,
	parentNode models.MetaNode,
	scanDepth string,
) (scanprocessor.Result, bool, error) {
	factsProvider, ok := p.(plugin.EngineCatalogFactsProvider)
	if !ok && scanDepth == scanflow.ScanDepthDeep {
		return scanprocessor.Result{}, false, nil
	}

	if scanflow.EngineCatalogLeafTermForPlugin(p, "") != plugin.EngineCatalogTermTable || item.ItemType != plugin.EngineCatalogTermTable {
		return r.refreshKnownDirectCatalogLeafFactsItem(ctx, resource, tenantID, p, factsProvider, item, parentNode, scanDepth)
	}

	schemaName := parentNode.Name
	if strings.TrimSpace(schemaName) == "" || strings.TrimSpace(item.Name) == "" || parentNode.NodeType != scanflow.NamespaceTermForPlugin(p) {
		return scanprocessor.Result{}, true, fmt.Errorf("table refresh target is incomplete; rescan the parent node")
	}

	namespaceTerm := scanflow.NamespaceTermForPlugin(p)
	path := plugin.TabularItemPath(resource.ID, namespaceTerm, schemaName, item.Name)
	if scanDepth == scanflow.ScanDepthBasic {
		result, err := r.refreshKnownCatalogSummary(ctx, resource, tenantID, p, item, parentNode, path)
		return result, true, err
	}
	facts, err := factsProvider.DescribeEngineCatalogFacts(ctx, plugin.ConnectionInfo(resource.ConnectionInfo), path, plugin.EngineCatalogFactsOptions{
		IncludeSpatialFacts: true,
		IncludeStatistics:   true,
		IncludeIndexes:      true,
		IncludeConstraints:  true,
		IncludePartitioning: true,
	})
	if err != nil {
		return scanprocessor.Result{}, true, fmt.Errorf("字段扫描失败: %w", err)
	}

	tableInfo := datatype.TableInfo{}
	if existingTableInfo := tableInfoFromMetaAttributes(item.Attributes); existingTableInfo != nil {
		tableInfo = *existingTableInfo
	}
	tableInfo.Name = item.Name
	if factsTable := plugin.EngineCatalogFactsTableInfo(facts); factsTable != nil {
		tableInfo = mergeDatabaseTableInfo(tableInfo, *factsTable)
	}
	tableInfo.Kind = normalizedTableKind(tableInfo)

	attrs := tableItemAttributes(schemaName, tableInfo)
	if item.Attributes != nil {
		attrs = metaattr.JSONMap(cloneJSONMap(item.Attributes))
	}
	metaattr.SetStorage(attrs, "schema_name", schemaName)
	metaattr.ApplyTableItemAttributes(attrs, &tableInfo)
	metaattr.ApplyEngineCatalogFactsCapabilities(attrs, facts)
	if spatialInfo := plugin.EngineCatalogFactsSpatialInfo(facts); spatialInfo != nil {
		metaattr.MergeStandardAttributes(attrs, metaattr.TableDescribeAttributes(metaattr.TableDescribeAttributesInput{
			Spatial: spatialInfo,
		}))
	}

	fullName := metapath.ComposeNodeFullName(tableInfo.Name, &parentNode, ".")
	rowCount := tableInfo.RowCount
	sizeBytes := derefInt64Ptr(tableInfo.SizeBytes)
	refreshed, err := r.repo.UpdateItemByIDWithDepth(
		tenantID,
		item.ID,
		resource.ID,
		&parentNode,
		item.ItemType,
		tableInfo.Name,
		fullName,
		attrs,
		rowCount,
		&sizeBytes,
		tableInfo.UpdatedAt,
		scanflow.ScanDepthDeep,
	)
	if err != nil {
		return scanprocessor.Result{}, true, err
	}

	if r.indexer != nil {
		r.indexer.IndexTechnicalMetadata(ctx, resource, tenantID, &parentNode, refreshed)
	}

	return scanprocessor.Result{Item: refreshed, Fields: len(tableInfo.Fields)}, true, nil
}

func (r *ItemRefreshRuntime) refreshKnownDirectCatalogLeafFactsItem(
	ctx context.Context,
	resource *commonModels.Engine,
	tenantID uint,
	p plugin.EnginePlugin,
	factsProvider plugin.EngineCatalogFactsProvider,
	item models.MetaItem,
	parentNode models.MetaNode,
	scanDepth string,
) (scanprocessor.Result, bool, error) {
	model := scanflow.EngineCatalogModelForPlugin(p)
	if model == nil || len(model.Levels) != 1 {
		return scanprocessor.Result{}, false, nil
	}
	leaf := model.Levels[0]
	if leaf.Role != plugin.EngineCatalogRoleLeaf || leaf.Term != item.ItemType {
		return scanprocessor.Result{}, false, nil
	}
	if strings.TrimSpace(item.Name) == "" || len(leaf.Kinds) != 1 || strings.TrimSpace(leaf.Kinds[0]) == "" {
		return scanprocessor.Result{}, true, fmt.Errorf("catalog leaf refresh target is incomplete; rescan the parent node")
	}

	path := plugin.EngineCatalogRootPath(*model, resource.ID)
	path.Segments = append(path.Segments, plugin.EngineCatalogSegment{
		Term: leaf.Term,
		Kind: leaf.Kinds[0],
		Name: item.Name,
	})
	if scanDepth == scanflow.ScanDepthBasic {
		result, err := r.refreshKnownCatalogSummary(ctx, resource, tenantID, p, item, parentNode, path)
		return result, true, err
	}
	facts, err := factsProvider.DescribeEngineCatalogFacts(ctx, plugin.ConnectionInfo(resource.ConnectionInfo), path, plugin.EngineCatalogFactsOptions{
		IncludeStatistics: true,
	})
	if err != nil {
		return scanprocessor.Result{}, true, fmt.Errorf("catalog leaf facts refresh failed: %w", err)
	}
	if facts == nil {
		return scanprocessor.Result{}, true, fmt.Errorf("catalog leaf facts refresh returned no facts")
	}

	fullName := item.FullName
	if fullName == "" {
		fullName = item.Name
	}
	dataUpdatedAt := item.DataUpdatedAt
	if facts.UpdatedAt != nil {
		dataUpdatedAt = facts.UpdatedAt
	}
	refreshed, err := r.repo.UpdateItemByIDWithDepth(
		tenantID,
		item.ID,
		resource.ID,
		&parentNode,
		item.ItemType,
		item.Name,
		fullName,
		metaattr.JSONMap(cloneJSONMap(item.Attributes)),
		item.RowCount,
		item.SizeBytes,
		dataUpdatedAt,
		scanflow.ScanDepthDeep,
	)
	if err != nil {
		return scanprocessor.Result{}, true, err
	}
	if r.indexer != nil {
		r.indexer.IndexTechnicalMetadata(ctx, resource, tenantID, &parentNode, refreshed)
	}
	return scanprocessor.Result{Item: refreshed}, true, nil
}

func restoreKnownItemStorage(attrs models.JSONMap, descriptor dataitem.ItemDescriptor) {
	if descriptor.StorageBucket != "" {
		metaattr.SetStorage(attrs, "bucket", descriptor.StorageBucket)
	}
	if descriptor.StoragePath != "" {
		metaattr.SetStorage(attrs, "path", descriptor.StoragePath)
	}
	if descriptor.StorageName != "" {
		metaattr.SetStorage(attrs, "name", descriptor.StorageName)
	}
	if descriptor.PhysicalPath != "" {
		metaattr.SetStorage(attrs, "physical_path", descriptor.PhysicalPath)
	}
}

func cloneJSONMap(input models.JSONMap) models.JSONMap {
	output := models.JSONMap{}
	for key, value := range input {
		output[key] = value
	}
	return output
}
