package repository

import "github.com/addp/common/format"

// FormatOperations keeps registered methods separate from runtime evidence.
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
	Method          string `json:"method" enums:"undeclared,candidate,probe,inspect,rows,sample,text,bytes,child_rows,child_sample,slice,rows_text,sample_text,inventory,unsupported"`
	RuntimeRequired bool   `json:"runtime_required"`
	// Only runtime operations have a status. Approval is not tenant activation.
	Status            string                `json:"status,omitempty"`
	RequiredOperators []string              `json:"required_operators,omitempty"`
	Hosts             []FormatOperationHost `json:"hosts,omitempty"`
}

type FormatOperationHost struct {
	EngineID         uint     `json:"engine_id"`
	Status           string   `json:"status"`
	MissingOperators []string `json:"missing_operators,omitempty"`
	WorkflowOnly     []string `json:"workflow_only,omitempty"`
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
	if impl.RuntimeFormatDetector || impl.RuntimeModel3D {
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
	case impl.RuntimeTable || impl.RuntimeContainerInfo || impl.RuntimeMediaInfo || impl.RuntimeModel3D:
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
	if !reader && sampler && ops.Read.Method == none.Method {
		ops.Read = ops.Preview
	}
	switch {
	case impl.TableWriterProvider || impl.MultiTableWriter || impl.ScopeTableWriter:
		ops.Write = coreOperation("rows")
	case impl.RuntimeScopeTableWriter:
		ops.Write = runtimeOperation("child_rows")
	}
	if s.RuntimeBound {
		plugin, _ := format.GetFormatPlugin(s.Descriptor.Format)
		if f, ok := plugin.(format.RuntimeFormatDetectorFactory); ok {
			ops.Identify.RequiredOperators = f.RequiredFormatDetectionOperators()
		}
		if f, ok := plugin.(format.RuntimeModel3DProvider); ok {
			ops.Identify.RequiredOperators = f.RequiredModel3DProbeOperators()
			ops.Metadata.RequiredOperators = f.RequiredModel3DInfoOperators()
			ops.Read = runtimeOperation("inventory")
			ops.Read.RequiredOperators = f.RequiredModel3DInventoryOperators()
			ops.Preview = ops.Read
		}
		if ops.Metadata.RuntimeRequired {
			switch f := plugin.(type) {
			case format.RuntimeTableProviderFactory:
				// Meta binds the same provider (and full operator set) as Manager.
				ops.Metadata.RequiredOperators = f.RequiredTableReadOperators()
			case format.RuntimeContainerInfoProviderFactory:
				ops.Metadata.RequiredOperators = f.RequiredContainerInfoOperators()
			case format.RuntimeMediaInfoProviderFactory:
				ops.Metadata.RequiredOperators = f.RequiredMediaInfoOperators()
			}
		}
		var read []string
		switch f := plugin.(type) {
		case format.RuntimeTableProviderFactory:
			read = f.RequiredTableReadOperators()
		case format.RuntimeScopeTableReaderFactory:
			read = f.RequiredScopeTableReadOperators()
		case format.RuntimeContainerSliceProviderFactory:
			read = f.RequiredContainerSliceOperators()
		}
		if ops.Read.RuntimeRequired && read != nil {
			ops.Read.RequiredOperators = read
		}
		if ops.Preview.RuntimeRequired && read != nil {
			ops.Preview.RequiredOperators = read
		}
		if f, ok := plugin.(format.RuntimeScopeTableWriterFactory); ok && ops.Write.RuntimeRequired {
			ops.Write.RequiredOperators = f.RequiredScopeTableWriteOperators()
		}
	}
	return ops
}
