package service

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataitem"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/format"
	commonJSON "github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/manager/internal/engineaccess"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/objectcontent"
	"github.com/addp/manager/internal/preview"
	"github.com/addp/manager/internal/repository"
	"github.com/addp/manager/internal/resourceutil"
)

type MetadataService struct {
	metadataRepo          *repository.MetadataRepository
	systemClient          *commonClient.SystemClient
	metaClient            *commonClient.MetaClient
	metaUserClient        *commonClient.MetaScanUserClient
	previews              *preview.PreviewRegistry
	content               *objectcontent.ObjectContentRegistry
	fileSourceChecker     fileStorageReadChecker
	wholeSourceChecker    wholeStorageReadChecker
	objectSourceChecker   objectStorageReadChecker
	parquetContentChecker engineaccess.ParquetContentChecker
}

// StorageDataItem is a server-verified storage item identity. Callers must use
// ItemFingerprint for protection decisions and never trust a client-provided
// fingerprint.
type StorageDataItem struct {
	EngineID         uint
	EngineType       string
	StorageRef       string
	ItemFingerprint  string
	Descriptor       dataitem.ItemDescriptor
	engine           *models.Engine
	item             *commonModels.MetaItem
	locator          string
	tiffRangePreview bool
}

// HasOfflineModel3DPreviewPolicy reports the controlled Meta fact emitted for
// Model3D workflow HTML. It does not grant access and is only a hint for the
// Manager protection gate.
func (t *StorageDataItem) HasOfflineModel3DPreviewPolicy() bool {
	if t == nil || string(t.Descriptor.Format) != "html" || t.item == nil {
		return false
	}
	return commonJSON.String(t.item.Attributes, "format_info.html", "preview_policy") == format.OfflineModel3DPreviewPolicy
}

func (t *StorageDataItem) RequiresParquetContentRead() bool {
	return t.item != nil && engineaccess.IsMinIOSingleParquet(t.EngineType, t.item.ItemType,
		string(t.Descriptor.Layout), string(t.Descriptor.Format))
}

var ErrEngineAccessDenied = errors.New("engine not accessible for current tenant")
var ErrInvalidRange = errors.New("invalid range")
var ErrDownloadNotSupported = errors.New("download not supported")

func NewMetadataService(metadataRepo *repository.MetadataRepository, systemClient *commonClient.SystemClient, metaClient *commonClient.MetaClient, previewRegistry *preview.PreviewRegistry, contentRegistry *objectcontent.ObjectContentRegistry) *MetadataService {
	pr := previewRegistry
	if pr == nil {
		pr = preview.NewPreviewRegistry()
	}
	cr := contentRegistry
	if cr == nil {
		cr = objectcontent.NewObjectContentRegistry()
	}
	return &MetadataService{
		metadataRepo: metadataRepo,
		systemClient: systemClient,
		metaClient:   metaClient,
		previews:     pr,
		content:      cr,
	}
}

// PreviewRegistry 返回预览插件注册表
func (s *MetadataService) PreviewRegistry() *preview.PreviewRegistry {
	return s.previews
}

// ContentRegistry 返回内容处理器注册表
func (s *MetadataService) ContentRegistry() *objectcontent.ObjectContentRegistry {
	return s.content
}

func (s *MetadataService) SetMetaScanUserClient(client *commonClient.MetaScanUserClient) {
	s.metaUserClient = client
}

func (s *MetadataService) RefreshItem(ctx context.Context, tenantID *uint, engineID uint, req *models.MetaManualScanRequest, userBearer string) (*models.MetaScanResponse, error) {
	if s.metaUserClient == nil {
		return nil, fmt.Errorf("Meta user scan client not initialized")
	}

	opts := commonClient.MetaScanOptions{EngineID: engineID, ScanDepth: commonClient.MetaScanDepthDeep, TriggerType: "manual", Source: commonExecution.ModuleManager, Force: true}
	if req != nil {
		opts.Encoding = req.Encoding
		opts.HasHeader = req.HasHeader
		if req.NodeID > 0 {
			return nil, fmt.Errorf("item refresh requires item_id; use node refresh for node_id")
		}
		if req.ItemID > 0 {
			opts.ItemID = req.ItemID
		}
	}
	if opts.ItemID == 0 {
		return nil, fmt.Errorf("item_id is required")
	}
	if _, err := s.getResourceForTenant(ctx, engineID, tenantID); err != nil {
		return nil, err
	}
	result, err := s.metaUserClient.RefreshItem(ctx, userBearer, opts.ItemID, opts)
	if err != nil {
		return nil, err
	}
	resp := &models.MetaScanResponse{
		Status:              result.Status,
		Message:             result.Message,
		CatalogNodesScanned: result.CatalogNodesScanned,
		ItemsScanned:        result.ItemsScanned,
		FieldsScanned:       result.FieldsScanned,
		DurationMs:          result.DurationMs,
		StartedAt:           result.StartedAt,
	}
	if result.Extraction != nil {
		resp.Extraction = &models.MetaExtractionScanStats{
			Documents:   result.Extraction.Documents,
			Extracted:   result.Extraction.Extracted,
			Unsupported: result.Extraction.Unsupported,
			Failed:      result.Extraction.Failed,
			Indexed:     result.Extraction.Indexed,
			IndexFailed: result.Extraction.IndexFailed,
		}
	}
	return resp, nil
}

func resourceBelongsToTenant(resource *models.Engine, tenantID *uint) bool {
	if resource == nil {
		return false
	}
	if tenantID == nil {
		return true
	}
	if resource.TenantID == nil {
		return false
	}
	return *resource.TenantID == *tenantID
}

// getResource 通过 System 服务获取解密后的资源信息
func (s *MetadataService) getResource(ctx context.Context, engineID uint, tenantID uint) (*models.Engine, error) {
	if s.systemClient == nil {
		return nil, fmt.Errorf("system client not available")
	}

	sysResource, err := s.systemClient.GetEngineForTenant(ctx, tenantID, engineID)
	if err != nil {
		return nil, fmt.Errorf("failed to get engine from system: %w", err)
	}

	return convertResource(sysResource), nil
}

func (s *MetadataService) getResourceForTenant(ctx context.Context, engineID uint, tenantID *uint) (*models.Engine, error) {
	if tenantID == nil || *tenantID == 0 {
		return nil, ErrEngineAccessDenied
	}
	resource, err := s.getResource(ctx, engineID, *tenantID)
	if err != nil {
		return nil, err
	}
	if !resourceBelongsToTenant(resource, tenantID) {
		return nil, ErrEngineAccessDenied
	}
	if err := engineaccess.EnsureAvailable(resource); err != nil {
		return nil, err
	}
	return resource, nil
}

func convertResource(src *commonModels.Engine) *models.Engine {
	if src == nil {
		return nil
	}

	var tenantIDPtr *uint
	if src.TenantID != nil && *src.TenantID != 0 {
		tenantID := *src.TenantID
		tenantIDPtr = &tenantID
	}

	connInfo := make(models.ConnectionInfo, len(src.ConnectionInfo))
	for k, v := range src.ConnectionInfo {
		connInfo[k] = v
	}

	return &models.Engine{
		ID:               src.ID,
		Name:             src.Name,
		EngineType:       src.EngineType,
		ConnectionInfo:   connInfo,
		Description:      src.Description,
		CreatedBy:        src.CreatedBy,
		TenantID:         tenantIDPtr,
		LifecycleState:   src.LifecycleState,
		ConnectionStatus: src.ConnectionStatus,
		Version:          src.Version,
		IsBuiltin:        src.IsBuiltin,
	}
}

// StreamStorageContent 对存储叶子内容做流式传输，支持 HTTP Range 请求。
func (s *MetadataService) StreamStorageContent(ctx context.Context, target *StorageDataItem, rangeHeader string, tenantID *uint, credential string, human bool) (io.ReadCloser, int64, string, string, error) {
	if target != nil && target.tiffRangePreview && strings.TrimSpace(rangeHeader) == "" {
		return nil, 0, "", "", commonClient.ErrManagerPreviewReadDenied
	}
	read, err := s.prepareStorageRead(ctx, target, tenantID, credential, human, nil)
	if err != nil {
		return nil, 0, "", "", err
	}
	return read.stream(ctx, target.StorageRef, rangeHeader)
}

func (s *MetadataService) streamStorageContent(ctx context.Context, resource *models.Engine, storageRef, rangeHeader string, maxBytes int64, check func() error) (io.ReadCloser, int64, string, string, error) {
	itemPath, displayPath, err := streamStorageRefPath(resource.EngineType, resource.ID, storageRef)
	if err != nil {
		return nil, 0, "", "", err
	}

	return s.streamCatalogContent(ctx, resource, itemPath, displayPath, rangeHeader, maxBytes, check)
}

func (s *MetadataService) streamCatalogContent(ctx context.Context, resource *models.Engine, itemPath plugin.EngineCatalogPath, displayPath, rangeHeader string, maxBytes int64, check func() error) (io.ReadCloser, int64, string, string, error) {
	pl, err := plugin.Get(resource.EngineType)
	if err != nil {
		return nil, 0, "", "", fmt.Errorf("unsupported engine type: %s", resource.EngineType)
	}
	factsProvider, _ := pl.(plugin.EngineCatalogFactsProvider)
	contentReader, _ := pl.(plugin.ContentReadableProvider)
	rangeReader, _ := pl.(plugin.RangeReadableProvider)
	if contentReader == nil {
		return nil, 0, "", "", fmt.Errorf("engine %s does not implement ContentReadableProvider", resource.EngineType)
	}

	connInfo := plugin.ConnectionInfo(resource.ConnectionInfo)

	if err := check(); err != nil {
		return nil, 0, "", "", err
	}
	meta, err := streamEngineCatalogFacts(ctx, factsProvider, connInfo, itemPath, displayPath)
	if err != nil {
		return nil, 0, "", "", fmt.Errorf("failed to stat storage content: %w", err)
	}

	if maxBytes > 0 && (meta.Size < 0 || meta.Size > maxBytes) {
		return nil, 0, "", "", commonClient.ErrManagerPreviewReadDenied
	}

	contentType := objectcontent.InferContentType(displayPath, meta.ContentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	readOptions, contentLength, contentRange, err := parseStorageRange(rangeHeader, meta.Size)
	if err != nil {
		return nil, 0, "", "", err
	}

	// 获取对象流
	if err := check(); err != nil {
		return nil, 0, "", "", err
	}
	var reader io.ReadCloser
	if readOptions.Length > 0 && rangeReader != nil {
		reader, err = rangeReader.OpenRange(ctx, connInfo, itemPath, readOptions)
	} else {
		reader, err = contentReader.OpenContent(ctx, connInfo, itemPath, readOptions)
	}
	if err != nil {
		return nil, 0, "", "", fmt.Errorf("failed to get storage content: %w", err)
	}

	return reader, contentLength, contentRange, contentType, nil
}

func (s *MetadataService) resolveStorageDownloadPlan(ctx context.Context, resourceID uint, engineType, displayPath string, item *commonModels.MetaItem, tenantID *uint) (*models.DownloadPlan, error) {
	if item == nil && storageRefRequiresMetaRefs(displayPath) {
		return nil, fmt.Errorf("%w: multi-ref storage item requires scanned meta item refs", ErrDownloadNotSupported)
	}
	if err := validateDownloadItemRefPaths(item); err != nil {
		return nil, err
	}
	descriptor := downloadItemDescriptor(item)
	if descriptor.Layout == format.LayoutWhole || descriptor.Format == "filegdb" {
		return directoryDownloadPlan(engineType, resourceID, displayPath, descriptor)
	}
	refs := downloadRefsFromDescriptor(descriptor)
	if descriptor.Layout == format.LayoutMulti && len(refs) == 0 {
		return nil, fmt.Errorf("%w: multi item is missing item.refs; rescan the node to rebuild related refs", ErrDownloadNotSupported)
	}
	refs = normalizeDownloadRefs(engineType, displayPath, refs)
	if len(refs) == 0 {
		refs = []models.DownloadRef{{
			StorageRef: displayPath,
			Role:       storagePrimaryRole(descriptor),
			Required:   true,
			Primary:    true,
			FileName:   path.Base(displayPath),
		}}
	}
	if err := validateDownloadPlanRefs(refs); err != nil {
		return nil, err
	}
	if err := validateDownloadRefs(engineType, resourceID, refs); err != nil {
		return nil, err
	}

	kind := models.DownloadKindStream
	fileName := path.Base(displayPath)
	contentType := objectcontent.InferContentType(displayPath, "")
	if len(refs) > 1 || descriptor.Layout == format.LayoutMulti {
		names, err := downloadBundleNames(refs)
		if err != nil {
			return nil, err
		}
		for index := range refs {
			refs[index].FileName = names[index]
		}
		kind = models.DownloadKindBundle
		fileName = bundleFileName(displayPath, descriptor)
		contentType = "application/zip"
	} else if refs[0].FileName != "" {
		fileName = refs[0].FileName
	}
	if fileName == "." || fileName == "/" || fileName == "" {
		fileName = "download"
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return &models.DownloadPlan{
		Kind:        kind,
		FileName:    fileName,
		ContentType: contentType,
		Refs:        refs,
	}, nil
}

func (s *MetadataService) ResolveStorageDownloadPlanByLocator(ctx context.Context, locatorURI string, tenantID *uint) (*StorageDataItem, *models.DownloadPlan, error) {
	target, item, err := s.resolveStorageDataItem(ctx, locatorURI, tenantID)
	if err != nil {
		return nil, nil, err
	}
	plan, err := s.resolveStorageDownloadPlan(ctx, target.EngineID, target.EngineType, target.StorageRef, item, tenantID)
	return target, plan, err
}

// ResolveStorageStreamTarget verifies that storageRef is a leaf owned by the
// DataItem identified by locator. It returns the normalized ref used by the
// engine content reader.
func (s *MetadataService) ResolveStorageStreamTarget(ctx context.Context, locatorURI, storageRef string, tenantID *uint) (*StorageDataItem, error) {
	target, _, err := s.resolveStorageDataItem(ctx, locatorURI, tenantID)
	if err != nil {
		return nil, err
	}
	_, normalizedRef, err := streamStorageRefPath(target.EngineType, target.EngineID, storageRef)
	if err != nil {
		return nil, err
	}
	if !storageRefBelongsToDataItem(target.EngineType, target.StorageRef, normalizedRef, target.Descriptor) {
		return nil, fmt.Errorf("%w: storage_ref is outside the locator DataItem", ErrDownloadNotSupported)
	}
	target.StorageRef = normalizedRef
	target.tiffRangePreview = target.EngineType == "nfs" &&
		target.Descriptor.Format == "tiff" && target.Descriptor.DataType == datatype.Media
	return target, nil
}

// ResolveStorageAssetTarget resolves a path-style child asset URL. itemID is
// embedded in the stable route so relative manifest references keep the owner
// DataItem identity without relying on query-string inheritance.
func (s *MetadataService) ResolveStorageAssetTarget(ctx context.Context, engineID, itemID uint, storageRef string, tenantID *uint) (*StorageDataItem, error) {
	if tenantID == nil || *tenantID == 0 || engineID == 0 || itemID == 0 {
		return nil, ErrEngineAccessDenied
	}
	resource, err := s.getResourceForTenant(ctx, engineID, tenantID)
	if err != nil {
		return nil, err
	}
	if !storageCanRead(resource) {
		return nil, fmt.Errorf("%w: engine does not support content read", ErrDownloadNotSupported)
	}
	if s.metaClient == nil {
		return nil, fmt.Errorf("meta client is not available")
	}
	item, err := s.metaClient.WithTenantID(*tenantID).GetItemByID(ctx, itemID)
	if err != nil {
		return nil, fmt.Errorf("resolve storage asset DataItem from Meta: %w", err)
	}
	if item == nil || item.ID != itemID || item.TenantID != *tenantID || item.EngineID != engineID || !isStorageItemType(resourcetree.ResourceType(item.ItemType)) {
		return nil, fmt.Errorf("%w: asset route does not match the current Meta DataItem", ErrDownloadNotSupported)
	}
	itemLocator := resourcetree.LocatorFromFullName(item.EngineID, resource.EngineType, item.ItemType, item.FullName, &itemID)
	if itemLocator == nil {
		return nil, fmt.Errorf("%w: Meta DataItem cannot form a storage locator", ErrDownloadNotSupported)
	}
	target := &StorageDataItem{
		EngineID:        item.EngineID,
		EngineType:      resource.EngineType,
		StorageRef:      storageRefFromLocator(resource.EngineType, itemLocator),
		ItemFingerprint: commonModels.GenerateItemFingerprint(item.EngineID, item.FullName),
		Descriptor:      dataitem.DescriptorFromAttributes(item.Attributes),
		engine:          resource, item: item, locator: itemLocator.ToURI(),
	}
	_, normalizedRef, err := streamStorageRefPath(target.EngineType, target.EngineID, storageRef)
	if err != nil {
		return nil, err
	}
	if !storageRefBelongsToDataItem(target.EngineType, target.StorageRef, normalizedRef, target.Descriptor) {
		return nil, fmt.Errorf("%w: storage asset is outside the route DataItem", ErrDownloadNotSupported)
	}
	target.StorageRef = normalizedRef
	return target, nil
}

func (s *MetadataService) resolveStorageDataItem(ctx context.Context, locatorURI string, tenantID *uint) (*StorageDataItem, *commonModels.MetaItem, error) {
	locatorURI = strings.TrimSpace(locatorURI)
	if locatorURI == "" {
		return nil, nil, fmt.Errorf("locator is required")
	}
	loc, err := resourcetree.ParseURI(locatorURI)
	if err != nil {
		return nil, nil, err
	}
	if !isStorageItemType(loc.Type) || loc.ItemID == nil || *loc.ItemID == 0 {
		return nil, nil, fmt.Errorf("%w: locator must reference a scanned storage item with item_id", ErrDownloadNotSupported)
	}
	if tenantID == nil || *tenantID == 0 {
		return nil, nil, ErrEngineAccessDenied
	}
	resource, err := s.getResourceForTenant(ctx, loc.EngineID, tenantID)
	if err != nil {
		return nil, nil, err
	}
	if !storageCanRead(resource) {
		return nil, nil, fmt.Errorf("%w: engine does not support content read", ErrDownloadNotSupported)
	}
	if s.metaClient == nil {
		return nil, nil, fmt.Errorf("meta client is not available")
	}
	item, err := s.metaClient.WithTenantID(*tenantID).GetItemByID(ctx, *loc.ItemID)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve storage DataItem from Meta: %w", err)
	}
	return storageDataItemFromMeta(loc, resource, item, *tenantID)
}

func storageDataItemFromMeta(loc *resourcetree.ResourceLocator, resource *models.Engine, item *commonModels.MetaItem, tenantID uint) (*StorageDataItem, *commonModels.MetaItem, error) {
	if resource.EngineType == "git" {
		if _, ok := engineaccess.GitFileTarget(loc, item, tenantID); !ok || loc.ItemID == nil || resource.ID != loc.EngineID {
			return nil, nil, fmt.Errorf("%w: locator does not match the current Git DataItem", ErrDownloadNotSupported)
		}
	} else if item == nil || item.ID != *loc.ItemID || item.TenantID != tenantID || item.EngineID != loc.EngineID ||
		!strings.EqualFold(strings.TrimSpace(item.ItemType), strings.TrimSpace(string(loc.Type))) ||
		!equalLocatorPath(loc.Path, resourcetree.ParseFullNamePath(resource.EngineType, item.ItemType, item.FullName)) {
		return nil, nil, fmt.Errorf("%w: locator does not match the current Meta DataItem", ErrDownloadNotSupported)
	}
	return &StorageDataItem{
		EngineID:        item.EngineID,
		EngineType:      resource.EngineType,
		StorageRef:      storageRefFromLocator(resource.EngineType, loc),
		ItemFingerprint: commonModels.GenerateItemFingerprint(item.EngineID, item.FullName),
		Descriptor:      dataitem.DescriptorFromAttributes(item.Attributes),
		engine:          resource, item: item, locator: loc.ToURI(),
	}, item, nil
}

func equalLocatorPath(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func storageRefBelongsToDataItem(engineType, itemStorageRef, requestedStorageRef string, descriptor dataitem.ItemDescriptor) bool {
	itemStorageRef = cleanStorageRef(itemStorageRef)
	requestedStorageRef = cleanStorageRef(requestedStorageRef)
	if itemStorageRef == "" || requestedStorageRef == "" {
		return false
	}
	if descriptor.DataType == datatype.Model3D && descriptor.Layout == format.LayoutSingle {
		for _, ref := range descriptor.Refs {
			if ref.Path == requestedStorageRef && ref.Required {
				return true
			}
		}
		return requestedStorageRef == itemStorageRef
	}
	switch descriptor.Layout {
	case format.LayoutSingle:
		return requestedStorageRef == itemStorageRef
	case format.LayoutMulti:
		refs := normalizeDownloadRefs(engineType, itemStorageRef, downloadRefsFromDescriptor(descriptor))
		for _, ref := range refs {
			if cleanStorageRef(ref.StorageRef) == requestedStorageRef {
				return true
			}
		}
		return false
	case format.LayoutWhole:
		return requestedStorageRef == itemStorageRef || strings.HasPrefix(requestedStorageRef, itemStorageRef+"/")
	default:
		return false
	}
}

func cleanStorageRef(value string) string {
	value = strings.Trim(strings.ReplaceAll(value, "\\", "/"), "/")
	if value == "" {
		return ""
	}
	cleaned := path.Clean(value)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ""
	}
	return strings.Trim(cleaned, "/")
}

func storageRefFromLocator(engineType string, loc *resourcetree.ResourceLocator) string {
	if loc == nil {
		return ""
	}
	if resourceutil.ItemTermMatches(engineType, plugin.EngineCatalogTermObject) {
		return strings.Join(loc.Path, "/")
	}
	if resourceutil.ItemTermMatches(engineType, plugin.EngineCatalogTermFile) {
		return strings.Join(loc.Path, "/")
	}
	return strings.Join(loc.Path, "/")
}

func (s *MetadataService) StreamStorageDownloadPlan(ctx context.Context, target *StorageDataItem, plan *models.DownloadPlan, tenantID *uint, credential string, human bool, writer io.Writer) error {
	reader, err := s.OpenStorageDownloadPlan(ctx, target, plan, tenantID, credential, human)
	if err != nil {
		return err
	}
	defer reader.Close()
	_, err = io.Copy(writer, reader)
	return err
}

func (s *MetadataService) OpenStorageDownloadPlan(ctx context.Context, target *StorageDataItem, plan *models.DownloadPlan, tenantID *uint, credential string, human bool) (io.ReadCloser, error) {
	if plan == nil {
		return nil, ErrDownloadNotSupported
	}
	if plan.Kind == models.DownloadKindBundle && plan.DirectoryRoot == nil {
		if _, err := downloadBundleNames(plan.Refs); err != nil {
			return nil, err
		}
	}
	read, err := s.prepareStorageRead(ctx, target, tenantID, credential, human, plan)
	if err != nil {
		return nil, err
	}
	if plan.DirectoryRoot != nil {
		return s.openDirectoryDownload(ctx, read, plan)
	}
	if plan.Kind == models.DownloadKindBundle {
		entries, err := s.openDownloadBundleEntries(ctx, read, plan)
		if err != nil {
			return nil, err
		}
		reader, writer := io.Pipe()
		go func() {
			err := writeDownloadBundle(entries, writer)
			_ = writer.CloseWithError(err)
		}()
		return reader, nil
	}
	if plan.Kind != models.DownloadKindStream || len(plan.Refs) == 0 {
		return nil, ErrDownloadNotSupported
	}
	return s.openDownloadRef(ctx, read, plan.Refs[0])
}

type downloadBundleEntry struct {
	name   string
	reader io.ReadCloser
}

func (s *MetadataService) openDownloadBundleEntries(ctx context.Context, read *storageRead, plan *models.DownloadPlan) ([]downloadBundleEntry, error) {
	names, err := downloadBundleNames(plan.Refs)
	if err != nil {
		return nil, err
	}
	entries := make([]downloadBundleEntry, 0, len(plan.Refs))
	for index, ref := range plan.Refs {
		reader, err := s.openDownloadRef(ctx, read, ref)
		if err != nil {
			if ref.Required {
				closeDownloadBundleEntries(entries)
				return nil, err
			}
			continue
		}
		entries = append(entries, downloadBundleEntry{
			name:   names[index],
			reader: reader,
		})
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: no readable refs for bundle", ErrDownloadNotSupported)
	}
	return entries, nil
}

func (s *MetadataService) openDownloadRef(ctx context.Context, read *storageRead, ref models.DownloadRef) (io.ReadCloser, error) {
	reader, _, _, _, err := read.stream(ctx, ref.StorageRef, "")
	return reader, err
}

func writeDownloadBundle(entries []downloadBundleEntry, writer io.Writer) error {
	zipWriter := zip.NewWriter(writer)
	defer zipWriter.Close()

	for _, ref := range entries {
		entry, err := zipWriter.Create(ref.name)
		if err != nil {
			closeDownloadBundleEntries(entries)
			return err
		}
		_, copyErr := io.Copy(entry, ref.reader)
		closeErr := ref.reader.Close()
		if copyErr != nil {
			closeDownloadBundleEntries(entries)
			return copyErr
		}
		if closeErr != nil {
			closeDownloadBundleEntries(entries)
			return closeErr
		}
	}
	return nil
}

func closeDownloadBundleEntries(entries []downloadBundleEntry) {
	for _, entry := range entries {
		if entry.reader != nil {
			_ = entry.reader.Close()
		}
	}
}

func (s *MetadataService) downloadMetaItem(ctx context.Context, engineID uint, storageRef string, tenantID *uint) *commonModels.MetaItem {
	if s.metaClient == nil {
		return nil
	}
	metaClient := s.metaClient
	if tenantID != nil {
		metaClient = metaClient.WithTenantID(*tenantID)
	}
	item, err := metaClient.GetItemByCatalogPath(ctx, engineID, storageRef)
	if err == nil && item != nil {
		return item
	}
	return nil
}

func downloadRefsFromDescriptor(descriptor dataitem.ItemDescriptor) []models.DownloadRef {
	if len(descriptor.Refs) == 0 {
		return nil
	}
	refs := make([]models.DownloadRef, 0, len(descriptor.Refs))
	for _, itemRef := range descriptor.Refs {
		storageRef := strings.Trim(itemRef.Path, "/")
		if storageRef == "" {
			continue
		}
		refs = append(refs, models.DownloadRef{
			StorageRef: storageRef,
			Role:       strings.TrimSpace(itemRef.Role),
			Required:   itemRef.Required,
			Primary:    itemRef.Primary,
			FileName:   path.Base(storageRef),
		})
	}
	return refs
}

func storageRefRequiresMetaRefs(storageRef string) bool {
	formatType := format.DetectFormat(storageRef, nil)
	if formatType == "" || formatType == format.FormatUnknown {
		return false
	}
	descriptor, ok := format.GetFormatDescriptor(formatType)
	return ok && format.HasLayout(descriptor.Layouts, format.LayoutMulti)
}

func downloadItemDescriptor(item *commonModels.MetaItem) dataitem.ItemDescriptor {
	if item == nil {
		return dataitem.ItemDescriptor{}
	}
	return dataitem.DescriptorFromAttributes(item.Attributes)
}

func normalizeDownloadRefs(engineType, primaryStorageRef string, refs []models.DownloadRef) []models.DownloadRef {
	primaryStorageRef = strings.Trim(primaryStorageRef, "/")
	result := make([]models.DownloadRef, 0, len(refs))
	for _, ref := range refs {
		storageRef := strings.Trim(ref.StorageRef, "/")
		if storageRef == "" {
			continue
		}
		if resourceutil.ItemTermMatches(engineType, plugin.EngineCatalogTermObject) {
			storageRef = normalizeObjectDownloadRef(primaryStorageRef, storageRef)
		}
		ref.StorageRef = storageRef
		if ref.FileName == "" {
			ref.FileName = path.Base(storageRef)
		}
		result = append(result, ref)
	}
	return result
}

func validateDownloadPlanRefs(refs []models.DownloadRef) error {
	if len(refs) == 0 {
		return fmt.Errorf("%w: download refs are empty", ErrDownloadNotSupported)
	}
	if len(refs) == 1 {
		return nil
	}
	primaryCount := 0
	for _, ref := range refs {
		if ref.Primary {
			primaryCount++
		}
	}
	if primaryCount != 1 {
		return fmt.Errorf("%w: multi item requires exactly one primary ref", ErrDownloadNotSupported)
	}
	return nil
}

func normalizeObjectDownloadRef(primaryStorageRef, ref string) string {
	ref = strings.Trim(ref, "/")
	parts := strings.SplitN(primaryStorageRef, "/", 2)
	if len(parts) != 2 || strings.HasPrefix(ref, parts[0]+"/") {
		return ref
	}
	if strings.Contains(ref, "/") {
		return strings.Trim(parts[0], "/") + "/" + ref
	}
	dir := path.Dir(parts[1])
	if dir == "." || dir == "/" {
		return strings.Trim(parts[0], "/") + "/" + ref
	}
	return strings.Trim(parts[0], "/") + "/" + strings.Trim(dir, "/") + "/" + ref
}

func validateDownloadRefs(engineType string, engineID uint, refs []models.DownloadRef) error {
	for _, ref := range refs {
		if _, _, err := streamStorageRefPath(engineType, engineID, ref.StorageRef); err != nil {
			if ref.Required {
				return err
			}
		}
	}
	return nil
}

func bundleFileName(storageRef string, descriptor dataitem.ItemDescriptor) string {
	base := strings.TrimSuffix(path.Base(storageRef), path.Ext(storageRef))
	formatName := descriptor.Format
	if formatName != "" && !strings.Contains(strings.ToLower(base), strings.ToLower(formatName)) {
		base = base + "." + formatName
	}
	if base == "" {
		base = "download"
	}
	return base + ".zip"
}

func parseStorageRange(rangeHeader string, size int64) (plugin.ReadOptions, int64, string, error) {
	if strings.TrimSpace(rangeHeader) == "" {
		return plugin.ReadOptions{}, size, "", nil
	}
	if size <= 0 {
		return plugin.ReadOptions{}, 0, "", fmt.Errorf("%w: empty content", ErrInvalidRange)
	}

	rangeHeader = strings.TrimSpace(rangeHeader)
	if !strings.HasPrefix(rangeHeader, "bytes=") {
		return plugin.ReadOptions{}, 0, "", fmt.Errorf("%w: unsupported range unit", ErrInvalidRange)
	}
	spec := strings.TrimSpace(strings.TrimPrefix(rangeHeader, "bytes="))
	if spec == "" || strings.Contains(spec, ",") {
		return plugin.ReadOptions{}, 0, "", fmt.Errorf("%w: unsupported range spec", ErrInvalidRange)
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return plugin.ReadOptions{}, 0, "", fmt.Errorf("%w: malformed range", ErrInvalidRange)
	}

	startText := strings.TrimSpace(parts[0])
	endText := strings.TrimSpace(parts[1])
	if startText == "" && endText == "" {
		return plugin.ReadOptions{}, 0, "", fmt.Errorf("%w: malformed range", ErrInvalidRange)
	}

	var start, end int64
	if startText == "" {
		suffixLength, err := strconv.ParseInt(endText, 10, 64)
		if err != nil || suffixLength <= 0 {
			return plugin.ReadOptions{}, 0, "", fmt.Errorf("%w: invalid suffix length", ErrInvalidRange)
		}
		if suffixLength >= size {
			start = 0
		} else {
			start = size - suffixLength
		}
		end = size - 1
	} else {
		parsedStart, err := strconv.ParseInt(startText, 10, 64)
		if err != nil || parsedStart < 0 {
			return plugin.ReadOptions{}, 0, "", fmt.Errorf("%w: invalid start", ErrInvalidRange)
		}
		start = parsedStart
		if endText == "" {
			end = size - 1
		} else {
			parsedEnd, err := strconv.ParseInt(endText, 10, 64)
			if err != nil || parsedEnd < 0 {
				return plugin.ReadOptions{}, 0, "", fmt.Errorf("%w: invalid end", ErrInvalidRange)
			}
			end = parsedEnd
		}
	}

	if start >= size || start > end {
		return plugin.ReadOptions{}, 0, "", fmt.Errorf("%w: unsatisfiable range", ErrInvalidRange)
	}
	if end >= size {
		end = size - 1
	}

	length := end - start + 1
	contentRange := fmt.Sprintf("bytes %d-%d/%d", start, end, size)
	return plugin.ReadOptions{Offset: start, Length: length}, length, contentRange, nil
}

func streamStorageRefPath(engineType string, engineID uint, storageRef string) (plugin.EngineCatalogPath, string, error) {
	storageRef = strings.Trim(strings.ReplaceAll(storageRef, "\\", "/"), "/")
	if storageRef == "" {
		return plugin.EngineCatalogPath{}, "", fmt.Errorf("storage ref is empty")
	}
	for _, segment := range strings.Split(storageRef, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsRune(segment, '\x00') {
			return plugin.EngineCatalogPath{}, "", fmt.Errorf("invalid storage ref: %s", storageRef)
		}
	}
	if resourceutil.ItemTermMatches(engineType, plugin.EngineCatalogTermObject) {
		parts := strings.SplitN(storageRef, "/", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return plugin.EngineCatalogPath{}, "", fmt.Errorf("invalid storage ref for object catalog: %s", storageRef)
		}
		return plugin.ObjectItemPath(engineID, parts[0], parts[1]), storageRef, nil
	}
	if resourceutil.ItemTermMatches(engineType, plugin.EngineCatalogTermFile) {
		return plugin.FileItemPath(engineID, storageRef), storageRef, nil
	}
	return plugin.EngineCatalogPath{}, "", fmt.Errorf("resource type %s does not support storage streaming", engineType)
}

func streamEngineCatalogFacts(ctx context.Context, factsProvider plugin.EngineCatalogFactsProvider, connInfo plugin.ConnectionInfo, itemPath plugin.EngineCatalogPath, fallbackPath string) (*plugin.StorageObjectFacts, error) {
	if factsProvider == nil {
		return &plugin.StorageObjectFacts{Name: path.Base(fallbackPath), Path: fallbackPath}, nil
	}
	item, err := factsProvider.DescribeEngineCatalogFacts(ctx, connInfo, itemPath, plugin.EngineCatalogFactsOptions{})
	if err != nil {
		return nil, err
	}
	return resourceutil.EngineCatalogFactsToStorageObjectFacts(item, fallbackPath), nil
}

func storagePrimaryRole(descriptor dataitem.ItemDescriptor) string {
	if descriptor.DataType == datatype.Model3D {
		return "model"
	}
	return "main"
}
