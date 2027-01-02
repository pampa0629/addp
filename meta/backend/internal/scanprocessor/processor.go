package scanprocessor

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataitem"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	commonJSON "github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metaattr"
	"github.com/addp/meta/internal/metaenrich"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
)

type AssetIndexer interface {
	TechnicalMetadataIndexer
	IndexCatalogContent(ctx context.Context, resource *commonModels.Engine, tenantID uint, item *models.MetaItem, extractedText string, textTruncated bool) bool
}

type TechnicalMetadataIndexer interface {
	DeleteItemsFromIndex(ctx context.Context, tenantID, engineID uint, fingerprints []string) error
	IndexTechnicalMetadata(ctx context.Context, resource *commonModels.Engine, tenantID uint, parent *models.MetaNode, items ...*models.MetaItem) bool
}

type input struct {
	Encoding             string
	HasHeader            *bool
	Resource             *commonModels.Engine
	TenantID             uint
	EngineID             uint
	ParentNode           *models.MetaNode
	ExistingItemID       uint
	ItemType             string
	ItemName             string
	FullName             string
	Attributes           models.JSONMap
	Detected             *metaitem.DetectedItem
	ContentReader        plugin.ContentReadableProvider
	ConnInfo             plugin.ConnectionInfo
	EngineCatalogPath    plugin.EngineCatalogPath
	EngineCatalogPathFor func(string) plugin.EngineCatalogPath
	PhysicalPath         string
	IndexRootName        string
	IndexPath            string
	IndexRelativePath    string
	SizeBytes            int64
	DataUpdatedAt        *time.Time
	ScanDepth            string
	IncludeAccessIndex   bool
	StrictDeepEnrich     bool
	ClaimedFullNames     []string
}

type Result struct {
	Item       *models.MetaItem
	Fields     int
	Extraction scanflow.ExtractionCounts
}

type documentExtractionResult struct {
	Text      string
	Truncated bool
	Counts    scanflow.ExtractionCounts
}

type WorkspaceInspector interface {
	InspectWorkspace(ctx context.Context, source *commonModels.Engine, tenantID uint, path, sha256 string) (map[string]interface{}, error)
}

type Processor struct {
	formatSystem       *client.SystemServiceClient
	workspaceInspector WorkspaceInspector
	repo               *metaRepo.ScanRepository
	indexer            AssetIndexer
	log                *slog.Logger
	formatDetector     metaenrich.RuntimeFormatDetector
	containerInspector metaenrich.ContainerInspector
	mediaInspector     metaenrich.RuntimeMediaInspector
	tableInspector     metaenrich.RuntimeTableInspector
}

func (p Processor) WithContainerInspector(inspector metaenrich.ContainerInspector) Processor {
	p.workspaceInspector, _ = inspector.(WorkspaceInspector)
	p.containerInspector = inspector
	if host, ok := inspector.(interface {
		FormatBindingClient() *client.SystemServiceClient
	}); ok {
		p.formatSystem = host.FormatBindingClient()
	}
	if tables, ok := inspector.(metaenrich.RuntimeTableInspector); ok {
		p.tableInspector = tables
	}
	if media, ok := inspector.(metaenrich.RuntimeMediaInspector); ok {
		p.mediaInspector = media
	}
	if detector, ok := inspector.(metaenrich.RuntimeFormatDetector); ok {
		p.formatDetector = detector
	}
	return p
}

func (p Processor) WithFormatDetector(detector metaenrich.RuntimeFormatDetector) Processor {
	p.formatDetector = detector
	return p
}

func New(repo *metaRepo.ScanRepository, indexer AssetIndexer, log *slog.Logger) Processor {
	if isNilAssetIndexer(indexer) {
		indexer = nil
	}
	return Processor{repo: repo, indexer: indexer, log: log}
}

func isNilAssetIndexer(indexer AssetIndexer) bool {
	if indexer == nil {
		return true
	}
	value := reflect.ValueOf(indexer)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func (p Processor) Process(ctx context.Context, input input) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := validateInput(input); err != nil {
		return Result{}, err
	}

	progress := scanflow.FileProgressFrom(ctx)
	attrs := prepareAttributes(&input)
	isDeepScan := strings.EqualFold(input.ScanDepth, "deep")
	var identity scanFormatResult
	var err error
	gimFile := gimCandidate(&input)
	if gimFile {
		// An extension alone is a candidate. Never send engineering data to
		// an external table reader claiming the same suffix.
		identity.finished = true
		identity.examined = true
		metaattr.SetStorage(attrs, "engine_type", input.Resource.EngineType)
		metaattr.SetStorage(attrs, "total_size", input.SizeBytes)
		if isDeepScan {
			progress.Operation("enriching", input.PhysicalPath)
			err = p.inspectGIM(ctx, &input, attrs)
		}
	} else {
		identity, err = p.identifyTableCandidate(ctx, &input, attrs, isDeepScan)
	}
	if err != nil {
		return Result{}, err
	}
	if isDeepScan && !identity.finished {
		progress.Operation("enriching", input.PhysicalPath)
		enrichedAttrs, err := p.enrichDeep(ctx, &input, attrs)
		if err != nil {
			return Result{}, err
		}
		attrs = enrichedAttrs
	} else if !isDeepScan {
		existing, found, err := p.repo.FindItemByFullName(input.TenantID, input.EngineID, input.FullName)
		if err != nil {
			return Result{}, err
		}
		if found && gimFile && (existing.SizeBytes == nil || *existing.SizeBytes != input.SizeBytes ||
			(input.DataUpdatedAt != nil && (existing.DataUpdatedAt == nil || !existing.DataUpdatedAt.Equal(*input.DataUpdatedAt)))) {
			// A basic scan cannot carry the previous content proof to a changed file.
			metaattr.ClearContentDerivedAttributes(attrs)
			delete(metaattr.Section(attrs, "storage"), "content_hash")
			delete(metaattr.Section(attrs, "storage"), "content_hash_algorithm")
		} else if found && (metaattr.GitBlobChanged(existing.Attributes, attrs) || (identity.examined && !metaattr.SameItemFormat(existing.Attributes, attrs))) {
			metaattr.ClearContentDerivedAttributes(attrs)
			metaattr.ClearContentDerivedAttributes(input.Detected.Attributes)
			input.Detected.Fields = nil
		} else if found && existing.ScannedDepth == models.ScannedDepthDeep &&
			commonJSON.String(existing.Attributes, "item", "layout") == commonJSON.String(attrs, "item", "layout") {
			preserved := metaattr.Normalize(existing.Attributes)
			confirmedFormat := commonJSON.String(existing.Attributes, "item", "format")
			confirmedType := commonJSON.String(existing.Attributes, "item", "data_type")
			sameFormat := confirmedFormat != "" && confirmedFormat == commonJSON.String(attrs, "item", "format")
			metaattr.MergeBasicModelCompositionSnapshot(preserved, attrs)
			metaattr.MergeStandardAttributes(preserved, attrs)
			// Basic rediscovery refreshes catalog facts, without reading the
			// content that established the existing deep type. Suffix defaults
			// must not replace that type while its deep facts are retained.
			if sameFormat && confirmedType != "" {
				metaattr.SetItem(preserved, "data_type", confirmedType)
			}
			attrs = preserved
		}
		metaitem.ApplyContainerSummary(attrs, input.Detected)
		if input.Detected.Format == "tiff" || input.Detected.Format == "udb" {
			if _, err := dataitem.ComponentContentVersionsFromAttributes(attrs, input.Detected.Format); err != nil {
				delete(metaattr.Section(attrs, "storage"), "content_versions")
			}
		}
	}

	// Content sniffing may identify a Parquet file that had no Parquet suffix.
	if input.Detected.Layout == format.LayoutSingle && commonJSON.String(attrs, "item", "format") == "parquet" && !scanresource.ParquetPath(input.FullName) {
		provider, err := plugin.Get(input.Resource.EngineType)
		if err != nil {
			return Result{}, err
		}
		bucket, key := "", input.FullName
		if input.ItemType == plugin.EngineCatalogTermObject {
			bucket, key, err = plugin.SplitObjectRefPath(input.FullName)
			if err != nil {
				return Result{}, err
			}
		}
		if err := scanresource.VerifyLakeAncestors(ctx, input.Resource, provider, bucket, scanresource.ParentDirectory(key)); err != nil {
			return Result{}, err
		}
	}
	extraction, err := p.extractDeepContent(ctx, &input, attrs, isDeepScan && !gimFile)
	if err != nil {
		return Result{}, err
	}

	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	progress.Operation("saving", input.PhysicalPath)
	var item *models.MetaItem
	var removed []models.MetaItem
	err = p.repo.Transaction(func(repo *metaRepo.ScanRepository) error {
		whole := input.Detected.Layout == format.LayoutWhole && input.ExistingItemID == 0
		primary := models.MetaItem{ID: input.ExistingItemID, ItemType: input.ItemType, Name: input.ItemName, FullName: input.FullName, Attributes: attrs}
		if err := repo.LockComposition(ctx, input.ParentNode, primary, input.ClaimedFullNames, whole); err != nil {
			return err
		}
		processor := p
		processor.repo = repo
		var err error
		item, err = processor.persistItem(&input, attrs)
		if err != nil {
			return err
		}
		removed, err = repo.DeleteClaimedSingleItems(item, input.ClaimedFullNames)
		if err != nil {
			return err
		}
		if whole {
			members, err := repo.ReconcileWholeScope(item)
			removed = append(removed, members...)
			return err
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	if err := p.cleanComponentIndexes(ctx, input, removed); err != nil {
		return Result{}, err
	}

	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	progress.Operation("indexing", input.PhysicalPath)
	counts := p.indexItemProjections(ctx, &input, item, extraction, isDeepScan)

	return Result{Item: item, Fields: len(input.Detected.Fields), Extraction: counts}, nil
}

func validateInput(input input) error {
	if input.Resource == nil {
		return fmt.Errorf("resource is nil")
	}
	if input.ParentNode == nil {
		return fmt.Errorf("parent node is nil")
	}
	if input.Detected == nil {
		return fmt.Errorf("detected item is nil")
	}
	parent := input.ParentNode
	if parent.TenantID != input.TenantID || parent.EngineID != input.EngineID {
		return fmt.Errorf("item owner does not match tenant and engine")
	}
	whole := input.Detected.Layout == format.LayoutWhole
	if whole && (parent.Name != input.ItemName || parent.FullName != input.FullName ||
		(input.ItemType != "object" && input.ItemType != "file") ||
		(input.ItemType == "object" && parent.NodeType != "prefix") ||
		(input.ItemType == "file" && parent.NodeType != "dir")) {
		return fmt.Errorf("whole item must belong to its named scope root")
	}
	if input.IndexRootName != "" {
		if (parent.NodeType != "bucket" && parent.NodeType != "prefix") ||
			!strings.HasPrefix(input.FullName, input.IndexRootName+"/") ||
			(!whole && input.FullName != parent.FullName+"/"+input.ItemName) {
			return fmt.Errorf("object catalog identity mismatch: item %q, parent %q (node %d)", input.FullName, parent.FullName, parent.ID)
		}
	}
	return nil
}

func prepareAttributes(input *input) models.JSONMap {
	attrs := metaattr.JSONMap(input.Attributes)
	if attrs == nil {
		attrs = metaattr.JSONMap(metaattr.BuildAttributes(metaitem.AttributeInput(input.Detected)))
	}
	if input.EngineCatalogPathFor == nil {
		path := input.EngineCatalogPath
		input.EngineCatalogPathFor = func(string) plugin.EngineCatalogPath {
			return path
		}
	}
	metaattr.SetStorage(attrs, "physical_path", input.PhysicalPath)
	if catalogPath := input.EngineCatalogPathFor(input.PhysicalPath); catalogPath.Version == plugin.EngineCatalogPathVersion && catalogPath.EngineID != 0 && len(catalogPath.Segments) > 0 {
		metaattr.SetStorage(attrs, "catalog_path", catalogPath)
	}
	nfsHTML := input.Resource != nil && input.Resource.EngineType == "nfs" && commonJSON.String(attrs, "item", "format") == "html"
	externalTable := commonJSON.String(attrs, "item", "data_type") == "table" &&
		commonJSON.String(attrs, "item.format_plugin", "id") != "" &&
		commonJSON.String(attrs, "item.format_plugin", "version") != ""
	if input.Resource != nil && (input.ItemType == "object" || input.ItemType == "file" && (input.Resource.EngineType == "hdfs" || input.Resource.EngineType == "ftp" || nfsHTML || input.Resource.EngineType == "nfs" && externalTable)) {
		metaattr.SetStorage(attrs, "engine_type", input.Resource.EngineType)
	}
	if input.IndexRootName != "" {
		metaattr.SetStorage(attrs, "bucket", input.IndexRootName)
	}
	dir, name := splitCatalogResourcePath(input.IndexPath)
	if dir != "" {
		metaattr.SetStorage(attrs, "path", dir)
	}
	if name != "" {
		metaattr.SetStorage(attrs, "name", name)
	}
	if input.DataUpdatedAt != nil {
		metaattr.SetStorage(attrs, "last_modified_at", input.DataUpdatedAt)
	}
	return attrs
}

func (p Processor) warn(message string, input *input, err error) {
	if p.log == nil {
		return
	}
	p.log.Warn(message, "path", input.PhysicalPath, "format", input.Detected.Format, "error", err)
}

func (p Processor) warnPath(message, path string, err error) {
	if p.log == nil {
		return
	}
	p.log.Warn(message, "path", path, "error", err)
}
