package repository

import "github.com/addp/common/format"

// FormatOperations describes registered format interfaces, independently of
// host health, deployment, tenant activation, source layout and authorization.
type FormatOperations struct {
	Identify FormatOperation `json:"identify"`
	Metadata FormatOperation `json:"metadata"`
	Read     FormatOperation `json:"read"`
	Preview  FormatOperation `json:"preview"`
	Write    FormatOperation `json:"write"`
}

// Method names the evidence for the operation. "undeclared" leaves other
// layers (for example browser-native viewers) outside this inventory.
type FormatOperation struct {
	Method          string `json:"method" enums:"undeclared,candidate,probe,inspect,rows,sample,text,bytes,child_rows,child_sample,slice,rows_text,sample_text,unsupported"`
	RuntimeRequired bool   `json:"runtime_required"`
}

func coreOperation(method string) FormatOperation {
	return FormatOperation{Method: method}
}

func runtimeOperation(method string) FormatOperation {
	return FormatOperation{Method: method, RuntimeRequired: true}
}

// Use the same snapshot as the inventory. In particular, a runtime reader
// says nothing about the writer (e.g. KML writes in-process).
func registeredOperations(s format.FormatCapabilitySnapshot) FormatOperations {
	none := FormatOperation{Method: "undeclared"}
	ops := FormatOperations{Identify: none, Metadata: none, Read: none, Preview: none, Write: none}
	impl := s.Implementations
	id := s.Descriptor.Identification
	if impl.RuntimeFormatDetector {
		ops.Identify = runtimeOperation("probe")
	} else if len(id.Extensions)+len(id.FileNames)+len(id.RelativePaths)+len(id.MimeTypes)+len(id.ContentSignatures) > 0 {
		ops.Identify = coreOperation("candidate")
	} else if plugin, err := format.GetFormatPlugin(s.Descriptor.Format); err == nil {
		if _, ok := plugin.(format.ContentSniffer); ok {
			ops.Identify = coreOperation("candidate")
		}
	}

	switch {
	case impl.FormatInfoProvider || impl.TableInfoProvider || impl.MultiTableInfoProvider || impl.ScopeTableInfoProvider ||
		impl.DocumentInfoProvider || impl.MediaInfoProvider || impl.Model3DInfoProvider || impl.ScopeModel3DInfoProvider ||
		impl.PointCloudInfoProvider || impl.ScopePointCloudInfoProvider || impl.GaussianSplatInfoProvider || impl.ContainerInfoProvider:
		ops.Metadata = coreOperation("inspect")
	case impl.RuntimeTable || impl.RuntimeContainerInfo || impl.RuntimeMediaInfo:
		ops.Metadata = runtimeOperation("inspect")
	}

	// Sample windows, document text and bounded grid slices are distinct
	// from a continuous table reader. Resolving a container alone is not one.
	reader := impl.TableReaderProvider || impl.MultiTableReader || impl.ScopeTableReader
	sampler := impl.TableSampleReader || impl.MultiTableSampleReader || impl.ScopeTableSampleReader
	switch {
	case reader && impl.DocumentTextReader:
		ops.Read = coreOperation("rows_text")
	case reader && impl.ContainerChildResolver:
		ops.Read = coreOperation("child_rows")
	case reader:
		ops.Read = coreOperation("rows")
	case impl.DocumentTextReader:
		ops.Read = coreOperation("text")
	case impl.BinaryContentReader:
		ops.Read = coreOperation("bytes")
	case impl.RuntimeTable:
		ops.Read = runtimeOperation("rows")
	case impl.RuntimeScopeTableReader:
		ops.Read = runtimeOperation("child_rows")
	case impl.RuntimeContainerSlice:
		ops.Read = runtimeOperation("slice")
	}
	switch {
	case sampler && impl.DocumentTextReader:
		ops.Preview = coreOperation("sample_text")
	case sampler && impl.ContainerChildResolver:
		ops.Preview = coreOperation("child_sample")
	case sampler:
		ops.Preview = coreOperation("sample")
	case impl.DocumentTextReader:
		ops.Preview = coreOperation("text")
	case impl.BinaryContentReader:
		ops.Preview = coreOperation("bytes")
	case impl.RuntimeTable:
		ops.Preview = runtimeOperation("sample")
	case impl.RuntimeScopeTableReader:
		ops.Preview = runtimeOperation("child_sample")
	case impl.RuntimeContainerSlice:
		ops.Preview = runtimeOperation("slice")
	}
	if !reader && sampler && ops.Read == none {
		ops.Read = ops.Preview
	}
	switch {
	case impl.TableWriterProvider || impl.MultiTableWriter || impl.ScopeTableWriter:
		ops.Write = coreOperation("rows")
	case impl.RuntimeScopeTableWriter:
		ops.Write = runtimeOperation("child_rows")
	}
	return ops
}
