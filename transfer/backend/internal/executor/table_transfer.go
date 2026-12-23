package executor

import (
	"context"
	"fmt"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/contentadapter"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/common/production"
	"github.com/addp/common/resume"
)

type TableEndpointKind string

const (
	TableEndpointNative  TableEndpointKind = "native"
	TableEndpointEncoded TableEndpointKind = "encoded"
	TableEndpointQuery   TableEndpointKind = "query"
)

type TableSourcePlan struct {
	EngineVersion        int64
	Kind                 TableEndpointKind
	ConnInfo             engineplugin.ConnectionInfo
	Path                 engineplugin.EngineCatalogPath
	Query                string
	RuntimeQuery         *engineplugin.QueryRequest
	ExpectedQueryReadSet *engineplugin.QueryReadSet
	QueryInputs          []TableQueryInput
	ReadOptions          map[string]interface{}
	ContentRead          engineplugin.ReadOptions
	Format               format.FormatType
	Layout               format.Layout
	ParseOptions         *format.ParseOptions
	ResumeMarker         *resume.Marker
	TableInfo            *datatype.TableInfo
	SpatialInfo          *datatype.SpatialInfo
	RelatedRefs          []format.RelatedRef
}

// TableQueryInput binds an owner-declared port to a native read leaf.
type TableQueryInput struct {
	Port string
	Path engineplugin.EngineCatalogPath
}

type TableTargetPlan struct {
	EngineVersion     int64
	Kind              TableEndpointKind
	ConnInfo          engineplugin.ConnectionInfo
	Path              engineplugin.EngineCatalogPath
	DeleteBeforeWrite bool
	ManagedExisting   bool
	ContentWrite      engineplugin.WriteOptions
	TablePrepare      engineplugin.TableWriteOptions
	TableWrite        engineplugin.BatchWriteOptions
	Format            format.FormatType
	FormatOptions     *format.WriteOptions
	ResumeMarker      *resume.Marker
}

func (p TableTargetPlan) IsFileGDBArchive() bool {
	return p.Kind == TableEndpointEncoded && p.Format == format.FormatFileGDB &&
		p.Path.EngineID == 0 && strings.HasSuffix(p.Path.StringPath(), format.FileGDBArchiveSuffix)
}

type TableTransferPlan struct {
	Source                 TableSourcePlan
	Target                 TableTargetPlan
	Transforms             []TableTransformPlan
	BatchSize              int
	ProgressCallback       TableProgressCallback
	TargetPreparedCallback func(context.Context, engineplugin.TableTargetPreparation) error
}

type GeometryBatchReprojectProvider interface {
	ReprojectGeometryBatch(ctx context.Context, geometries [][]byte, sourceCRS, targetCRS, geometryColumn string) ([][]byte, error)
}

type CRSDefinitionConverter interface {
	ConvertCRSDefinition(ctx context.Context, crsRef string, source *datatype.CRSDefinition, targetEncoding string) (*datatype.CRSDefinition, error)
}

type TableProgressCallback func(context.Context, TableProgressEvent) error

// TableSourceProtector is the Transfer-owned hook that binds an exact native
// source or the same immutable PreparedQuery to a local protection projection.
// The executor owns placement of the returned protector before transforms and
// target writes; Security policy state never enters this package.
type TableSourceProtector interface {
	PrepareCatalogTableProtection(context.Context, engineplugin.EngineCatalogPath, []datatype.FieldInfo) (*dataprotection.PreparedTableProtection, error)
	PrepareQueryProtection(context.Context, engineplugin.PreparedQuery) (*dataprotection.PreparedTableProtection, error)
}

type TableProgressEvent struct {
	BatchIndex     int64
	SourceOffset   int64
	BatchRows      int64
	RecordsRead    int64
	RecordsWritten int64
	ResumeMarker   *resume.Marker
	CommitMarker   *resume.Marker
	Final          bool
}

type TableTransformPlan struct {
	Type             string
	FieldMapping     *FieldMappingTransformPlan
	SpatialReproject *SpatialReprojectTransformPlan
}

type SpatialReprojectTransformPlan struct {
	GeometryColumn string
	SourceCRS      string
	TargetCRS      string
	Reproject      bool
}

type FieldMappingMode string

const (
	FieldMappingModeProject     FieldMappingMode = "project"
	FieldMappingModePassthrough FieldMappingMode = "passthrough"
)

type FieldMappingTransformPlan struct {
	Mode   FieldMappingMode
	Fields []FieldMappingFieldPlan
}

type FieldMappingFieldPlan struct {
	Source     string
	Target     string
	TargetType string
	Precision  *int
	Scale      *int
	Nullable   bool
	Default    interface{}
	Format     string
}

type TableTransferExecutor struct {
	SourceCatalogFacts         engineplugin.EngineCatalogFactsProvider
	TargetCatalogFacts         engineplugin.EngineCatalogFactsProvider
	SourceNativeReader         engineplugin.BatchReadableProvider
	SourceTableSessionProvider engineplugin.TableReadSessionProvider
	SourceQuerySessionProvider engineplugin.QueryReadSessionProvider
	SourceContentReader        engineplugin.ContentReadableProvider
	SourceTableReadProvider    format.TableReaderProvider
	SourceInfoProvider         format.TableInfoProvider
	SourceRuntimeTableProvider format.BoundTableProvider
	SourceMultiReadProvider    format.MultiTableReaderProvider
	SourceScopeReadProvider    format.ScopeTableReaderProvider
	TargetContentWriter        engineplugin.ContentWritableProvider
	TargetTableWriterProvider  format.TableWriterProvider
	TargetMultiProvider        format.MultiTableWriterProvider
	TargetScopeWriterProvider  format.ScopeTableWriterProvider
	TargetDeleteProvider       engineplugin.ResourceDeleteProvider
	TargetNativePreparer       engineplugin.TableWritePreparer
	TargetNativeWriter         engineplugin.BatchWritableProvider
	TargetTableSessionProvider engineplugin.TableWriteSessionProvider
	GeometryBatchReprojecter   GeometryBatchReprojectProvider
	CRSDefinitionConverter     CRSDefinitionConverter
	TargetCRSRequirements      format.CRSDefinitionWriteRequirementProvider
	SourceProtector            TableSourceProtector
	AuthorizeObjectSource      ObjectSourceAuthorizer
	AuthorizeNativeSource      engineplugin.GuardedTableReadAuthorizer
	PrivateImportSource        *client.ManagerImportSource
}

func NewTableTransferExecutor(sourceEngineType, targetEngineType string, sourceFormat, targetFormat format.FormatType) (*TableTransferExecutor, error) {
	sourcePlugin, err := engineplugin.Get(sourceEngineType)
	if err != nil {
		return nil, fmt.Errorf("get source engine plugin %q: %w", sourceEngineType, err)
	}
	targetPlugin, err := engineplugin.Get(targetEngineType)
	if err != nil {
		return nil, fmt.Errorf("get target engine plugin %q: %w", targetEngineType, err)
	}

	return NewTableTransferExecutorWithProviders(sourcePlugin, targetPlugin, sourceFormat, targetFormat)
}

func NewTableTransferExecutorWithProviders(sourcePlugin, targetPlugin engineplugin.EnginePlugin, sourceFormat, targetFormat format.FormatType) (*TableTransferExecutor, error) {

	executor := &TableTransferExecutor{}
	executor.SourceCatalogFacts, _ = sourcePlugin.(engineplugin.EngineCatalogFactsProvider)
	executor.TargetCatalogFacts, _ = targetPlugin.(engineplugin.EngineCatalogFactsProvider)
	if reader, ok := sourcePlugin.(engineplugin.BatchReadableProvider); ok {
		executor.SourceNativeReader = reader
	}
	executor.SourceTableSessionProvider, _ = sourcePlugin.(engineplugin.TableReadSessionProvider)
	executor.SourceQuerySessionProvider, _ = sourcePlugin.(engineplugin.QueryReadSessionProvider)
	if reader, ok := sourcePlugin.(engineplugin.ContentReadableProvider); ok {
		executor.SourceContentReader = reader
	}
	if sourceFormat != "" {
		executor.SourceInfoProvider, _ = format.GetTableInfoProvider(sourceFormat)
		executor.SourceTableReadProvider, _ = format.GetTableReaderProvider(sourceFormat)
		executor.SourceMultiReadProvider, _ = format.GetMultiTableReaderProvider(sourceFormat)
		executor.SourceScopeReadProvider, _ = format.GetScopeTableReaderProvider(sourceFormat)
	}

	if writer, ok := targetPlugin.(engineplugin.ContentWritableProvider); ok {
		executor.TargetContentWriter = writer
	}
	executor.TargetDeleteProvider, _ = targetPlugin.(engineplugin.ResourceDeleteProvider)
	if targetFormat != "" {
		executor.TargetTableWriterProvider, _ = format.GetTableWriterProvider(targetFormat)
		executor.TargetMultiProvider, _ = format.GetMultiTableWriterProvider(targetFormat)
		executor.TargetScopeWriterProvider, _ = format.GetScopeTableWriterProvider(targetFormat)
		executor.TargetCRSRequirements, _ = format.GetCRSDefinitionWriteRequirementProvider(targetFormat)
		if executor.TargetTableWriterProvider != nil {
			executor.TargetMultiProvider = nil
			executor.TargetScopeWriterProvider = nil
		} else if executor.TargetMultiProvider != nil {
			executor.TargetScopeWriterProvider = nil
		}
	}
	executor.TargetNativePreparer, _ = targetPlugin.(engineplugin.TableWritePreparer)
	if writer, ok := targetPlugin.(engineplugin.BatchWritableProvider); ok {
		executor.TargetNativeWriter = writer
	}
	executor.TargetTableSessionProvider, _ = targetPlugin.(engineplugin.TableWriteSessionProvider)

	return executor, nil
}

func (e *TableTransferExecutor) Execute(ctx context.Context, plan TableTransferPlan) (*TablePipelineMetrics, error) {
	if e == nil {
		return nil, fmt.Errorf("table transfer executor cannot be nil")
	}
	if plan.TargetPreparedCallback != nil && plan.Source.Path.EngineID > 0 && plan.Source.EngineVersion <= 0 {
		return nil, production.ErrEvidence
	}
	if e.AuthorizeNativeSource != nil && (plan.Source.Kind != TableEndpointNative || !plan.Target.IsFileGDBArchive()) {
		return nil, fmt.Errorf("%w: exact native authorization requires a FileGDB export", ErrProtectionPreparation)
	}
	source, err := e.openSource(plan.Source)
	if err != nil {
		return nil, err
	}
	if e.AuthorizeObjectSource != nil {
		if plan.Source.Kind != TableEndpointEncoded || plan.Source.Layout != format.LayoutSingle || plan.Source.Format != format.FormatParquet || plan.Target.Kind != TableEndpointNative {
			return nil, ErrProtectionPreparation
		}
		source = exactObjectBatchSource{source: source, path: plan.Source.Path, authorize: e.AuthorizeObjectSource}
	}
	target, err := e.openTarget(plan.Target)
	if err != nil {
		return nil, err
	}
	return (&TablePipeline{
		ObserveFieldLineage: func(ctx context.Context, read, written *datatype.TableInfo, derived []string) *TableFieldLineage {
			return e.observeFieldLineage(ctx, plan, source, read, written, derived)
		},
		Source:         source,
		sourceEngineID: plan.Source.Path.EngineID, sourceEngineVersion: plan.Source.EngineVersion,
		Target:                   target,
		Transforms:               plan.Transforms,
		BatchSize:                plan.BatchSize,
		ProgressCallback:         plan.ProgressCallback,
		TargetPreparedCallback:   plan.TargetPreparedCallback,
		GeometryBatchReprojecter: e.GeometryBatchReprojecter,
		verifyFileGDBSpatial:     plan.Target.IsFileGDBArchive(),
	}).Execute(ctx)
}

func (e *TableTransferExecutor) openSource(plan TableSourcePlan) (TableBatchSource, error) {
	switch plan.Kind {
	case TableEndpointQuery:
		if e.SourceQuerySessionProvider == nil {
			return nil, fmt.Errorf("query source requires query read session provider")
		}
		if plan.RuntimeQuery == nil {
			return nil, fmt.Errorf("query source requires runtime query request")
		}
		return &queryTableBatchSource{
			provider: e.SourceQuerySessionProvider, protector: e.SourceProtector,
			connInfo: plan.ConnInfo, request: *plan.RuntimeQuery,
			expectedReadSet: plan.ExpectedQueryReadSet, tableInfo: plan.TableInfo,
		}, nil
	case TableEndpointNative:
		if e.SourceNativeReader == nil && e.SourceTableSessionProvider == nil {
			return nil, fmt.Errorf("native table source requires batch reader or table read session")
		}
		return &nativeTableBatchSource{
			engineVersion:        plan.EngineVersion,
			catalogFacts:         e.SourceCatalogFacts,
			reader:               e.SourceNativeReader,
			tableSessionProvider: e.SourceTableSessionProvider,
			authorize:            e.AuthorizeNativeSource,
			protector:            e.SourceProtector,
			connInfo:             plan.ConnInfo,
			path:                 plan.Path,
			query:                plan.Query,
			readOptions:          plan.ReadOptions,
			resumeMarker:         plan.ResumeMarker,
			tableInfo:            plan.TableInfo,
			spatialInfo:          plan.SpatialInfo,
		}, nil
	case TableEndpointEncoded:
		if e.PrivateImportSource != nil && len(e.PrivateImportSource.Files) > 0 &&
			(plan.Format != format.FormatShapefile || plan.Layout == format.LayoutWhole || e.SourceMultiReadProvider == nil || e.SourceRuntimeTableProvider != nil) {
			return nil, fmt.Errorf("private import requires the Shapefile multi-file reader")
		}
		if e.SourceRuntimeTableProvider != nil {
			if plan.Layout != format.LayoutSingle {
				return nil, fmt.Errorf("runtime table source requires single layout")
			}
			return &encodedContentTableSource{runtimeProvider: e.SourceRuntimeTableProvider, parseOptions: plan.ParseOptions, resumeMarker: plan.ResumeMarker, tableInfo: plan.TableInfo}, nil
		}
		if e.SourceContentReader == nil {
			return nil, fmt.Errorf("encoded table source requires content reader")
		}
		if e.SourceScopeReadProvider != nil && (plan.Layout == format.LayoutWhole || (e.SourceTableReadProvider == nil && e.SourceMultiReadProvider == nil)) {
			return &encodedContentTableSource{
				reader:              e.SourceContentReader,
				scopeReaderProvider: e.SourceScopeReadProvider,
				connInfo:            plan.ConnInfo,
				path:                plan.Path,
				readOptions:         plan.ContentRead,
				parseOptions:        plan.ParseOptions,
				resumeMarker:        plan.ResumeMarker,
				tableInfo:           plan.TableInfo,
				spatialInfo:         plan.SpatialInfo,
			}, nil
		}
		if plan.Layout == format.LayoutWhole {
			return nil, fmt.Errorf("encoded whole scope table source requires scope table reader provider")
		}
		if e.SourceTableReadProvider == nil && e.SourceMultiReadProvider == nil {
			return nil, fmt.Errorf("encoded table source requires table reader provider")
		}
		contentReader := e.SourceContentReader
		if e.AuthorizeObjectSource != nil {
			contentReader = exactObjectContentReader{ContentReadableProvider: contentReader, path: plan.Path, authorize: e.AuthorizeObjectSource}
		}
		return &encodedContentTableSource{
			reader:              contentReader,
			tableProvider:       e.SourceTableReadProvider,
			multiReaderProvider: e.SourceMultiReadProvider,
			infoProvider:        e.SourceInfoProvider,
			connInfo:            plan.ConnInfo,
			path:                plan.Path,
			readOptions:         plan.ContentRead,
			parseOptions:        plan.ParseOptions,
			resumeMarker:        plan.ResumeMarker,
			tableInfo:           plan.TableInfo,
			spatialInfo:         plan.SpatialInfo,
			relatedRefs:         plan.RelatedRefs,
			privateImport:       e.PrivateImportSource,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported table source kind %q", plan.Kind)
	}
}

func (e *TableTransferExecutor) openTarget(plan TableTargetPlan) (TableBatchTarget, error) {
	var deleter *engineTargetResourceDeleter
	if plan.Kind != TableEndpointEncoded || e.TargetScopeWriterProvider == nil {
		var err error
		deleter, err = e.targetDeleter(plan)
		if err != nil {
			return nil, err
		}
	}
	switch plan.Kind {
	case TableEndpointEncoded:
		if e.TargetContentWriter == nil && e.TargetScopeWriterProvider == nil {
			return nil, fmt.Errorf("encoded table target requires content writer")
		}
		if e.TargetTableWriterProvider == nil && e.TargetMultiProvider == nil && e.TargetScopeWriterProvider == nil {
			return nil, fmt.Errorf("encoded table target requires table writer provider")
		}
		refBasePath, refPathMapper := encodedTargetRelatedRefMapping(plan.Path)
		return &encodedContentTableTarget{
			writer:              e.TargetContentWriter,
			deleter:             deleter,
			tableWriterProvider: e.TargetTableWriterProvider,
			multiProvider:       e.TargetMultiProvider,
			scopeWriterProvider: e.TargetScopeWriterProvider,
			fileGDBArchive:      plan.IsFileGDBArchive(),
			connInfo:            plan.ConnInfo,
			path:                plan.Path,
			refBasePath:         refBasePath,
			refPathMapper:       refPathMapper,
			writeOptions:        plan.ContentWrite,
			formatOptions:       plan.FormatOptions,
			resumeMarker:        plan.ResumeMarker,
			crsRequirements:     e.TargetCRSRequirements,
			crsConverter:        e.CRSDefinitionConverter,
		}, nil
	case TableEndpointNative:
		if e.TargetNativeWriter == nil && e.TargetTableSessionProvider == nil {
			return nil, fmt.Errorf("native table target requires batch writer or table write session")
		}
		if plan.ManagedExisting && e.TargetTableSessionProvider == nil {
			return nil, fmt.Errorf("managed existing table target requires table write session provider")
		}
		if !plan.ManagedExisting && e.TargetNativePreparer == nil {
			return nil, fmt.Errorf("target engine does not implement table write prepare")
		}
		return &nativeTableBatchTarget{
			definitionChecker:    tableWriteDefinitionChecker(e.TargetNativePreparer, e.TargetTableSessionProvider, e.TargetNativeWriter),
			deleter:              deleter,
			preparer:             e.TargetNativePreparer,
			writer:               e.TargetNativeWriter,
			tableSessionProvider: e.TargetTableSessionProvider,
			connInfo:             plan.ConnInfo,
			path:                 plan.Path,
			prepareOptions:       plan.TablePrepare,
			writeOptions:         plan.TableWrite,
			resumeMarker:         plan.ResumeMarker,
			replace:              plan.DeleteBeforeWrite,
			managedExisting:      plan.ManagedExisting,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported table target kind %q", plan.Kind)
	}
}

func tableWriteDefinitionChecker(providers ...interface{}) engineplugin.TableWriteDefinitionChecker {
	for _, provider := range providers {
		if checker, ok := provider.(engineplugin.TableWriteDefinitionChecker); ok {
			return checker
		}
	}
	return nil
}

func encodedTargetRelatedRefMapping(path engineplugin.EngineCatalogPath) (string, contentadapter.RefCatalogPathMapper) {
	bucket, objectPath := objectCatalogPathParts(path)
	if bucket == "" || objectPath == "" {
		return path.StringPath(), nil
	}
	return objectPath, contentadapter.SameObjectBucketPathMapper(path)
}

func objectCatalogPathParts(path engineplugin.EngineCatalogPath) (string, string) {
	bucket := ""
	parts := make([]string, 0, len(path.Segments))
	for _, segment := range path.Segments {
		name := strings.Trim(segment.Name, "/")
		if name == "" {
			continue
		}
		if bucket == "" && (segment.Term == engineplugin.EngineCatalogTermBucket || segment.Kind == engineplugin.EngineCatalogKindBucket) {
			bucket = name
			continue
		}
		if bucket != "" {
			parts = append(parts, name)
		}
	}
	return bucket, strings.Join(parts, "/")
}

func (e *TableTransferExecutor) targetDeleter(plan TableTargetPlan) (*engineTargetResourceDeleter, error) {
	if !plan.DeleteBeforeWrite {
		return nil, nil
	}
	if e.TargetDeleteProvider == nil {
		return nil, fmt.Errorf("target engine does not implement resource delete")
	}
	return &engineTargetResourceDeleter{
		provider: e.TargetDeleteProvider,
		connInfo: plan.ConnInfo,
		path:     plan.Path,
	}, nil
}
