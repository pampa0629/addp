package format

import "github.com/addp/common/datatype"

// FormatCapabilitySnapshot 是由静态 descriptor 和当前进程插件接口断言派生的诊断视图。
//
// 它不是格式事实源；业务调用方需要可执行能力时应直接调用 Get*Provider / Get*Reader。
type FormatCapabilitySnapshot struct {
	Descriptor      FormatDescriptor             `json:"descriptor"`
	Implementations FormatImplementationSnapshot `json:"implementations,omitempty"`
	// RuntimeBound means at least one executable capability must be bound to a
	// controlled workflow runtime before it can be used. It is a diagnostic
	// classification and does not make a format externally publishable.
	RuntimeBound bool `json:"runtime_bound,omitempty"`
}

type FormatImplementationSnapshot struct {
	FormatPlugin                bool `json:"format_plugin,omitempty"`
	FormatDescriptorProvider    bool `json:"format_descriptor_provider,omitempty"`
	FormatInfoProvider          bool `json:"format_info_provider,omitempty"`
	TableInfoProvider           bool `json:"table_info_provider,omitempty"`
	TableSampleReader           bool `json:"table_sample_reader,omitempty"`
	MultiTableInfoProvider      bool `json:"multi_table_info_provider,omitempty"`
	MultiTableSampleReader      bool `json:"multi_table_sample_reader,omitempty"`
	ScopeTableInfoProvider      bool `json:"scope_table_info_provider,omitempty"`
	ScopeTableSampleReader      bool `json:"scope_table_sample_reader,omitempty"`
	ScopeTableReader            bool `json:"scope_table_reader_provider,omitempty"`
	ScopeTableWriter            bool `json:"scope_table_writer_provider,omitempty"`
	RuntimeFormatDetector       bool `json:"runtime_format_detector_factory,omitempty"`
	RuntimeContainerSlice       bool `json:"runtime_container_slice_provider_factory,omitempty"`
	RuntimeContainerInfo        bool `json:"runtime_container_info_provider_factory,omitempty"`
	RuntimeTable                bool `json:"runtime_table_provider_factory,omitempty"`
	RuntimeModel3D              bool `json:"runtime_model_3d_provider,omitempty"`
	RuntimeMediaInfo            bool `json:"runtime_media_info_provider_factory,omitempty"`
	RuntimeScopeTableReader     bool `json:"runtime_scope_table_reader_factory,omitempty"`
	RuntimeScopeTableWriter     bool `json:"runtime_scope_table_writer_factory,omitempty"`
	TableReaderProvider         bool `json:"table_reader_provider,omitempty"`
	MultiTableReader            bool `json:"multi_table_reader_provider,omitempty"`
	TableWriterProvider         bool `json:"table_writer_provider,omitempty"`
	MultiTableWriter            bool `json:"multi_table_writer_provider,omitempty"`
	DocumentInfoProvider        bool `json:"document_info_provider,omitempty"`
	DocumentTextReader          bool `json:"document_text_reader,omitempty"`
	BinaryContentReader         bool `json:"binary_content_reader,omitempty"`
	MediaInfoProvider           bool `json:"media_info_provider,omitempty"`
	Model3DInfoProvider         bool `json:"model_3d_info_provider,omitempty"`
	ScopeModel3DInfoProvider    bool `json:"scope_model_3d_info_provider,omitempty"`
	PointCloudInfoProvider      bool `json:"point_cloud_info_provider,omitempty"`
	ScopePointCloudInfoProvider bool `json:"scope_point_cloud_info_provider,omitempty"`
	GaussianSplatInfoProvider   bool `json:"gaussian_splat_info_provider,omitempty"`
	ContainerInfoProvider       bool `json:"container_info_provider,omitempty"`
	ContainerChildResolver      bool `json:"container_child_resolver,omitempty"`
	AccessIndexProvider         bool `json:"access_index_provider,omitempty"`
}

func (s FormatImplementationSnapshot) requiresRuntime() bool {
	return s.RuntimeFormatDetector || s.RuntimeContainerSlice || s.RuntimeContainerInfo ||
		s.RuntimeModel3D || s.RuntimeTable || s.RuntimeMediaInfo || s.RuntimeScopeTableReader || s.RuntimeScopeTableWriter
}

// AllowsExternalTableRuntimeOverride reports whether the current built-in
// format is a single-file table whose executable reader is bound to a
// controlled runtime. System may use this fact to approve an explicitly
// activated external table implementation with the same canonical format ID.
// Other built-in formats remain reserved to the in-process implementation.
func AllowsExternalTableRuntimeOverride(formatType FormatType) bool {
	snapshot, ok := GetFormatCapabilitySnapshot(formatType)
	if !ok || !snapshot.RuntimeBound || !snapshot.Implementations.RuntimeTable {
		return false
	}
	if snapshot.Descriptor.DataType != datatype.Table || len(snapshot.Descriptor.Layouts) != 1 {
		return false
	}
	return snapshot.Descriptor.Layouts[0] == LayoutSingle
}

func ListFormatCapabilitySnapshots() []FormatCapabilitySnapshot {
	descriptors := ListFormatDescriptors()
	result := make([]FormatCapabilitySnapshot, 0, len(descriptors))
	for _, descriptor := range descriptors {
		implementations := implementationSnapshotForFormat(descriptor.Format)
		result = append(result, FormatCapabilitySnapshot{
			Descriptor:      descriptor,
			Implementations: implementations,
			RuntimeBound:    implementations.requiresRuntime(),
		})
	}
	return result
}

// ListRuntimeBoundFormatCapabilitySnapshots returns built-in format snapshots
// whose executable implementation is bound to a controlled runtime. The result
// is a diagnostic inventory. It does not register an external release or
// authorize a runtime to replace the built-in format identity.
func ListRuntimeBoundFormatCapabilitySnapshots() []FormatCapabilitySnapshot {
	snapshots := ListFormatCapabilitySnapshots()
	result := make([]FormatCapabilitySnapshot, 0, len(snapshots))
	for _, snapshot := range snapshots {
		if snapshot.RuntimeBound {
			result = append(result, snapshot)
		}
	}
	return result
}

func GetFormatCapabilitySnapshot(formatType FormatType) (FormatCapabilitySnapshot, bool) {
	descriptor, ok := GetFormatDescriptor(formatType)
	if !ok {
		return FormatCapabilitySnapshot{}, false
	}
	implementations := implementationSnapshotForFormat(formatType)
	return FormatCapabilitySnapshot{
		Descriptor:      descriptor,
		Implementations: implementations,
		RuntimeBound:    implementations.requiresRuntime(),
	}, true
}

func ListFormatConflictDiagnostics() []FormatConflictDiagnostic {
	return globalDescriptorRegistry.ListFormatConflictDiagnostics()
}

func implementationSnapshotForFormat(formatType FormatType) FormatImplementationSnapshot {
	status := FormatImplementationSnapshot{}

	plugin, err := GetFormatPlugin(formatType)
	if err != nil {
		return status
	}
	status.FormatPlugin = true
	_, status.FormatDescriptorProvider = plugin.(FormatDescriptorProvider)
	_, status.FormatInfoProvider = plugin.(FormatInfoProvider)
	_, status.TableInfoProvider = plugin.(TableInfoProvider)
	_, status.TableSampleReader = plugin.(TableSampleReader)
	_, status.MultiTableInfoProvider = plugin.(MultiTableInfoProvider)
	_, status.MultiTableSampleReader = plugin.(MultiTableSampleReader)
	_, status.ScopeTableInfoProvider = plugin.(ScopeTableInfoProvider)
	_, status.ScopeTableSampleReader = plugin.(ScopeTableSampleReader)
	_, status.ScopeTableReader = plugin.(ScopeTableReaderProvider)
	_, status.ScopeTableWriter = plugin.(ScopeTableWriterProvider)
	_, status.RuntimeFormatDetector = plugin.(RuntimeFormatDetectorFactory)
	_, status.RuntimeContainerInfo = plugin.(RuntimeContainerInfoProviderFactory)
	_, status.RuntimeContainerSlice = plugin.(RuntimeContainerSliceProviderFactory)
	_, status.RuntimeTable = plugin.(RuntimeTableProviderFactory)
	_, status.RuntimeModel3D = plugin.(RuntimeModel3DProvider)
	_, status.RuntimeMediaInfo = plugin.(RuntimeMediaInfoProviderFactory)
	_, status.RuntimeScopeTableReader = plugin.(RuntimeScopeTableReaderFactory)
	_, status.RuntimeScopeTableWriter = plugin.(RuntimeScopeTableWriterFactory)
	_, status.TableReaderProvider = plugin.(TableReaderProvider)
	_, status.MultiTableReader = plugin.(MultiTableReaderProvider)
	_, status.TableWriterProvider = plugin.(TableWriterProvider)
	_, status.MultiTableWriter = plugin.(MultiTableWriterProvider)
	_, status.DocumentInfoProvider = plugin.(DocumentInfoProvider)
	_, status.DocumentTextReader = plugin.(DocumentTextReader)
	_, status.BinaryContentReader = plugin.(BinaryContentReader)
	_, status.MediaInfoProvider = plugin.(MediaInfoProvider)
	_, status.Model3DInfoProvider = plugin.(Model3DInfoProvider)
	_, status.ScopeModel3DInfoProvider = plugin.(ScopeModel3DInfoProvider)
	_, status.PointCloudInfoProvider = plugin.(PointCloudInfoProvider)
	_, status.ScopePointCloudInfoProvider = plugin.(ScopePointCloudInfoProvider)
	_, status.GaussianSplatInfoProvider = plugin.(GaussianSplatInfoProvider)
	_, status.ContainerInfoProvider = plugin.(ContainerInfoProvider)
	_, status.ContainerChildResolver = plugin.(ContainerChildResolver)
	if provider, ok := plugin.(AccessIndexProvider); ok {
		status.AccessIndexProvider = provider.SupportsAccessIndex(nil)
	}
	return status
}
