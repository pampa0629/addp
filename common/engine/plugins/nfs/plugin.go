package nfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/mimetype"
	gonfs "github.com/vmware/go-nfs-client/nfs"
)

// NFSPlugin NFS 文件系统存储引擎插件
type NFSPlugin struct{}

type limitedReadCloser struct {
	io.Reader
	closer io.Closer
}

func (r *limitedReadCloser) Close() error {
	if r == nil || r.closer == nil {
		return nil
	}
	return r.closer.Close()
}

type nfsFileReadCloser struct {
	io.ReadCloser
	mu      *sync.Mutex
	size    int64
	closed  bool
	readSet *plugin.QueryReadSet
}

// ReadSet describes the bound source, not byte consumption or current access.
// The immutable proof survives Close; untyped/internal readers have no proof.
func (r *nfsFileReadCloser) ReadSet(context.Context) (*plugin.QueryReadSet, error) {
	if r == nil || r.readSet == nil {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	return r.readSet.Clone(), nil
}

func (r *nfsFileReadCloser) Read(p []byte) (int, error) {
	if r == nil || r.ReadCloser == nil {
		return 0, io.ErrClosedPipe
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	return r.ReadCloser.Read(p)
}

// ReadAt reuses the opened NFS handle and preserves the sequential cursor.
// The pooled transport is shared, so the seek/read/restore sequence is atomic.
func (r *nfsFileReadCloser) ReadAt(p []byte, offset int64) (n int, err error) {
	if r == nil || r.ReadCloser == nil {
		return 0, io.ErrClosedPipe
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	if offset < 0 {
		return 0, fmt.Errorf("range read offset cannot be negative")
	}
	if len(p) == 0 {
		return 0, nil
	}
	seeker, ok := r.ReadCloser.(io.Seeker)
	if !ok {
		return 0, fmt.Errorf("NFS file reader does not support seek")
	}
	current, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	defer func() {
		_, restoreErr := seeker.Seek(current, io.SeekStart)
		if restoreErr != nil {
			err = errors.Join(err, restoreErr)
		}
	}()
	if _, err = seeker.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	n, err = io.ReadFull(r.ReadCloser, p)
	if err == io.ErrUnexpectedEOF {
		err = io.EOF
	}
	return n, err
}

func (r *nfsFileReadCloser) Close() error {
	if r == nil || r.ReadCloser == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// gonfs.File.Close only sends COMMIT for previous writes. Read handles
	// own no transport; the pooled Target owns the shared connection.
	r.closed = true
	return nil
}

func (r *nfsFileReadCloser) Seek(offset int64, whence int) (int64, error) {
	if r == nil || r.ReadCloser == nil {
		return 0, io.ErrClosedPipe
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	seeker, ok := r.ReadCloser.(io.Seeker)
	if !ok {
		return 0, fmt.Errorf("NFS file reader does not support seek")
	}
	target := offset
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		current, err := seeker.Seek(0, io.SeekCurrent)
		if err != nil {
			return 0, err
		}
		target = current + offset
	case io.SeekEnd:
		if r.size < 0 {
			return 0, fmt.Errorf("NFS file size is unavailable")
		}
		target = r.size + offset
	default:
		return 0, fmt.Errorf("invalid seek whence: %d", whence)
	}
	if target < 0 {
		return 0, fmt.Errorf("negative seek offset: %d", target)
	}
	return seeker.Seek(target, io.SeekStart)
}

func init() {
	plugin.Register(&NFSPlugin{})
}

func (p *NFSPlugin) Type() string         { return "nfs" }
func (p *NFSPlugin) DisplayName() string  { return "NFS 文件系统" }
func (p *NFSPlugin) EngineOrigin() string { return "general" }
func (p *NFSPlugin) DefaultPort() int     { return p.ConnectionSpec().DefaultPortValue() }

func (p *NFSPlugin) ConnectionSpec() plugin.ConnectionSpec {
	spec := plugin.NewConnectionSpec(
		plugin.ConnectionFieldSpec{Key: "server", LabelKey: "storageEngine.nfsServer", Input: plugin.ConnectionFieldText, Required: true, Identity: true, Placeholder: "192.168.1.100"},
		plugin.ConnectionFieldSpec{Key: "export_path", LabelKey: "storageEngine.nfsExportPath", Input: plugin.ConnectionFieldText, Required: true, Identity: true, Default: "/exports/data", Placeholder: "/exports/data"},
		plugin.ConnectionFieldSpec{Key: publicationStagingKey, LabelKey: "storageEngine.nfsPublicationStagingPath", HintKey: "storageEngine.hints.nfsPublicationStaging", Input: plugin.ConnectionFieldText},
		plugin.ConnectionFieldSpec{Key: "access_mode", LabelKey: "storageEngine.nfsAccessMode", Input: plugin.ConnectionFieldSelect, Default: "rw", Options: []plugin.ConnectionFieldOption{
			{Value: "rw", LabelKey: "storageEngine.nfsAccessModeRw"}, {Value: "ro", LabelKey: "storageEngine.nfsAccessModeRo"},
		}},
		plugin.ConnectionFieldSpec{Key: "nfs_version", LabelKey: "storageEngine.nfsVersion", Input: plugin.ConnectionFieldSelect, Default: "3", HintKey: "storageEngine.hints.nfs", Options: []plugin.ConnectionFieldOption{
			{Value: "3", Label: "NFSv3"}, {Value: "4", Label: "NFSv4"},
		}},
	)
	spec.DefaultPort = 2049
	return spec
}

func (p *NFSPlugin) RequiredFields() []string {
	return p.ConnectionSpec().RequiredFields()
}

func (p *NFSPlugin) SensitiveFields() []string {
	return p.ConnectionSpec().SensitiveFields()
}

func (p *NFSPlugin) ConnectionIdentityFields() []string {
	return p.ConnectionSpec().IdentityFields()
}

func (p *NFSPlugin) Capabilities() plugin.EngineCapabilities {
	caps := plugin.NewFileCapabilities(p.Type())
	caps.Storage.Store.NewFilePublication = true
	return caps
}

func (p *NFSPlugin) StoreSemantics() plugin.StoreSemantics {
	capabilities := p.Capabilities()
	return plugin.StoreSemantics{
		Semantics:    capabilities.Storage.Semantics,
		NotSupported: capabilities.Storage.NotSupported,
	}
}

func (p *NFSPlugin) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	return plugin.FileCatalogModel()
}

func (p *NFSPlugin) fileCatalogCallbacks() plugin.FileCatalogCallbacks {
	return plugin.FileCatalogCallbacks{
		ListDirectoryFunc:       p.listDirectory,
		GetFileStorageFactsFunc: p.getStorageObjectFacts,
	}
}

func (p *NFSPlugin) ListChildren(ctx context.Context, connInfo plugin.ConnectionInfo, parent plugin.EngineCatalogPath, opts plugin.ListOptions) ([]plugin.EngineCatalogEntry, error) {
	if err := allowPublicNFSPath(connInfo, parent.StringPath()); err != nil {
		return nil, err
	}
	return plugin.ListFileCatalogChildren(ctx, p.fileCatalogCallbacks(), connInfo, parent.EngineID, parent, opts)
}

func (p *NFSPlugin) HasDirectoryMarker(ctx context.Context, info plugin.ConnectionInfo, marker plugin.EngineCatalogPath) (bool, error) {
	if err := plugin.ValidateDirectoryMarker(marker, false); err != nil {
		return false, err
	}
	if err := allowPublicNFSPath(info, marker.StringPath()); err != nil {
		return false, err
	}
	server, exportPath, err := p.parseConnInfo(info)
	if err != nil {
		return false, err
	}
	entry, err := getOrCreateMount(server, exportPath)
	if err != nil {
		return false, err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	return hasNFSDirectoryMarker(ctx, entry.reader, marker)
}

func hasNFSDirectoryMarker(ctx context.Context, reader nfsReadProtocol, marker plugin.EngineCatalogPath) (bool, error) {
	parent := marker
	parent.Segments = parent.Segments[:len(parent.Segments)-1]
	_, handle, err := resolveNFSRead(ctx, reader, parent.StringPath(), gonfs.NF3Dir)
	if err != nil {
		return false, err
	}
	attr, _, err := reader.LookupAt(handle, marker.Segments[len(marker.Segments)-1].Name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if attr == nil || (attr.Type != gonfs.NF3Dir && attr.Type != gonfs.NF3Reg) {
		return false, fmt.Errorf("unsupported NFS marker type")
	}
	return attr.Type == gonfs.NF3Dir, nil
}

func (p *NFSPlugin) ResolvePath(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
	if err := allowPublicNFSPath(connInfo, path.StringPath()); err != nil {
		return nil, err
	}
	return plugin.ResolveFileCatalogPath(ctx, p.fileCatalogCallbacks(), connInfo, path.EngineID, path)
}

func (p *NFSPlugin) DescribeEngineCatalogFacts(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	if err := allowPublicNFSPath(connInfo, path.StringPath()); err != nil {
		return nil, err
	}
	return plugin.DescribeFileCatalogFacts(ctx, p.fileCatalogCallbacks(), connInfo, path.EngineID, path)
}

func (p *NFSPlugin) OpenContent(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.ReadOptions) (io.ReadCloser, error) {
	// Freeze before any connection/LOOKUP callback can mutate caller-owned
	// segments. A missing proof must not turn an ordinary read into a new route.
	readSet, proofErr := plugin.NewQueryReadSet(path)
	if proofErr == nil {
		path = readSet.Paths[0]
	}
	filePath, err := plugin.RequireFileLeafPath(path)
	if err != nil {
		return nil, err
	}
	if proofErr != nil || !reflect.DeepEqual(path, plugin.FileItemPath(path.EngineID, filePath)) {
		readSet = nil
	}
	reader, err := p.readFile(ctx, connInfo, filePath)
	if err != nil {
		return nil, err
	}
	reader.readSet = readSet
	return reader, nil
}

func (p *NFSPlugin) OpenRange(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.ReadOptions) (io.ReadCloser, error) {
	if opts.Offset < 0 {
		return nil, fmt.Errorf("range read offset cannot be negative")
	}
	if opts.Length <= 0 {
		return nil, fmt.Errorf("range read requires positive length")
	}
	filePath, err := plugin.RequireFileLeafPath(path)
	if err != nil {
		return nil, err
	}
	return p.readFileRange(ctx, connInfo, filePath, opts)
}

func (p *NFSPlugin) CreateContent(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.WriteOptions) (io.WriteCloser, error) {
	filePath, err := plugin.RequireFileLeafPath(path)
	if err != nil {
		return nil, err
	}
	writer, err := p.openFileForWrite(ctx, connInfo, filePath, opts.Overwrite)
	if err != nil {
		return nil, err
	}
	committed, ok := writer.(*committedNFSWriter)
	if !ok {
		_ = writer.Close()
		return nil, errors.New("NFS committed writer unavailable")
	}
	committed.target = path
	return committed, nil
}

func (p *NFSPlugin) DeleteResource(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath) error {
	filePath, err := plugin.RequireFileLeafPath(path)
	if err != nil {
		return err
	}
	return p.deleteFile(ctx, connInfo, filePath)
}

func (p *NFSPlugin) ValidateConnectionInfo(connInfo plugin.ConnectionInfo) error {
	if _, err := publicationStagingPath(connInfo); err != nil {
		return err
	}
	return plugin.ValidateRequiredFields(connInfo, p.RequiredFields())
}

// TestConnection 通过 listRoots 验证连通性
func (p *NFSPlugin) TestConnection(ctx context.Context, connInfo plugin.ConnectionInfo) error {
	server, exportPath, err := p.parseConnInfo(connInfo)
	if err != nil {
		return err
	}
	_, err = getOrCreateMount(server, exportPath)
	if err != nil {
		invalidatePool(server, exportPath)
		return fmt.Errorf("NFS connection failed: %w", err)
	}
	return err
}

// listDirectory 列出目录内容（非递归）
func (p *NFSPlugin) listDirectory(ctx context.Context, connInfo plugin.ConnectionInfo, parent plugin.EngineCatalogPath) ([]plugin.EngineCatalogEntry, error) {
	server, exportPath, err := p.parseConnInfo(connInfo)
	if err != nil {
		return nil, err
	}

	entry, err := getOrCreateMount(server, exportPath)
	if err != nil {
		invalidatePool(server, exportPath)
		return nil, fmt.Errorf("NFS connection failed: %w", err)
	}

	// 规范化路径
	dirPath := parent.StringPath()

	entry.mu.Lock()
	_, handle, err := resolveNFSRead(ctx, entry.reader, dirPath, gonfs.NF3Dir)
	var entries []*gonfs.EntryPlus
	if err == nil {
		entries, err = entry.reader.ListHandle(ctx, handle)
	}
	entry.mu.Unlock()
	if err != nil {
		invalidatePool(server, exportPath)
		return nil, fmt.Errorf("failed to list directory %s: %w", dirPath, err)
	}

	var nodes []plugin.EngineCatalogEntry

	for _, entry := range entries {
		name := entry.FileName
		if !validNFSReadName(name) || !entry.Attr.IsSet || (entry.Attr.Attr.Type != gonfs.NF3Reg && entry.Attr.Attr.Type != gonfs.NF3Dir) {
			continue
		}
		fullPath := joinPath(dirPath, name)
		if allowPublicNFSPath(connInfo, fullPath) != nil {
			continue
		}

		if entry.IsDir() {
			nodes = append(nodes, plugin.FileDirectoryCatalogEntry(parent, name, fullPath+"/"))
		} else {
			nodes = append(nodes, plugin.FileLeafCatalogEntry(parent, plugin.StorageObjectFacts{
				Name:        name,
				Path:        fullPath,
				Size:        entry.Size(),
				ModifiedAt:  entry.ModTime(),
				ContentType: inferContentType(name),
			}))
		}
	}

	return nodes, nil
}

// Opening resolves and checks every component once, then binds the exact handle.
func openNFSReadFile(ctx context.Context, target nfsReadProtocol, mu *sync.Mutex, path string) (*nfsFileReadCloser, error) {
	mu.Lock()
	defer mu.Unlock()
	info, handle, err := resolveNFSRead(ctx, target, path, gonfs.NF3Reg)
	if err != nil {
		return nil, err
	}
	return &nfsFileReadCloser{ReadCloser: &nfsHandleStream{ctx: ctx, protocol: target, handle: handle}, mu: mu, size: info.Size()}, nil
}

// readFile 流式读取文件内容
func (p *NFSPlugin) readFile(ctx context.Context, connInfo plugin.ConnectionInfo, path string) (*nfsFileReadCloser, error) {
	if err := allowPublicNFSPath(connInfo, path); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	server, exportPath, err := p.parseConnInfo(connInfo)
	if err != nil {
		return nil, err
	}

	entry, err := getOrCreateMount(server, exportPath)
	if err != nil {
		invalidatePool(server, exportPath)
		return nil, fmt.Errorf("NFS connection failed: %w", err)
	}

	filePath := path
	rc, err := openNFSReadFile(ctx, entry.reader, &entry.mu, filePath)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		invalidatePool(server, exportPath)
		return nil, fmt.Errorf("failed to open NFS file %s: %w", filePath, err)
	}
	return rc, nil
}

func (p *NFSPlugin) readFileRange(ctx context.Context, connInfo plugin.ConnectionInfo, path string, opts plugin.ReadOptions) (io.ReadCloser, error) {
	rc, err := p.readFile(ctx, connInfo, path)
	if err != nil {
		return nil, err
	}
	if _, err := rc.Seek(opts.Offset, io.SeekStart); err != nil {
		_ = rc.Close()
		return nil, fmt.Errorf("failed to seek NFS file %s to offset %d: %w", normalizePath(path), opts.Offset, err)
	}
	return &limitedReadCloser{
		Reader: io.LimitReader(rc, opts.Length),
		closer: rc,
	}, nil
}

// getStorageObjectFacts 获取存储对象事实
func (p *NFSPlugin) getStorageObjectFacts(ctx context.Context, connInfo plugin.ConnectionInfo, path string) (*plugin.StorageObjectFacts, error) {
	if err := allowPublicNFSPath(connInfo, path); err != nil {
		return nil, err
	}
	server, exportPath, err := p.parseConnInfo(connInfo)
	if err != nil {
		return nil, err
	}

	entry, err := getOrCreateMount(server, exportPath)
	if err != nil {
		invalidatePool(server, exportPath)
		return nil, fmt.Errorf("NFS connection failed: %w", err)
	}

	filePath := path
	entry.mu.Lock()
	info, _, err := resolveNFSRead(ctx, entry.reader, filePath, gonfs.NF3Reg)
	entry.mu.Unlock()
	if err != nil {
		// An exact lookup can prove a sibling absent without a transport failure.
		if !errors.Is(err, os.ErrNotExist) {
			invalidatePool(server, exportPath)
		}
		return nil, fmt.Errorf("failed to stat NFS file %s: %w", filePath, err)
	}

	return &plugin.StorageObjectFacts{
		Name:        filepath.Base(filePath),
		Path:        path,
		Size:        info.Size(),
		ModifiedAt:  info.ModTime(),
		ContentType: inferContentType(filePath),
	}, nil
}

// === 写入方法（NFS 插件专有）===

// OpenFileForWrite 打开 NFS 文件用于写入（文件不存在则创建，存在则覆盖）
func (p *NFSPlugin) OpenFileForWrite(ctx context.Context, connInfo plugin.ConnectionInfo, path string) (io.WriteCloser, error) {
	return p.openFileForWrite(ctx, connInfo, path, true)
}

func (p *NFSPlugin) openFileForWrite(ctx context.Context, connInfo plugin.ConnectionInfo, path string, overwrite bool) (io.WriteCloser, error) {
	if err := allowPublicNFSPath(connInfo, path); err != nil {
		return nil, err
	}
	server, exportPath, err := p.parseConnInfo(connInfo)
	if err != nil {
		return nil, err
	}

	entry, err := getOrCreateMount(server, exportPath)
	if err != nil {
		invalidatePool(server, exportPath)
		return nil, fmt.Errorf("NFS connection failed: %w", err)
	}

	filePath := normalizePath(path)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	parentDir := filepath.Dir(filePath)
	if parentDir != "." && parentDir != "/" {
		if err := mkdirAllLocked(entry, parentDir); err != nil {
			invalidatePool(server, exportPath)
			return nil, err
		}
	}
	protocol, ok := entry.reader.(nfsWriteProtocol)
	if !ok {
		return nil, errors.New("NFS committed writer unavailable")
	}
	return openCommittedNFSWriter(ctx, protocol, &entry.mu, strings.TrimPrefix(filePath, "/"), overwrite)
}

func (p *NFSPlugin) deleteFile(ctx context.Context, connInfo plugin.ConnectionInfo, path string) error {
	if err := allowPublicNFSPath(connInfo, path); err != nil {
		return err
	}
	server, exportPath, err := p.parseConnInfo(connInfo)
	if err != nil {
		return err
	}
	entry, err := getOrCreateMount(server, exportPath)
	if err != nil {
		invalidatePool(server, exportPath)
		return fmt.Errorf("NFS connection failed: %w", err)
	}
	filePath := normalizePath(path)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := entry.target.Remove(filePath); err != nil {
		if _, _, lookupErr := entry.target.Lookup(filePath); lookupErr != nil {
			return nil
		}
		invalidatePool(server, exportPath)
		return fmt.Errorf("failed to delete NFS file %s: %w", filePath, err)
	}
	return nil
}

func mkdirAllLocked(entry *poolEntry, path string) error {
	dirPath := normalizePath(path)
	parts := strings.Split(strings.TrimPrefix(dirPath, "/"), "/")
	current := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		current = current + "/" + part
		if _, err := entry.target.Mkdir(current, 0755); err != nil {
			if _, _, lookupErr := entry.target.Lookup(current); lookupErr == nil {
				continue
			}
			return fmt.Errorf("failed to create NFS directory %s: %w", current, err)
		}
	}
	return nil
}

// MkdirAll 在 NFS 上递归创建目录
func (p *NFSPlugin) MkdirAll(ctx context.Context, connInfo plugin.ConnectionInfo, path string) error {
	if err := allowPublicNFSPath(connInfo, path); err != nil {
		return err
	}
	server, exportPath, err := p.parseConnInfo(connInfo)
	if err != nil {
		return err
	}

	entry, err := getOrCreateMount(server, exportPath)
	if err != nil {
		invalidatePool(server, exportPath)
		return fmt.Errorf("NFS connection failed: %w", err)
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()
	return mkdirAllLocked(entry, path)
}

// WriteFile 将 reader 内容写入 NFS 文件
func (p *NFSPlugin) WriteFile(ctx context.Context, connInfo plugin.ConnectionInfo, path string, r io.Reader) error {
	f, err := p.OpenFileForWrite(ctx, connInfo, path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, r)
	return err
}

// === 辅助方法 ===

func (p *NFSPlugin) parseConnInfo(connInfo plugin.ConnectionInfo) (server, exportPath string, err error) {
	server = plugin.GetString(connInfo, "server")
	exportPath = plugin.GetString(connInfo, "export_path")
	if server == "" || exportPath == "" {
		return "", "", fmt.Errorf("missing required fields: server, export_path")
	}
	// 规范化 localhost
	server = plugin.NormalizeHost(server)
	return server, exportPath, nil
}

// normalizePath 确保路径以 / 开头
func normalizePath(path string) string {
	path = plugin.NormalizeFileCatalogPath(path)
	if path == "" {
		return "/"
	}
	return "/" + path
}

// joinPath 拼接路径
func joinPath(dir, name string) string {
	if dir == "" {
		return name
	}
	if dir == "/" {
		return "/" + name
	}
	return dir + "/" + name
}

// inferContentType 根据文件名推断 MIME 类型
func inferContentType(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if mimeType := mimetype.ByExtension(ext); mimeType != "" {
		return mimeType
	}
	customTypes := map[string]string{
		".geojson": "application/geo+json",
		".shp":     "application/x-shapefile",
		".shx":     "application/x-shapefile",
		".dbf":     "application/x-dbf",
		".prj":     "application/x-shapefile-prj",
		".parquet": "application/x-parquet",
		".kml":     "application/vnd.google-earth.kml+xml",
		".gpx":     "application/gpx+xml",
		".tif":     "image/tiff",
		".tiff":    "image/tiff",
	}
	if mimeType, ok := customTypes[ext]; ok {
		return mimeType
	}
	return "application/octet-stream"
}
