package format

import (
	"context"
	"io"

	"github.com/addp/common/contentio"
	"github.com/addp/common/datatype"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/workflowaccess"
	"github.com/addp/common/models"
	"github.com/addp/common/resume"
)

// FormatPlugin 表示一个格式实现的稳定身份入口。
//
// Plugin 只声明格式身份，不负责识别某个资源、不决定 data item 边界，
// 也不必然承载 descriptor 或具体 InfoProvider / Reader / Writer。
type FormatPlugin interface {
	Format() FormatType
}

// FormatDescriptorProvider 表示格式实现能够提供静态格式描述符。
type FormatDescriptorProvider interface {
	FormatPlugin
	Descriptor() FormatDescriptor
}

// RuntimeModel3DProvider consumes an already authorized, exact single file.
// Keep this separate from automatic format detection, which can select
// arbitrary workflow engines by operator name alone.
type RuntimeModel3DProvider interface {
	FormatPlugin
	RequiredModel3DProbeOperators() []string
	RequiredModel3DInfoOperators() []string
	RequiredModel3DInventoryOperators() []string
	ProbeModel3D(context.Context, *models.Engine, io.Reader) (bool, error)
	InspectModel3D(context.Context, *models.Engine, io.Reader) (*Model3DDescribeResult, error)
}

// ContentSniffer 表示格式 plugin 可以基于内容前缀自行判断是否认领资源。
//
// 该接口只用于格式身份兜底识别；调用方应传入已截断的 peek bytes，
// 不应让 sniffer 负责打开 engine 资源或决定 data item 边界。
type ContentSniffer interface {
	SniffFormat(peek []byte) bool
}

// FormatInfoProvider 表示格式能够提供自身私有元数据。
//
// 结果是当前格式的裸 format_info 内容；调用编排层负责按格式名写入
// attributes.format_info.<format>，provider 不得混入 type_info 或上层模块 DTO。
type FormatInfoProvider interface {
	FormatPlugin
	DescribeFormat(ctx context.Context, input io.Reader, options *ParseOptions) (map[string]interface{}, error)
}

// TableInfoProvider 表示格式能够从外部提供的资源流中提取 table 类型信息。
//
// 类型信息是 meta 层写入 type_info.table 的主来源，不应夹带 Manager 展示 DTO。
type TableInfoProvider interface {
	FormatPlugin
	DescribeTable(ctx context.Context, input io.Reader, options *ParseOptions) (*TableDescribeResult, error)
}

// AccessIndexProvider 按解析选项声明 table info provider 可生成的源字节定位索引。
// options 为 nil 时查询默认能力；具体输入变体仍以 DescribeTable 返回的索引为准。
type AccessIndexProvider interface {
	SupportsAccessIndex(options *ParseOptions) bool
}

// SpatialEncodingCapability 描述空间 table reader / writer 对 geometry row value 编码的支持。
//
// Format 只声明自身能读写哪些编码以及本格式的原生编码；Transfer planner
// 负责结合 source、target、transform 和 CRS 约束选择实际使用的编码。
type SpatialEncodingCapability struct {
	// RequiredWriteCRS fixes the writer's output CRS; empty means unconstrained.
	RequiredWriteCRS       string
	GeometryReadEncodings  []GeometryEncoding
	GeometryWriteEncodings []GeometryEncoding
	DefaultReadEncoding    GeometryEncoding
	DefaultWriteEncoding   GeometryEncoding
	NativeReadEncoding     GeometryEncoding
	NativeWriteEncoding    GeometryEncoding
}

// SpatialEncodingCapabilityProvider 表示格式插件能声明空间 geometry row 编码能力。
type SpatialEncodingCapabilityProvider interface {
	FormatPlugin
	SpatialEncodingCapability() SpatialEncodingCapability
}

// CRSDefinitionWriteRequirement describes one CRS definition representation
// that a format writer still needs before it can encode SpatialInfo.
type CRSDefinitionWriteRequirement struct {
	CRSRef             string
	DefinitionEncoding string
}

// CRSDefinitionWriteRequirementProvider lets a format plugin declare dynamic
// CRS definition requirements without making Transfer branch on format names.
type CRSDefinitionWriteRequirementProvider interface {
	FormatPlugin
	CRSDefinitionWriteRequirements(spatial *datatype.SpatialInfo) ([]CRSDefinitionWriteRequirement, error)
}

// ColumnarCompressionCapability 描述列式格式 writer 的 Column Chunk / Data Page 压缩能力。
// Codecs 只包含可写出的 canonical codec；Default 必须是 Codecs 中唯一默认值。
type ColumnarCompressionCapability struct {
	Codecs  []string `json:"codecs"`
	Default string   `json:"default"`
}

// ColumnarCompressionCapabilityProvider 表示格式插件能声明当前 writer 实现支持的列式压缩能力。
type ColumnarCompressionCapabilityProvider interface {
	FormatPlugin
	ColumnarCompressionCapability() ColumnarCompressionCapability
}

// ContentReader 是内容读取能力的标记接口。
//
// Reader 命名用于区分“读取内容数据”和“提供元数据”的 provider。
type ContentReader interface {
	FormatPlugin
}

// TableSampleReader 表示格式能够从外部提供的资源流中读取 table 样本数据。
//
// 样本数据是面向 Manager 内容查看、轻量探查等消费场景的数据能力，
// 和 TableInfoProvider 并列注册，避免把“类型信息”和“内容数据”绑死。
// offset / limit 是逻辑数据行窗口，不是字节偏移。input 默认从资源起点开始；
// 如果调用方基于 access_index 传入局部流，必须通过 ParseOptions.TableSample
// 提供定位上下文。
type TableSampleReader interface {
	ContentReader
	SampleTable(ctx context.Context, input io.Reader, offset, limit int64, options *ParseOptions) ([]map[string]interface{}, error)
}

// TableReaderProvider 表示格式能够从外部提供的资源流中打开连续 table 行读取会话。
//
// 它面向 Transfer 等全量读取场景；与 TableSampleReader 的逻辑窗口读取不同，
// TableReader 持有一次输入流的读取状态，调用方循环 ReadRows 直到返回空结果。
type TableReaderProvider interface {
	ContentReader
	OpenTableReader(ctx context.Context, input io.Reader, options *ParseOptions) (TableReader, error)
}

type TableReader interface {
	Fields() []datatype.FieldInfo
	ReadRows(ctx context.Context, limit int) ([]map[string]interface{}, error)
	Close(ctx context.Context) error
}

// ResumeMarkerProvider is an optional capability implemented by readers that
// can expose a stable read marker after successful reads.
type ResumeMarkerProvider interface {
	ResumeMarker() *resume.Marker
}

// TableSpatialInfoProvider 表示 table reader 可额外提供读取行对应的空间上下文。
//
// 这是 TableReader 的可选能力，不代表一个独立 reader。调用方通过类型断言使用：
// provider, ok := reader.(TableSpatialInfoProvider)
type TableSpatialInfoProvider interface {
	SpatialInfo() *datatype.SpatialInfo
}

// MultiTableInfoProvider 表示多 ref table 格式能够提取 table 类型信息。
type MultiTableInfoProvider interface {
	FormatPlugin
	RelatedRefSpecs() []RelatedRefSpec
	DescribeMultiTable(ctx context.Context, reader contentio.Reader, refs []RelatedRef, options *ParseOptions) (*TableDescribeResult, error)
}

// MultiTableSampleReader 表示多 ref table 格式能够读取 table 样本数据。
type MultiTableSampleReader interface {
	ContentReader
	RelatedRefSpecs() []RelatedRefSpec
	SampleMultiTable(ctx context.Context, reader contentio.Reader, refs []RelatedRef, offset, limit int64, options *ParseOptions) ([]map[string]interface{}, error)
}

// MultiTableReaderProvider 表示多 ref 格式能够打开连续 table 行读取会话。
//
// 它面向 Transfer 等全量读取场景；与 MultiTableSampleReader 的 SampleMultiTable
// 不同，TableReader 持有一次 ref 读取状态，调用方循环 ReadRows 直到返回空结果。
type MultiTableReaderProvider interface {
	FormatPlugin
	RelatedRefSpecs() []RelatedRefSpec
	OpenMultiTableReader(ctx context.Context, reader contentio.Reader, refs []RelatedRef, options *ParseOptions) (TableReader, error)
}

// ScopeTableInfoProvider 表示 whole scope table 格式能够提取 table 类型信息。
type ScopeTableInfoProvider interface {
	FormatPlugin
	DescribeTableScope(ctx context.Context, reader contentio.Reader, scope contentio.Ref, options *ParseOptions) (*TableDescribeResult, error)
}

// ScopeTableSampleReader 表示 whole scope table 格式能够读取 table 样本数据。
type ScopeTableSampleReader interface {
	ContentReader
	SampleTableScope(ctx context.Context, reader contentio.Reader, scope contentio.Ref, offset, limit int64, options *ParseOptions) ([]map[string]interface{}, error)
}

// ScopeTableReaderProvider 表示 whole scope table 格式能够打开连续 table 行读取会话。
//
// 它面向 Transfer 等全量读取场景；与 ScopeTableSampleReader 的 SampleTableScope
// 不同，TableReader 持有一次 scope 读取状态，调用方循环 ReadRows 直到返回空结果。
type ScopeTableReaderProvider interface {
	FormatPlugin
	OpenTableScopeReader(ctx context.Context, reader contentio.Reader, scope contentio.Ref, options *ParseOptions) (TableReader, error)
}

// ScopeTableWriterProvider writes one table child as a whole output scope.
// The writer owns the complete scope commit boundary, including cleanup after
// a failed write; callers must not publish individual internal files.
type ScopeTableWriterProvider interface {
	FormatPlugin
	OpenTableScopeWriter(ctx context.Context, writer contentio.Writer, scope contentio.Ref, tableInfo *datatype.TableInfo, options *WriteOptions) (TableWriter, error)
}

// RuntimeScopeTableProviderFactory is the stable identity shared by format
// factories whose native dependencies live in a controlled workflow runtime.
// The factory itself is not an executable reader or writer.
type RuntimeScopeTableProviderFactory interface {
	FormatPlugin
}

// RuntimeTableProviderFactory binds one single-file table to its authorized
// source plan. Unlike scope/container factories it has no child or layer.
type RuntimeTableProviderFactory interface {
	FormatPlugin
	RequiredTableReadOperators() []string
	BindTableProvider(engineplugin.WorkflowRuntimeProvider, engineplugin.ConnectionInfo, workflowaccess.SourcePlan) (BoundTableProvider, error)
}

// BoundTableProvider never accepts an unrelated stream: its source is fixed by
// the factory binding. Describe, windows and continuous reads share one codec.
type BoundTableProvider interface {
	FormatPlugin
	DescribeTable(context.Context, *ParseOptions) (*TableDescribeResult, error)
	SampleTable(context.Context, int64, int64, *ParseOptions) ([]map[string]interface{}, error)
	OpenTableReader(context.Context, *ParseOptions) (TableReader, error)
}

// RuntimeFormatDetectorFactory binds an access plan for a weakly identified
// base format to a detector whose native dependencies live in a workflow
// runtime. It refines format identity without changing the data item boundary.
type RuntimeFormatDetectorFactory interface {
	FormatPlugin
	RequiredFormatDetectionOperators() []string
	BindFormatDetector(runtime engineplugin.WorkflowRuntimeProvider, runtimeConn engineplugin.ConnectionInfo, plan workflowaccess.SourcePlan) (BoundFormatDetector, error)
}

// BoundFormatDetector determines the canonical format of one already-authorized
// source. Infrastructure failures are errors; a confirmed base format is a
// successful detection result.
type BoundFormatDetector interface {
	FormatPlugin
	DetectFormat(ctx context.Context) (FormatType, error)
}

// RuntimeMediaInfoProviderFactory binds native media inspection to an explicit
// runtime and authorized source plan. It is not a stream-based media provider.
type RuntimeMediaInfoProviderFactory interface {
	FormatPlugin
	RequiredMediaInfoOperators() []string
	BindMediaInfoProvider(runtime engineplugin.WorkflowRuntimeProvider, runtimeConn engineplugin.ConnectionInfo, tenantID uint, plan workflowaccess.SourcePlan) (BoundMediaInfoProvider, error)
}

type BoundMediaInfoProvider interface {
	FormatPlugin
	DescribeMedia(ctx context.Context) (*MediaDescribeResult, error)
}

// RuntimeContainerInfoProviderFactory binds a source-only access plan to a
// container info provider whose native dependencies live in a workflow runtime.
// The factory does not inspect resources itself.
type RuntimeContainerInfoProviderFactory interface {
	FormatPlugin
	RequiredContainerInfoOperators() []string
	BindContainerInfoProvider(runtime engineplugin.WorkflowRuntimeProvider, runtimeConn engineplugin.ConnectionInfo, plan workflowaccess.SourcePlan) (BoundContainerInfoProvider, error)
}

// BoundContainerInfoProvider inspects one already-authorized container source.
// It does not receive a content stream because the bound access plan is the
// sole resource access contract.
type BoundContainerInfoProvider interface {
	FormatPlugin
	DescribeContainer(ctx context.Context, options *ParseOptions) (*ContainerDescribeResult, error)
}

type RuntimeScopeTableReaderFactory interface {
	RuntimeScopeTableProviderFactory
	RequiredScopeTableReadOperators() []string
	BindScopeTableReader(runtime engineplugin.WorkflowRuntimeProvider, runtimeConn engineplugin.ConnectionInfo, plan workflowaccess.SourcePlan) (ScopeTableReaderProvider, error)
}

type RuntimeScopeTableWriterFactory interface {
	RuntimeScopeTableProviderFactory
	RequiredScopeTableWriteOperators() []string
	BindScopeTableWriter(runtime engineplugin.WorkflowRuntimeProvider, runtimeConn engineplugin.ConnectionInfo, plan workflowaccess.TargetPlan) (ScopeTableWriterProvider, error)
}

// TableWriterProvider 表示格式能够把 table 数据写出为该格式编码。
//
// Provider 是可注册的无状态能力入口；TableWriter 是一次输出会话的状态对象。
// 调用方负责打开 io.Writer，再交给格式 writer 编码。
type TableWriterProvider interface {
	FormatPlugin
	OpenTableWriter(ctx context.Context, output io.Writer, tableInfo *datatype.TableInfo, options *WriteOptions) (TableWriter, error)
}

// MultiTableWriterProvider 表示格式能够把 table 数据写出为多 ref 资源。
//
// 典型场景是 Shapefile 这类天然由 .shp/.shx/.dbf 等相关 ref 共同构成的格式。
// 调用方负责根据 RelatedRefSpecs 解析或构造 refs；provider 只消费这些 refs，
// 并通过调用方提供的 writer 写入对应 content。主输出语义由 refs 中的 Primary
// 标记表达，不额外传递 target，避免 provider 承担资源发现或 engine 路径判断。
type MultiTableWriterProvider interface {
	FormatPlugin
	RelatedRefSpecs() []RelatedRefSpec
	OpenMultiTableWriter(ctx context.Context, writer contentio.Writer, refs []RelatedRef, tableInfo *datatype.TableInfo, options *WriteOptions) (TableWriter, error)
}

type TableWriter interface {
	WriteRows(ctx context.Context, rows []map[string]interface{}) error
	Close(ctx context.Context) error
}

type AbortableTableWriter interface {
	TableWriter
	Abort(ctx context.Context) error
}

// CommitMarkerProvider is an optional capability implemented by writers that
// can expose a stable commit marker after successful commits.
type CommitMarkerProvider interface {
	CommitMarker() *resume.Marker
}

// ContainerInfoProvider 表示格式能够提供容器内部对象信息。
//
// 结果应由 Meta 映射到 type_info.container。父容器级格式统计应由
// FormatInfoProvider 写入 format_info.<format>；child 级定位或受控原生摘要
// 可通过 datatype.ContainerChildInfo.Native 承载。
// provider 不决定 child 是否成为独立 data item，也不返回上层展示 DTO。
type ContainerInfoProvider interface {
	FormatPlugin
	DescribeContainer(ctx context.Context, input io.Reader, options *ParseOptions) (*datatype.ContainerInfo, error)
}

type DocumentInfoProvider interface {
	FormatPlugin
	DescribeDocument(ctx context.Context, input io.Reader, options *ParseOptions) (*datatype.DocumentInfo, error)
}

type DocumentTextReader interface {
	ContentReader
	ReadDocumentText(ctx context.Context, input io.Reader, limit int64, options *ParseOptions) (string, bool, error)
}

// BinaryContentReader 表示格式层通用二进制内容读取能力。
//
// 该 reader 只消费调用方传入的内容流并按 limit 返回原始字节，不参与格式识别，
// 不把 binary 声明为 format identity，也不返回 Manager 等上层模块的展示 DTO。
// 调用方应仅在资源已经被判定为 unknown 且非文本时，把结果投影为自己的预览对象。
type BinaryContentReader interface {
	ContentReader
	ReadBinaryContent(ctx context.Context, input io.Reader, limit int64, options *ParseOptions) (*BinaryContent, error)
}

type MediaInfoProvider interface {
	FormatPlugin
	DescribeMedia(ctx context.Context, input io.Reader, options *ParseOptions) (*MediaDescribeResult, error)
}

// MultiMediaInfoProvider describes only the caller's resolved members. It does
// not enumerate or discover dependencies; spatial facts belong to the complete
// media item rather than the primary byte stream alone.
type MultiMediaInfoProvider interface {
	MediaInfoProvider
	DescribeMultiMedia(ctx context.Context, reader contentio.Reader, refs []RelatedRef, options *ParseOptions) (*MediaDescribeResult, error)
}

type Model3DInfoProvider interface {
	FormatPlugin
	DescribeModel3D(ctx context.Context, input io.Reader, options *ParseOptions) (*Model3DDescribeResult, error)
}

// Model3DCompositionProvider reads only bounded structural declarations from
// one caller-bound primary file. A nil error proves the entire declaration set
// was read, including an explicitly empty set; errors never return partial refs.
// It neither resolves related files nor describes geometry or authorization.
type Model3DCompositionProvider interface {
	FormatPlugin
	ReadModel3DComposition(ctx context.Context, input io.ReaderAt, size int64) ([]string, error)
}

// ScopeModel3DInfoProvider 表示 whole scope 三维模型格式能够提取模型类型信息。
type ScopeModel3DInfoProvider interface {
	FormatPlugin
	DescribeModel3DScope(ctx context.Context, reader contentio.Reader, scope contentio.Ref, options *ParseOptions) (*Model3DDescribeResult, error)
}

type PointCloudInfoProvider interface {
	FormatPlugin
	DescribePointCloud(ctx context.Context, input PointCloudDescribeInput, options *ParseOptions) (*PointCloudDescribeResult, error)
}

// ScopePointCloudInfoProvider 表示 whole scope 点云格式能够提取点云类型信息。
type ScopePointCloudInfoProvider interface {
	FormatPlugin
	DescribePointCloudScope(ctx context.Context, reader contentio.Reader, scope contentio.Ref, options *ParseOptions) (*PointCloudDescribeResult, error)
}

type GaussianSplatInfoProvider interface {
	FormatPlugin
	DescribeGaussianSplat(ctx context.Context, input GaussianSplatDescribeInput, options *ParseOptions) (*GaussianSplatDescribeResult, error)
}

// PointCloudDescribeInput carries both sequential and optional range access
// for one point cloud resource. Providers use Reader for low-cost header and
// small metadata parsing; RangeReader/Ref/SizeBytes allow range-scoped metadata
// such as COPC hierarchy pages without forcing callers to open full content.
type PointCloudDescribeInput struct {
	Reader      io.Reader
	RangeReader contentio.RangeReader
	Ref         contentio.Ref
	SizeBytes   int64
}

// GaussianSplatDescribeInput carries both sequential and optional range access
// for one Gaussian splatting resource. Providers use Reader for low-cost header
// and exact small-file parsing; RangeReader/Ref/SizeBytes allow approximate
// sampled bounds without scanning a large body. Reader may expose io.ReaderAt
// for the complete resource (absolute offsets, independent sequential cursor);
// PLY sampling reuses it before adapting RangeReader. Prefix-only
// streams must not expose a ReaderAt for a different or truncated resource.
type GaussianSplatDescribeInput struct {
	Reader      io.Reader
	RangeReader contentio.RangeReader
	Ref         contentio.Ref
	SizeBytes   int64
}

// RelatedRefSpecProvider 表示格式能够声明多 ref 资源的 ref 规格。
//
// 该接口只描述 ref 角色和必需性，调用方仍负责 data item 边界识别、
// 资源路径发现与 contentio.Reader 构造。
type RelatedRefSpecProvider interface {
	FormatPlugin
	RelatedRefSpecs() []RelatedRefSpec
}

type RefDescriptor struct {
	Key       string            `json:"key,omitempty"`
	Path      string            `json:"path"`
	Role      string            `json:"role,omitempty"`
	Label     string            `json:"label,omitempty"`
	Required  bool              `json:"required,omitempty"`
	Primary   bool              `json:"primary,omitempty"`
	DataType  datatype.DataType `json:"data_type,omitempty"`
	Format    FormatType        `json:"format,omitempty"`
	Extension string            `json:"extension,omitempty"`
}

// RefDescriptorProvider 表示格式能够解释 multi item 的 refs。
//
// 该接口只提供用户可理解的 ref 描述，不参与 data item 边界识别；
// Meta、Manager、前端不得硬编码某个格式的 ref 语义。
type RefDescriptorProvider interface {
	FormatPlugin
	DescribeRefs(refs []RelatedRef) []RefDescriptor
}
