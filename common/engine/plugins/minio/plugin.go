package minio

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/objectstore"
	miniogo "github.com/minio/minio-go/v7"
)

// MinIOPlugin MinIO 对象存储插件
type MinIOPlugin struct{}

func init() {
	plugin.Register(&MinIOPlugin{})
}

func (p *MinIOPlugin) Type() string {
	return "minio"
}

func (p *MinIOPlugin) DisplayName() string {
	return "MinIO"
}

func (p *MinIOPlugin) EngineOrigin() string {
	return "general"
}

func (p *MinIOPlugin) ConnectionSpec() plugin.ConnectionSpec {
	spec := plugin.NewConnectionSpec(
		plugin.ConnectionFieldSpec{Key: "endpoint", LabelKey: "storageEngine.endpoint", Input: plugin.ConnectionFieldText, Required: true, Identity: true, Default: "localhost:9002", PlaceholderKey: "storageEngine.endpointPlaceholder"},
		plugin.ConnectionFieldSpec{Key: "access_key", LabelKey: "storageEngine.accessKey", Input: plugin.ConnectionFieldPassword, Required: true, Sensitive: true},
		plugin.ConnectionFieldSpec{Key: "secret_key", LabelKey: "storageEngine.secretKey", Input: plugin.ConnectionFieldPassword, Required: true, Sensitive: true},
		plugin.ConnectionFieldSpec{Key: "bucket", LabelKey: "storageEngine.bucket", Input: plugin.ConnectionFieldText, PlaceholderKey: "storageEngine.bucketPlaceholder"},
		plugin.ConnectionFieldSpec{Key: "use_ssl", LabelKey: "storageEngine.useSsl", Input: plugin.ConnectionFieldBoolean, Default: false},
	)
	spec.DefaultPort = 9000
	return spec
}

func (p *MinIOPlugin) DefaultPort() int {
	return p.ConnectionSpec().DefaultPortValue()
}

func (p *MinIOPlugin) RequiredFields() []string {
	return p.ConnectionSpec().RequiredFields()
}

func (p *MinIOPlugin) SensitiveFields() []string {
	return p.ConnectionSpec().SensitiveFields()
}

func (p *MinIOPlugin) ConnectionIdentityFields() []string {
	return p.ConnectionSpec().IdentityFields()
}

func (p *MinIOPlugin) Capabilities() plugin.EngineCapabilities {
	caps := plugin.NewObjectCapabilities(p.Type())
	caps.InstanceOverview = true
	return caps
}

func (p *MinIOPlugin) StoreSemantics() plugin.StoreSemantics {
	capabilities := p.Capabilities()
	return plugin.StoreSemantics{
		Semantics:    capabilities.Storage.Semantics,
		NotSupported: capabilities.Storage.NotSupported,
	}
}

func (p *MinIOPlugin) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	return plugin.ObjectCatalogModel()
}

func (p *MinIOPlugin) objectCatalogCallbacks() plugin.ObjectCatalogCallbacks {
	return plugin.ObjectCatalogCallbacks{
		ListBucketsFunc:           p.listBuckets,
		ListDirectoryFunc:         p.listDirectory,
		GetObjectStorageFactsFunc: p.getStorageObjectFacts,
	}
}

func (p *MinIOPlugin) HasDirectoryMarker(ctx context.Context, info plugin.ConnectionInfo, marker plugin.EngineCatalogPath) (bool, error) {
	client, err := p.createClient(info)
	if err != nil {
		return false, err
	}
	return objectstore.HasDirectoryMarker(ctx, client, marker)
}

func (p *MinIOPlugin) ListChildren(ctx context.Context, connInfo plugin.ConnectionInfo, parent plugin.EngineCatalogPath, opts plugin.ListOptions) ([]plugin.EngineCatalogEntry, error) {
	return plugin.ListObjectCatalogChildren(ctx, p.objectCatalogCallbacks(), connInfo, parent.EngineID, parent, opts)
}

func (p *MinIOPlugin) ResolvePath(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
	return plugin.ResolveObjectCatalogPath(ctx, p.objectCatalogCallbacks(), connInfo, path.EngineID, path)
}

func (p *MinIOPlugin) DescribeEngineCatalogFacts(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	return plugin.DescribeObjectCatalogFacts(ctx, p.objectCatalogCallbacks(), connInfo, path.EngineID, path)
}

// OpenContent binds evidence only to the complete object opened by this session.
func (p *MinIOPlugin) OpenContent(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.ReadOptions) (io.ReadCloser, error) {
	objectPath, err := plugin.RequireObjectLeafPath(path)
	if err != nil {
		return nil, err
	}
	set, err := plugin.NewQueryReadSet(path)
	if err != nil {
		return nil, err
	}
	reader, err := p.readFile(ctx, connInfo, objectPath, opts)
	if err != nil {
		return nil, err
	}
	if opts.Offset != 0 || opts.Length != 0 {
		return reader, nil
	}
	return &objectReadSession{ReadSeekCloser: reader, readSet: set}, nil
}

type objectReadSession struct {
	io.ReadSeekCloser
	readSet *plugin.QueryReadSet
}

func (s *objectReadSession) ReadSet(context.Context) (*plugin.QueryReadSet, error) {
	return s.readSet.Clone(), nil
}

func (p *MinIOPlugin) OpenRange(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.ReadOptions) (io.ReadCloser, error) {
	if opts.Length <= 0 {
		return nil, fmt.Errorf("range read requires positive length")
	}
	objectPath, err := plugin.RequireObjectLeafPath(path)
	if err != nil {
		return nil, err
	}
	return p.readFile(ctx, connInfo, objectPath, opts)
}

func (p *MinIOPlugin) CreateContent(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.WriteOptions) (io.WriteCloser, error) {
	objectPath, err := plugin.RequireObjectLeafPath(path)
	if err != nil {
		return nil, err
	}
	client, err := p.createClient(connInfo)
	if err != nil {
		return nil, err
	}
	return objectstore.CreateContent(ctx, client, objectPath, opts)
}

func (p *MinIOPlugin) DeleteResource(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath) error {
	objectPath, err := plugin.RequireObjectLeafPath(path)
	if err != nil {
		return err
	}
	client, err := p.createClient(connInfo)
	if err != nil {
		return err
	}
	return objectstore.DeleteResource(ctx, client, objectPath)
}

func (p *MinIOPlugin) ValidateConnectionInfo(connInfo plugin.ConnectionInfo) error {
	return plugin.ValidateRequiredFields(connInfo, p.RequiredFields())
}

func (p *MinIOPlugin) TestConnection(ctx context.Context, connInfo plugin.ConnectionInfo) error {
	return objectstore.TestConnection(ctx, connInfo, false, true)
}

func (p *MinIOPlugin) defaultBucket() string {
	return ""
}

func (p *MinIOPlugin) supportsSSL() bool {
	return true
}

// === object storage helpers ===

// InferContentType 根据对象键推断 MIME 类型
func (p *MinIOPlugin) inferContentType(objectKey string) string {
	return objectstore.InferContentType(objectKey)
}

// createClient 创建 MinIO 客户端（辅助方法）
func (p *MinIOPlugin) createClient(connInfo plugin.ConnectionInfo) (*miniogo.Client, error) {
	return objectstore.NewClient(connInfo, false, true)
}

// listDirectory 列出路径下的直接子内容（非递归）
// path 格式：bucket/prefix/
func (p *MinIOPlugin) listDirectory(ctx context.Context, connInfo plugin.ConnectionInfo, parent plugin.EngineCatalogPath) ([]plugin.EngineCatalogEntry, error) {
	client, err := p.createClient(connInfo)
	if err != nil {
		return nil, err
	}

	// 解析 bucket 和 prefix
	path := parent.StringPath()
	bucket, prefix := objectstore.SplitBucketDirectory(path)
	if bucket == "" {
		return nil, fmt.Errorf("invalid path: %s (expected bucket/prefix/)", path)
	}

	objectCh := client.ListObjects(ctx, bucket, miniogo.ListObjectsOptions{
		Prefix:    prefix,
		Recursive: false,
	})

	var nodes []plugin.EngineCatalogEntry

	for obj := range objectCh {
		if obj.Err != nil {
			return nil, fmt.Errorf("failed to list directory: %w", obj.Err)
		}
		// 以 "/" 结尾的是目录前缀
		if strings.HasSuffix(obj.Key, "/") {
			name := strings.TrimSuffix(strings.TrimPrefix(obj.Key, prefix), "/")
			if name == "" {
				continue
			}
			nodes = append(nodes, plugin.ObjectPrefixCatalogEntry(parent, name, bucket+"/"+obj.Key))
		} else {
			name := strings.TrimPrefix(obj.Key, prefix)
			if name == "" || strings.Contains(name, "/") {
				continue
			}
			nodes = append(nodes, plugin.ObjectLeafCatalogEntry(parent, plugin.StorageObjectFacts{
				Name:        name,
				Path:        bucket + "/" + obj.Key,
				Size:        obj.Size,
				ModifiedAt:  obj.LastModified,
				ContentType: p.inferContentType(obj.Key),
			}))
		}
	}

	return nodes, nil
}

// readFile 流式读取文件内容
// path 格式：bucket/key
func (p *MinIOPlugin) readFile(ctx context.Context, connInfo plugin.ConnectionInfo, path string, opts plugin.ReadOptions) (io.ReadSeekCloser, error) {
	client, err := p.createClient(connInfo)
	if err != nil {
		return nil, err
	}

	bucket, key := objectstore.SplitBucketPrefix(path)
	if bucket == "" || key == "" {
		return nil, fmt.Errorf("invalid path: %s (expected bucket/key)", path)
	}

	getOpts := miniogo.GetObjectOptions{}
	if opts.Offset > 0 || opts.Length > 0 {
		end := int64(0)
		if opts.Length > 0 {
			end = opts.Offset + opts.Length - 1
		}
		if err := getOpts.SetRange(opts.Offset, end); err != nil {
			return nil, fmt.Errorf("invalid range read options: %w", err)
		}
	}

	obj, err := client.GetObject(ctx, bucket, key, getOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to read file %s: %w", path, err)
	}
	return obj, nil
}

// getStorageObjectFacts 获取存储对象事实
// path 格式：bucket/key
func (p *MinIOPlugin) getStorageObjectFacts(ctx context.Context, connInfo plugin.ConnectionInfo, path string) (*plugin.StorageObjectFacts, error) {
	client, err := p.createClient(connInfo)
	if err != nil {
		return nil, err
	}

	bucket, key := objectstore.SplitBucketPrefix(path)
	if bucket == "" || key == "" {
		return nil, fmt.Errorf("invalid path: %s (expected bucket/key)", path)
	}

	info, err := client.StatObject(ctx, bucket, key, miniogo.StatObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get storage object facts %s: %w", path, err)
	}

	return &plugin.StorageObjectFacts{
		Name:        filepath.Base(key),
		Path:        path,
		Size:        info.Size,
		ModifiedAt:  info.LastModified,
		ContentType: info.ContentType,
		ETag:        info.ETag,
	}, nil
}

// listBuckets 列出 service root 下的第一层业务 bucket。
func (p *MinIOPlugin) listBuckets(ctx context.Context, connInfo plugin.ConnectionInfo, root plugin.EngineCatalogPath) ([]plugin.EngineCatalogEntry, error) {
	client, err := p.createClient(connInfo)
	if err != nil {
		return nil, err
	}

	buckets, err := client.ListBuckets(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list buckets: %w", err)
	}

	result := make([]plugin.EngineCatalogEntry, len(buckets))
	for i, b := range buckets {
		result[i] = plugin.ObjectBucketCatalogEntry(root, b.Name)
	}
	return result, nil
}
