package preview

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/objectcontent"
	"github.com/addp/manager/internal/repository"
	"github.com/addp/manager/internal/resourceutil"
)

// fileCatalogPreviewProvider 文件系统类存储引擎预览插件（NFS/对象存储等）
// 使用 EngineCatalogProvider / EngineCatalogFactsProvider / ContentReadableProvider 读取，不依赖具体客户端。
type fileCatalogPreviewProvider struct {
	metadataRepo *repository.MetadataRepository
	content      *objectcontent.ObjectContentRegistry
}

func NewFileCatalogPreviewProvider(metadataRepo *repository.MetadataRepository, content *objectcontent.ObjectContentRegistry) PreviewProvider {
	return &fileCatalogPreviewProvider{
		metadataRepo: metadataRepo,
		content:      content,
	}
}

func (p *fileCatalogPreviewProvider) Name() string { return "builtin:file-catalog" }

func (p *fileCatalogPreviewProvider) Preview(ctx context.Context, req *PreviewRequest) (*models.TablePreview, error) {
	engine := req.Engine
	// schema = locator path[0]，table = locator path[1:] 的 join
	// NFS 物理路径 = "/" + schema + "/" + table（schema 为空时返回 "/"）
	rootName := req.Schema
	filePath := req.Table

	fullPath := nfsPhysicalPath(rootName, filePath)

	pl, err := plugin.Get(engine.EngineType)
	if err != nil {
		return nil, fmt.Errorf("unsupported engine type: %s", engine.EngineType)
	}
	catalogProvider, _ := pl.(plugin.EngineCatalogProvider)
	factsProvider, _ := pl.(plugin.EngineCatalogFactsProvider)
	contentReader, _ := pl.(plugin.ContentReadableProvider)
	if catalogProvider == nil {
		return nil, fmt.Errorf("engine %s does not implement EngineCatalogProvider", engine.EngineType)
	}

	connInfo := plugin.ConnectionInfo(engine.ConnectionInfo)

	displayPath := fullPath
	if displayPath == "" {
		displayPath = rootName
	}

	preview := &models.TablePreview{
		Mode:     PreviewModeObject,
		Page:     1,
		PageSize: 1,
		Columns:  []string{},
		Rows:     []map[string]interface{}{},
		Object: &models.ObjectPreview{
			Bucket:     rootName,
			Path:       displayPath,
			NodeType:   "object",
			EngineID:   engine.ID,
			Attributes: models.JSONMap(req.Attributes),
		},
		GeometryColumns: []string{},
	}
	// A whole container is a directory-backed DataItem, not a regular file.
	// Its parent preview consumes committed metadata only; child reads have
	// their own runtime path and must not fall through to a directory listing.
	if applyWholeContainerPreview(req, preview.Object) {
		return preview, nil
	}

	// 目录预览：路径以 / 结尾，或 NodeType 表明是目录类节点。
	// 根目录下的文件会被转换成 schema="" + table="file"，fullPath 为
	// "/file" 且 filePath 为空，不能因此误判为根目录。
	isDirNode := req.NodeType == "prefix" || req.NodeType == "directory" || req.NodeType == "bucket" || req.NodeType == "dir" || req.NodeType == "root"
	if isDirectoryPath(fullPath) || isDirNode {
		if applyS3MScenePreview(req.Attributes, preview.Object, req.Locator, engine.ID, rootName, fullPath) {
			return preview, nil
		}
		if applyOSGBScenePreviewPrompt(req.Attributes, preview.Object) {
			return preview, nil
		}
		return p.previewDirectory(ctx, catalogProvider, connInfo, engine, rootName, fullPath, preview)
	}
	if strings.TrimSpace(req.ScopePath) != "" && applyOSGBScenePreviewPrompt(req.Attributes, preview.Object) {
		preview.Object.Path = strings.Trim(req.ScopePath, "/")
		preview.Object.NodeType = "directory"
		preview.Object.ContentType = "application/x-directory"
		return preview, nil
	}

	// 文件预览
	return p.previewFile(ctx, factsProvider, contentReader, connInfo, engine, rootName, fullPath, preview, req)
}

func (p *fileCatalogPreviewProvider) previewDirectory(
	ctx context.Context,
	catalogProvider plugin.EngineCatalogProvider,
	connInfo plugin.ConnectionInfo,
	engine *commonModels.Engine,
	rootName, dirPath string,
	preview *models.TablePreview,
) (*models.TablePreview, error) {
	ctxTimeout, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	preview.Mode = PreviewModeNode
	preview.Object.NodeType = "directory"
	preview.Object.ContentType = "application/x-directory"

	children, err := listFileCatalogPreviewChildren(ctxTimeout, catalogProvider, connInfo, engine, dirPath)
	if err != nil {
		return nil, fmt.Errorf("failed to list directory via catalog: %w", err)
	}
	preview.Object.Children = children
	preview.Object.ObjectCount = int64(len(children))
	return preview, nil
}

func (p *fileCatalogPreviewProvider) previewFile(
	ctx context.Context,
	factsProvider plugin.EngineCatalogFactsProvider,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	engine *commonModels.Engine,
	rootName, filePath string,
	preview *models.TablePreview,
	req *PreviewRequest,
) (*models.TablePreview, error) {
	ctxTimeout, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	targetPath := fileCatalogTargetPath(req, engine.ID, filePath)
	meta, err := getFileCatalogPreviewStorageFacts(ctxTimeout, factsProvider, connInfo, targetPath, filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to stat file: %w", err)
	}

	preview.Object.SizeBytes = meta.Size
	preview.Object.StorageRef = filePath
	if !meta.ModifiedAt.IsZero() {
		mod := meta.ModifiedAt
		preview.Object.LastModified = &mod
	}

	rawContentType := meta.ContentType
	canonicalContentType := objectcontent.InferContentType(filePath, rawContentType)
	preview.Object.ContentType = canonicalContentType
	dir, name := splitFSPath(filePath)
	if content := containerPreviewContentFromMetaAttributes(preview.Object.Attributes, meta.Size, dir, name); content != nil {
		preview.Object.Content = content
		return preview, nil
	}

	if p.content != nil {
		contentPath := filePath
		contentFormat := normalizeObjectContentRequestFormat(resourceutil.StringAttribute(preview.Object.Attributes, "format"))
		if format.NormalizeFormat(contentFormat) == format.Format3DTiles {
			contentPath = threeDTilesManifestObjectPath(rootName, filePath, preview.Object.Attributes)
			canonicalContentType = "application/vnd.ogc.3dtiles+json"
			preview.Object.ContentType = canonicalContentType
			preview.Object.StorageRef = contentPath
		}
		dir, name := splitFSPath(contentPath)
		contentReq := &objectcontent.ObjectContentRequest{
			Locator:     req.Locator,
			Bucket:      rootName,
			Path:        dir,
			Name:        name,
			Format:      contentFormat,
			Extension:   defaultExtension(contentPath),
			ContentType: canonicalContentType,
			Size:        meta.Size,
			Attributes:  preview.Object.Attributes,
		}
		if format.NormalizeFormat(contentFormat) == format.FormatPMTiles {
			contentReq.PreviewURL = buildPMTilesTileURL(req.Locator)
			preview.Object.URL = contentReq.PreviewURL
		} else if url := buildFileStorageStreamURL(req.Locator, engine.ID, contentPath); url != "" {
			contentReq.PreviewURL = url
			preview.Object.URL = url
		}
		handler := p.content.Resolve(contentReq)
		if handler != nil {
			if streamHandler, ok := handler.(objectcontent.StreamableContentHandler); ok {
				streamer := func() (io.ReadCloser, error) {
					return openFileCatalogContentAtPath(ctxTimeout, contentReader, connInfo, targetPath)
				}
				content, truncated, err := streamHandler.HandleStream(ctx, contentReq, streamer)
				if err != nil {
					return nil, err
				}
				if content != nil {
					preview.Object.Content = content
					if truncated || content.Truncated {
						preview.Object.Truncated = true
						preview.Object.Content.Truncated = true
					}
				}
			} else {
				fetcher := func(limit int64) ([]byte, bool, error) {
					if limit <= 0 {
						limit = maxTextPreviewBytes
					}
					rc, err := openFileCatalogContentAtPath(ctxTimeout, contentReader, connInfo, targetPath)
					if err != nil {
						return nil, false, err
					}
					defer rc.Close()
					return readObjectWithLimit(rc, limit)
				}
				content, truncated, err := handler.Handle(ctx, contentReq, fetcher)
				if err != nil {
					return nil, err
				}
				if content != nil {
					preview.Object.Content = content
					if truncated || content.Truncated {
						preview.Object.Truncated = true
						preview.Object.Content.Truncated = true
					}
				}
			}
		}
	}

	return preview, nil
}

func buildFileStorageStreamURL(locator string, engineID uint, storageRef string) string {
	locator, _ = verifiedStorageItemLocator(locator, engineID)
	storageRef = strings.Trim(storageRef, "/")
	if locator == "" || engineID == 0 || storageRef == "" {
		return ""
	}
	values := url.Values{}
	values.Set("locator", locator)
	values.Set("storage_ref", storageRef)
	return "/api/v1/manager/storage-stream?" + values.Encode()
}

func buildStorageAssetURL(locator string, engineID uint, storageRef string) string {
	_, loc := verifiedStorageItemLocator(locator, engineID)
	storageRef = strings.Trim(strings.ReplaceAll(storageRef, "\\", "/"), "/")
	if loc == nil || storageRef == "" {
		return ""
	}
	parts := strings.Split(storageRef, "/")
	for index, part := range parts {
		parts[index] = url.PathEscape(part)
	}
	return "/api/v1/manager/storage-assets/" + strconv.FormatUint(uint64(engineID), 10) + "/items/" + strconv.FormatUint(uint64(*loc.ItemID), 10) + "/" + strings.Join(parts, "/")
}

func verifiedStorageItemLocator(locator string, engineID uint) (string, *resourcetree.ResourceLocator) {
	locator = strings.TrimSpace(locator)
	loc, err := resourcetree.ParseURI(locator)
	if err != nil || loc == nil || loc.EngineID != engineID || loc.ItemID == nil || *loc.ItemID == 0 || !isContentFileItemType(string(loc.Type)) {
		return "", nil
	}
	return locator, loc
}

func openFileCatalogContent(ctx context.Context, contentReader plugin.ContentReadableProvider, connInfo plugin.ConnectionInfo, engineID uint, path string) (io.ReadCloser, error) {
	return openFileCatalogContentAtPath(ctx, contentReader, connInfo, plugin.FileItemPath(engineID, path))
}

func openFileCatalogContentAtPath(ctx context.Context, contentReader plugin.ContentReadableProvider, connInfo plugin.ConnectionInfo, target plugin.EngineCatalogPath) (io.ReadCloser, error) {
	if contentReader != nil {
		return contentReader.OpenContent(ctx, connInfo, target, plugin.ReadOptions{})
	}
	return nil, fs.ErrNotExist
}

func listFileCatalogPreviewChildren(ctx context.Context, catalogProvider plugin.EngineCatalogProvider, connInfo plugin.ConnectionInfo, engine *commonModels.Engine, dirPath string) ([]models.ObjectPreviewChild, error) {
	nodes, err := catalogProvider.ListChildren(ctx, connInfo, plugin.FileDirectoryPath(engine.ID, dirPath), plugin.ListOptions{})
	if err != nil {
		return nil, err
	}
	children := make([]models.ObjectPreviewChild, 0, len(nodes))
	for _, node := range nodes {
		childType := "object"
		contentType := catalogEntryContentType(node)
		if node.Role == plugin.EngineCatalogRoleBranch {
			childType = "prefix"
			contentType = "application/x-directory"
		}
		children = append(children, models.ObjectPreviewChild{
			Name:        node.Name,
			Path:        resourceutil.NodePhysicalPath(node),
			Type:        childType,
			SizeBytes:   catalogEntrySizeBytes(node),
			ContentType: contentType,
		})
	}
	return children, nil
}

func getFileCatalogPreviewStorageFacts(ctx context.Context, factsProvider plugin.EngineCatalogFactsProvider, connInfo plugin.ConnectionInfo, target plugin.EngineCatalogPath, fallbackPath string) (*plugin.StorageObjectFacts, error) {
	if factsProvider == nil {
		return nil, fs.ErrNotExist
	}
	item, err := factsProvider.DescribeEngineCatalogFacts(ctx, connInfo, target, plugin.EngineCatalogFactsOptions{})
	if err != nil {
		return nil, err
	}
	return resourceutil.EngineCatalogFactsToStorageObjectFacts(item, fallbackPath), nil
}

// fileCatalogTargetPath keeps provider-specific service catalog segments such
// as Git repository and ref kinds. The generic FileItemPath loses those
// segments and points the provider at a different resource.
func fileCatalogTargetPath(req *PreviewRequest, engineID uint, fallbackPath string) plugin.EngineCatalogPath {
	if req != nil && req.ProviderPath.EngineID == engineID && req.ProviderPath.Version == plugin.EngineCatalogPathVersion && len(req.ProviderPath.Segments) > 1 {
		root := req.ProviderPath.Segments[0]
		leaf := req.ProviderPath.Segments[len(req.ProviderPath.Segments)-1]
		if root.Term == plugin.EngineCatalogTermService && leaf.Term == plugin.EngineCatalogTermFile && leaf.Kind == plugin.EngineCatalogKindFile {
			return req.ProviderPath
		}
	}
	return plugin.FileItemPath(engineID, fallbackPath)
}

// nfsPhysicalPath 将 locator 的 schema/table 转换为 NFS 绝对路径
// schema = locator path[0]，table = locator path[1:] 的 join
// 转换规则：NFS物理路径 = "/" + schema + "/" + table
func nfsPhysicalPath(schema, table string) string {
	if schema == "" && table == "" {
		return "/"
	}
	if schema == "" {
		// 根目录下的文件：table 就是文件名
		return "/" + table
	}
	if table == "" {
		return "/" + schema
	}
	return "/" + schema + "/" + table
}

// isDirectoryPath 判断路径是否为目录（以 / 结尾或为空）
func isDirectoryPath(path string) bool {
	return path == "" || strings.HasSuffix(path, "/")
}

// splitFSPath 将文件路径拆分为目录和文件名
func splitFSPath(path string) (dir, name string) {
	path = strings.TrimSuffix(path, "/")
	idx := strings.LastIndex(path, "/")
	if idx < 0 {
		return "/", path
	}
	return path[:idx+1], path[idx+1:]
}
