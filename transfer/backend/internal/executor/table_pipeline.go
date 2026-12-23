package executor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/contentio"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/contentadapter"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/format"

	"github.com/addp/common/production"
	"github.com/addp/common/resume"
)

type TablePipelineMetrics struct {
	SourceEngineVersions []production.EngineVersion `json:"-"`
	SourceReadSet        *engineplugin.QueryReadSet
	PrivateImport        *production.PrivateUploadProof
	TargetPreparation    engineplugin.TableTargetPreparation
	// Internal Provider fact, not a public result or persisted Grant receipt.
	TargetTableDigest         string `json:"-"`
	TargetCreatedAndCommitted bool   `json:"-"`
	FieldLineage              *TableFieldLineage
	RecordsRead               int64
	RecordsWritten            int64
	Batches                   int64
	TargetRefs                []format.RelatedRef
}

type TableBatchSource interface {
	Open(ctx context.Context) (TableBatchReader, error)
}

type TableBatchReader interface {
	TableInfo() *datatype.TableInfo
	SpatialInfo() *datatype.SpatialInfo
	ReadBatch(ctx context.Context, limit int) (*engineplugin.BatchData, error)
	Close(ctx context.Context) error
	ResumeMarker() *resume.Marker
}

type TableBatchTarget interface {
	Open(ctx context.Context, tableInfo *datatype.TableInfo, spatialInfo *datatype.SpatialInfo) (TableBatchWriter, error)
}

type TableBatchWriter interface {
	WriteBatch(ctx context.Context, batch *engineplugin.BatchData) error
	Close(ctx context.Context) error
	Abort(ctx context.Context) error
	CommitMarker() *resume.Marker
	TargetRefs() []format.RelatedRef
}

type targetResourceDeleter interface {
	DeleteTarget(ctx context.Context) error
}

type engineTargetResourceDeleter struct {
	provider engineplugin.ResourceDeleteProvider
	connInfo engineplugin.ConnectionInfo
	path     engineplugin.EngineCatalogPath
}

func (d *engineTargetResourceDeleter) DeleteTarget(ctx context.Context) error {
	if d == nil || d.provider == nil {
		return nil
	}
	return d.provider.DeleteResource(ctx, d.connInfo, d.path)
}

type multiTargetResourceDeleter struct {
	provider engineplugin.ResourceDeleteProvider
	connInfo engineplugin.ConnectionInfo
	basePath engineplugin.EngineCatalogPath
	mapRef   contentadapter.RefCatalogPathMapper
	refs     []format.RelatedRef
}

func (d *multiTargetResourceDeleter) DeleteTarget(ctx context.Context) error {
	if d == nil || d.provider == nil {
		return nil
	}
	for _, ref := range d.refs {
		mapRef := d.mapRef
		if mapRef == nil {
			mapRef = func(ref contentio.Ref) (engineplugin.EngineCatalogPath, error) {
				return contentadapter.EngineCatalogPath(d.basePath, ref)
			}
		}
		path, err := mapRef(ref.Ref)
		if err != nil {
			return err
		}
		if err := d.provider.DeleteResource(ctx, d.connInfo, path); err != nil {
			return err
		}
	}
	return nil
}

type TablePipeline struct {
	sourceEngineID           uint
	sourceEngineVersion      int64
	ObserveFieldLineage      func(context.Context, *datatype.TableInfo, *datatype.TableInfo, []string) *TableFieldLineage
	Source                   TableBatchSource
	Target                   TableBatchTarget
	Transforms               []TableTransformPlan
	BatchSize                int
	ProgressCallback         TableProgressCallback
	TargetPreparedCallback   func(context.Context, engineplugin.TableTargetPreparation) error
	GeometryBatchReprojecter GeometryBatchReprojectProvider
	verifyFileGDBSpatial     bool
}

// ErrTargetMayHaveChanged records an entered native target mutation boundary.
// It never asserts a committed row count or an unsuccessful rollback.
var ErrTargetMayHaveChanged = errors.New("transfer target may have changed")

func (p *TablePipeline) Execute(ctx context.Context) (result *TablePipelineMetrics, execErr error) {
	if p == nil {
		return nil, fmt.Errorf("table pipeline cannot be nil")
	}
	if p.Source == nil {
		return nil, fmt.Errorf("table pipeline requires source")
	}
	if p.Target == nil {
		return nil, fmt.Errorf("table pipeline requires target")
	}
	if target, ok := p.Target.(*nativeTableBatchTarget); ok {
		target.effectsPossible = false
		target.preparation = engineplugin.TableTargetPreparation{}
		defer func() {
			if execErr != nil && target.effectsPossible {
				execErr = errors.Join(execErr, ErrTargetMayHaveChanged)
			}
		}()
	}
	transforms, err := buildTableTransforms(p.Transforms, p.GeometryBatchReprojecter)
	if err != nil {
		return nil, err
	}
	batchSize := p.BatchSize
	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}

	reader, err := p.Source.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("open table source: %w", err)
	}
	defer reader.Close(ctx)
	actualSources := productionSourcesFromReader(ctx, reader)
	var sourceVersions []production.EngineVersion
	if actualSources != nil && p.sourceEngineVersion > 0 {
		sourceVersions = []production.EngineVersion{{EngineID: int64(p.sourceEngineID), Version: p.sourceEngineVersion}}
		if err := production.ValidateEngineVersions(actualSources, sourceVersions); err != nil {
			return nil, err
		}
	}

	tableInfo := reader.TableInfo()
	spatialInfo := reader.SpatialInfo()
	var firstBatch *engineplugin.BatchData
	missingTableInfo := tableInfoEmpty(tableInfo)
	if missingTableInfo || p.verifyFileGDBSpatial {
		if err := engineplugin.CheckBoundedWrite(ctx); err != nil {
			return nil, err
		}
		firstBatch, err = reader.ReadBatch(ctx, batchSize)
		if err != nil {
			return nil, err
		}
		if missingTableInfo && firstBatch != nil && len(firstBatch.Rows) > 0 {
			tableInfo = tableInfoFromBatch(firstBatch)
			if spatialInfo == nil {
				spatialInfo = spatialInfoFromBatch(firstBatch)
			}
		}
	}
	if p.verifyFileGDBSpatial {
		spatialInfo, err = verifiedFileGDBSourceSpatial(spatialInfo, spatialInfoFromBatch(firstBatch))
		if err != nil {
			return nil, err
		}
	}
	sourceInfo := tableInfo.Clone()
	tableInfo, spatialInfo, err = applyTableInfoTransforms(tableInfo, spatialInfo, transforms)
	if err != nil {
		return nil, fmt.Errorf("transform table info: %w", err)
	}
	if tableInfo == nil {
		tableInfo = &datatype.TableInfo{}
	}
	for _, field := range tableInfo.Fields {
		if field.Temporal != nil {
			target, ok := p.Target.(*encodedContentTableTarget)
			if !ok || target.tableWriterProvider == nil || target.tableWriterProvider.Format() != format.FormatParquet {
				return nil, fmt.Errorf("field %q requires a target that preserves native temporal ticks; supported target is Parquet", field.Name)
			}
			break
		}
	}
	writer, err := p.Target.Open(ctx, tableInfo, spatialInfo)
	if err != nil {
		return nil, fmt.Errorf("open table target: %w", err)
	}
	writerClosed := false
	defer func() {
		if !writerClosed {
			_ = writer.Abort(context.Background())
		}
	}()

	metrics := &TablePipelineMetrics{SourceReadSet: actualSources, SourceEngineVersions: sourceVersions}
	if source, ok := reader.(*multiTableBatchReader); ok {
		metrics.PrivateImport = source.privateImport
	}
	if target, ok := p.Target.(*nativeTableBatchTarget); ok {
		metrics.TargetPreparation = target.preparation
	}
	if p.TargetPreparedCallback != nil {
		if err := p.TargetPreparedCallback(ctx, metrics.TargetPreparation); err != nil {
			return metrics, fmt.Errorf("persist target preparation: %w", err)
		}
	}
	if p.ObserveFieldLineage != nil {
		var derived []string
		if protected, ok := reader.(*protectedTableBatchReader); ok {
			derived = protected.derivedFields
		}
		metrics.FieldLineage = p.ObserveFieldLineage(ctx, sourceInfo, tableInfo, derived)
	}
	var lastSourceOffset int64
	for {
		batch := firstBatch
		if firstBatch != nil {
			firstBatch = nil
		} else {
			var err error
			if err := engineplugin.CheckBoundedWrite(ctx); err != nil {
				return metrics, err
			}
			batch, err = reader.ReadBatch(ctx, batchSize)
			if err != nil {
				return metrics, err
			}
		}
		if batch == nil || len(batch.Rows) == 0 {
			break
		}
		sourceOffset := batch.Offset
		lastSourceOffset = sourceOffset
		if len(transforms) > 0 {
			batch, err = applyBatchTransforms(ctx, batch, transforms)
			if err != nil {
				return metrics, fmt.Errorf("transform table batch at offset %d: %w", sourceOffset, err)
			}
		}
		if err := engineplugin.CheckBoundedWrite(ctx); err != nil {
			return metrics, err
		}
		if err := writer.WriteBatch(ctx, batch); err != nil {
			return metrics, err
		}
		rowCount := int64(len(batch.Rows))
		metrics.RecordsRead += rowCount
		metrics.RecordsWritten += rowCount
		metrics.Batches++
		if p.ProgressCallback != nil {
			if err := p.ProgressCallback(ctx, TableProgressEvent{
				BatchIndex:     metrics.Batches,
				SourceOffset:   sourceOffset,
				BatchRows:      rowCount,
				RecordsRead:    metrics.RecordsRead,
				RecordsWritten: metrics.RecordsWritten,
				ResumeMarker:   cloneResumeMarker(reader.ResumeMarker()),
				CommitMarker:   cloneResumeMarker(writer.CommitMarker()),
			}); err != nil {
				return metrics, fmt.Errorf("update table transfer progress at batch %d: %w", metrics.Batches, err)
			}
		}
	}
	if err := writer.Close(ctx); err != nil {
		return metrics, err
	}
	if evidence, ok := writer.(engineplugin.CreatedTableCommitEvidenceProvider); ok && metrics.TargetPreparation.Disposition == engineplugin.TableTargetCreated {
		metrics.TargetCreatedAndCommitted = evidence.CreatedTableCommitted()
		metrics.TargetTableDigest = evidence.CommittedTableDigest()
	}
	metrics.TargetRefs = writer.TargetRefs()
	writerClosed = true
	if p.ProgressCallback != nil {
		if err := p.ProgressCallback(ctx, TableProgressEvent{
			BatchIndex:     metrics.Batches,
			SourceOffset:   lastSourceOffset,
			RecordsRead:    metrics.RecordsRead,
			RecordsWritten: metrics.RecordsWritten,
			ResumeMarker:   cloneResumeMarker(reader.ResumeMarker()),
			CommitMarker:   cloneResumeMarker(writer.CommitMarker()),
			Final:          true,
		}); err != nil {
			return metrics, fmt.Errorf("update final table transfer checkpoint: %w", err)
		}
	}
	return metrics, nil
}

func tableInfoEmpty(tableInfo *datatype.TableInfo) bool {
	return tableInfo == nil || len(tableInfo.Fields) == 0
}

type nativeTableBatchSource struct {
	engineVersion        int64
	catalogFacts         engineplugin.EngineCatalogFactsProvider
	reader               engineplugin.BatchReadableProvider
	tableSessionProvider engineplugin.TableReadSessionProvider
	authorize            engineplugin.GuardedTableReadAuthorizer
	protector            TableSourceProtector
	connInfo             engineplugin.ConnectionInfo
	path                 engineplugin.EngineCatalogPath
	query                string
	readOptions          map[string]interface{}
	resumeMarker         *resume.Marker
	tableInfo            *datatype.TableInfo
	spatialInfo          *datatype.SpatialInfo
}

type queryTableBatchSource struct {
	lineage         *engineplugin.QueryOutputLineage
	provider        engineplugin.QueryReadSessionProvider
	protector       TableSourceProtector
	connInfo        engineplugin.ConnectionInfo
	request         engineplugin.QueryRequest
	expectedReadSet *engineplugin.QueryReadSet
	tableInfo       *datatype.TableInfo
}

func (s *queryTableBatchSource) Open(ctx context.Context) (TableBatchReader, error) {
	prepared, err := s.provider.PrepareQuery(ctx, s.connInfo, s.request)
	if err != nil {
		return nil, fmt.Errorf("prepare query read session: %w", err)
	}
	readSet, err := prepared.ReadSet(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolve query source read set: %w", err)
	}
	if err := validateExpectedQueryReadSet(s.expectedReadSet, readSet); err != nil {
		return nil, err
	}
	// Evidence failure leaves field lineage unavailable, without changing the read.
	lineage, lineageErr := prepared.OutputLineage(ctx)
	if lineageErr == nil && engineplugin.ValidateQueryOutputLineage(readSet, lineage) == nil {
		s.lineage = lineage.Clone()
	}
	var protect *dataprotection.PreparedTableProtection
	if s.protector != nil {
		protect, err = s.protector.PrepareQueryProtection(ctx, prepared)
		if err != nil {
			return nil, fmt.Errorf("%w: query: %w", ErrProtectionPreparation, err)
		}
	}
	session, err := s.provider.OpenQueryReadSession(ctx, prepared)
	if err != nil {
		return nil, fmt.Errorf("open query read session: %w", err)
	}
	if evidence, ok := session.(engineplugin.ReadSessionEvidence); ok {
		actual, proofErr := evidence.ReadSet(ctx)
		if proofErr == nil && actual != nil {
			if err := validateExpectedQueryReadSet(readSet, actual); err != nil {
				_ = session.Close(context.Background())
				return nil, err
			}
		}
	}
	reader := TableBatchReader(&queryTableBatchReader{session: session, tableInfo: s.tableInfo})
	if protect == nil {
		return reader, nil
	}
	return protectTableBatchReader(reader, protect.Apply, protect.DerivedFields)
}

func validateExpectedQueryReadSet(expected, actual *engineplugin.QueryReadSet) error {
	if expected == nil || len(expected.Paths) == 0 {
		return fmt.Errorf("query source expected read set is required")
	}
	if actual == nil || len(actual.Paths) == 0 {
		return fmt.Errorf("query source provider returned an empty read set")
	}
	expectedNormalized, err := engineplugin.NewQueryReadSet(expected.Paths...)
	if err != nil {
		return fmt.Errorf("query source expected read set is invalid: %w", err)
	}
	actualNormalized, err := engineplugin.NewQueryReadSet(actual.Paths...)
	if err != nil {
		return fmt.Errorf("query source provider read set is invalid: %w", err)
	}
	if !sameQueryReadPaths(expected.Paths, expectedNormalized.Paths) {
		return fmt.Errorf("query source expected read set must be canonical")
	}
	if !sameQueryReadPaths(actual.Paths, actualNormalized.Paths) {
		return fmt.Errorf("query source provider read set must be canonical")
	}
	if !sameQueryReadPaths(expected.Paths, actual.Paths) {
		return fmt.Errorf("query source read set does not match declared inputs: expected %v, actual %v",
			queryReadPathNames(expected.Paths), queryReadPathNames(actual.Paths))
	}
	return nil
}

func sameQueryReadPaths(left, right []engineplugin.EngineCatalogPath) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index].Version != right[index].Version || left[index].EngineID != right[index].EngineID ||
			len(left[index].Segments) != len(right[index].Segments) {
			return false
		}
		for segmentIndex := range left[index].Segments {
			if left[index].Segments[segmentIndex] != right[index].Segments[segmentIndex] {
				return false
			}
		}
	}
	return true
}

func queryReadPathNames(paths []engineplugin.EngineCatalogPath) []string {
	result := make([]string, 0, len(paths))
	for _, path := range paths {
		result = append(result, fmt.Sprintf("engine:%d/%s", path.EngineID, path.StringPath()))
	}
	return result
}

type queryTableBatchReader struct {
	session   engineplugin.QueryReadSession
	tableInfo *datatype.TableInfo
	closed    bool
}

func (r *queryTableBatchReader) ReadSet(ctx context.Context) (*engineplugin.QueryReadSet, error) {
	return readActualSessionSet(ctx, r.session)
}

func readActualSessionSet(ctx context.Context, session interface{}) (*engineplugin.QueryReadSet, error) {
	if evidence, ok := session.(engineplugin.ReadSessionEvidence); ok {
		return evidence.ReadSet(ctx)
	}
	return nil, engineplugin.ErrQueryReadSetUnresolved
}

func productionSourcesFromReader(ctx context.Context, reader TableBatchReader) *engineplugin.QueryReadSet {
	set, err := readActualSessionSet(ctx, reader)
	if err != nil || execution.ValidateProductionReadSet(set) != nil {
		return nil
	}
	return set.Clone()
}

func (r *queryTableBatchReader) TableInfo() *datatype.TableInfo { return r.tableInfo }

func (r *queryTableBatchReader) SpatialInfo() *datatype.SpatialInfo {
	return spatialInfoFromTableInfoOrFields(r.tableInfo)
}

func (r *queryTableBatchReader) ReadBatch(ctx context.Context, limit int) (*engineplugin.BatchData, error) {
	if r.closed {
		return &engineplugin.BatchData{}, nil
	}
	batch, err := r.session.ReadBatch(ctx, limit)
	if err != nil {
		_ = r.Close(ctx)
		return nil, err
	}
	if batch == nil || len(batch.Rows) == 0 || len(batch.Rows) < limit {
		if err := r.Close(ctx); err != nil {
			return batch, err
		}
	}
	return batch, nil
}

func (r *queryTableBatchReader) Close(ctx context.Context) error {
	if r.closed {
		return nil
	}
	r.closed = true
	return r.session.Close(ctx)
}

func (r *queryTableBatchReader) ResumeMarker() *resume.Marker { return nil }

func (s *nativeTableBatchSource) Open(ctx context.Context) (TableBatchReader, error) {
	var protect func(*engineplugin.QueryResult) error
	var validateSchema func([]datatype.FieldInfo) error
	var derivedFields []string
	var err error
	if s.protector != nil {
		fields := []datatype.FieldInfo(nil)
		if s.tableInfo != nil {
			fields = s.tableInfo.Fields
		}
		prepared, prepareErr := s.protector.PrepareCatalogTableProtection(ctx, s.path, fields)
		err = prepareErr
		if prepared != nil {
			protect = prepared.Apply
			derivedFields = prepared.DerivedFields
			validateSchema = prepared.ValidateSourceSchema
		}
		if err != nil {
			return nil, fmt.Errorf("%w: native table: %w", ErrProtectionPreparation, err)
		}
		// The managed-source validator captures the same projections as Apply.
		// Unmanaged sources retain their existing native read path.
		if validateSchema != nil && s.authorize == nil {
			if s.catalogFacts == nil {
				return nil, fmt.Errorf("%w: native source catalog facts required", ErrProtectionPreparation)
			}
			factsCtx := engineplugin.WithPoolEngineVersion(ctx, s.path.EngineID, s.engineVersion)
			facts, err := s.catalogFacts.DescribeEngineCatalogFacts(factsCtx, s.connInfo, s.path, engineplugin.EngineCatalogFactsOptions{})
			if err != nil {
				return nil, fmt.Errorf("%w: describe native source table: %w", ErrProtectionPreparation, err)
			}
			var liveFields []datatype.FieldInfo
			if table := engineplugin.EngineCatalogFactsTableInfo(facts); table != nil {
				liveFields = table.Fields
			}
			if err := validateSchema(liveFields); err != nil {
				return nil, fmt.Errorf("%w: native table: %w", ErrProtectionPreparation, err)
			}
		}
	}
	if s.authorize != nil {
		session, err := s.openGuardedSession(ctx, validateSchema)
		if err != nil {
			return nil, err
		}
		reader := &nativeTableSessionBatchReader{session: session, tableInfo: s.tableInfo, spatialInfo: s.spatialInfo}
		return protectTableBatchReader(reader, protect, derivedFields)
	}
	if s.tableSessionProvider != nil {
		session, err := s.tableSessionProvider.OpenTableReadSession(ctx, s.connInfo, s.path, engineplugin.TableReadSessionOptions{
			Query:        s.query,
			Hints:        s.readOptions,
			ResumeMarker: cloneResumeMarker(s.resumeMarker),
		})
		if err != nil {
			return nil, fmt.Errorf("open native table read session: %w", err)
		}
		reader := TableBatchReader(&nativeTableSessionBatchReader{session: session, tableInfo: s.tableInfo, spatialInfo: s.spatialInfo})
		return protectTableBatchReader(reader, protect, derivedFields)
	}
	if s.reader == nil {
		return nil, fmt.Errorf("native table source requires batch reader")
	}
	reader := TableBatchReader(&nativeOffsetBatchReader{
		reader:      s.reader,
		connInfo:    s.connInfo,
		path:        s.path,
		query:       s.query,
		readOptions: cloneBatchHints(s.readOptions),
		tableInfo:   s.tableInfo,
		spatialInfo: s.spatialInfo,
	})
	return protectTableBatchReader(reader, protect, derivedFields)
}

func (s *nativeTableBatchSource) openGuardedSession(ctx context.Context, validateSchema func([]datatype.FieldInfo) error) (engineplugin.TableReadSession, error) {
	provider, ok := s.tableSessionProvider.(engineplugin.GuardedTableReadSessionProvider)
	if !ok {
		return nil, fmt.Errorf("%w: source does not support guarded native reads", ErrProtectionPreparation)
	}
	expected, err := engineplugin.NewQueryReadSet(s.path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProtectionPreparation, err)
	}
	calls := 0
	authorized := false
	session, err := provider.OpenGuardedTableReadSession(ctx, s.connInfo, s.path, engineplugin.TableReadSessionOptions{
		Query: s.query, Hints: s.readOptions, ResumeMarker: cloneResumeMarker(s.resumeMarker),
	}, func(ctx context.Context, actual *engineplugin.QueryReadSet, fields []datatype.FieldInfo) error {
		calls++
		if calls != 1 || !reflect.DeepEqual(expected, actual) || len(fields) == 0 {
			return engineplugin.ErrQueryReadSetUnresolved
		}
		if validateSchema != nil {
			if err := validateSchema(fields); err != nil {
				return err
			}
		}
		if err := s.authorize(ctx, actual, fields); err != nil {
			return err
		}
		authorized = true
		return nil
	})
	if err != nil || session == nil || calls != 1 || !authorized {
		if session != nil {
			_ = session.Close(context.Background())
		}
		if err == nil {
			err = engineplugin.ErrQueryReadSetUnresolved
		}
		return nil, fmt.Errorf("%w: guarded source: %w", ErrProtectionPreparation, err)
	}
	observed, err := readActualSessionSet(ctx, session)
	if err != nil || !reflect.DeepEqual(expected, observed) {
		_ = session.Close(context.Background())
		return nil, fmt.Errorf("%w: guarded session evidence changed: %w", ErrProtectionPreparation, engineplugin.ErrQueryReadSetUnresolved)
	}
	return session, nil
}

type nativeTableSessionBatchReader struct {
	session     engineplugin.TableReadSession
	tableInfo   *datatype.TableInfo
	spatialInfo *datatype.SpatialInfo
	closed      bool
}

func (r *nativeTableSessionBatchReader) ReadSet(ctx context.Context) (*engineplugin.QueryReadSet, error) {
	return readActualSessionSet(ctx, r.session)
}

func (r *nativeTableSessionBatchReader) TableInfo() *datatype.TableInfo {
	return r.tableInfo
}

func (r *nativeTableSessionBatchReader) SpatialInfo() *datatype.SpatialInfo {
	if r.spatialInfo != nil {
		return r.spatialInfo.Clone()
	}
	return spatialInfoFromTableInfoOrFields(r.tableInfo)
}

func (r *nativeTableSessionBatchReader) ReadBatch(ctx context.Context, limit int) (*engineplugin.BatchData, error) {
	if r.closed {
		return &engineplugin.BatchData{}, nil
	}
	batch, err := r.session.ReadBatch(ctx, limit)
	if err != nil {
		_ = r.Close(ctx)
		return nil, err
	}
	if tableInfoEmpty(r.tableInfo) && !tableInfoEmpty(tableInfoFromBatch(batch)) {
		r.tableInfo = tableInfoFromBatch(batch)
	}
	if !tableInfoEmpty(r.tableInfo) && batch != nil && batch.Spatial == nil {
		batch.Spatial = r.SpatialInfo()
	}
	if batch == nil || len(batch.Rows) == 0 || len(batch.Rows) < limit {
		if err := r.Close(ctx); err != nil {
			return batch, err
		}
	}
	return batch, nil
}

func (r *nativeTableSessionBatchReader) Close(ctx context.Context) error {
	if r.closed {
		return nil
	}
	r.closed = true
	return r.session.Close(ctx)
}

func (r *nativeTableSessionBatchReader) ResumeMarker() *resume.Marker {
	if markerProvider, ok := r.session.(engineplugin.ResumeMarkerProvider); ok {
		return markerProvider.ResumeMarker()
	}
	return nil
}

type nativeOffsetBatchReader struct {
	reader      engineplugin.BatchReadableProvider
	connInfo    engineplugin.ConnectionInfo
	path        engineplugin.EngineCatalogPath
	query       string
	readOptions map[string]interface{}
	offset      int64
	tableInfo   *datatype.TableInfo
	spatialInfo *datatype.SpatialInfo
	done        bool
}

func (r *nativeOffsetBatchReader) TableInfo() *datatype.TableInfo {
	return r.tableInfo
}

func (r *nativeOffsetBatchReader) SpatialInfo() *datatype.SpatialInfo {
	if r.spatialInfo != nil {
		return r.spatialInfo.Clone()
	}
	return spatialInfoFromTableInfoOrFields(r.tableInfo)
}

func (r *nativeOffsetBatchReader) ReadBatch(ctx context.Context, limit int) (*engineplugin.BatchData, error) {
	if r.done {
		return &engineplugin.BatchData{}, nil
	}
	batch, err := r.reader.ReadBatch(ctx, r.connInfo, r.path, engineplugin.BatchReadOptions{
		Limit:  limit,
		Offset: r.offset,
		Query:  r.query,
		Hints:  cloneBatchHints(r.readOptions),
	})
	if err != nil {
		return nil, fmt.Errorf("read native source batch at offset %d: %w", r.offset, err)
	}
	if batch != nil {
		r.offset += int64(len(batch.Rows))
		if tableInfoEmpty(r.tableInfo) && !tableInfoEmpty(tableInfoFromBatch(batch)) {
			r.tableInfo = tableInfoFromBatch(batch)
		}
		if len(batch.Rows) < limit {
			r.done = true
		}
	}
	return batch, nil
}

func (r *nativeOffsetBatchReader) Close(context.Context) error {
	return nil
}

func (r *nativeOffsetBatchReader) ResumeMarker() *resume.Marker {
	return nil
}

type encodedContentTableSource struct {
	runtimeProvider     format.BoundTableProvider
	reader              engineplugin.ContentReadableProvider
	tableProvider       format.TableReaderProvider
	multiReaderProvider format.MultiTableReaderProvider
	scopeReaderProvider format.ScopeTableReaderProvider
	infoProvider        format.TableInfoProvider
	connInfo            engineplugin.ConnectionInfo
	path                engineplugin.EngineCatalogPath
	readOptions         engineplugin.ReadOptions
	parseOptions        *format.ParseOptions
	resumeMarker        *resume.Marker
	tableInfo           *datatype.TableInfo
	spatialInfo         *datatype.SpatialInfo
	relatedRefs         []format.RelatedRef
	privateImport       *client.ManagerImportSource
}

func (s *encodedContentTableSource) Open(ctx context.Context) (TableBatchReader, error) {
	parseOptions := parseOptionsWithResumeMarker(s.parseOptions, s.resumeMarker)
	if s.runtimeProvider != nil {
		reader, err := s.runtimeProvider.OpenTableReader(ctx, parseOptions)
		if err != nil {
			return nil, err
		}
		if err = validateEncodedTableFields(s.tableInfo, reader.Fields(), parseOptions, false); err != nil {
			_ = reader.Close(ctx)
			return nil, err
		}
		actual := tableInfoFromFormatReader(reader)
		if !tableInfoEmpty(s.tableInfo) {
			var selection *format.FieldSelectionOptions
			if parseOptions != nil {
				selection = parseOptions.FieldSelection
			}
			declared, err := format.ApplyFieldSelectionToTableInfo(s.tableInfo, selection)
			if err != nil {
				_ = reader.Close(ctx)
				return nil, err
			}
			for i, f := range declared.Fields {
				g := actual.Fields[i]
				if f.Type != g.Type || f.Precision != g.Precision || f.Scale != g.Scale {
					_ = reader.Close(ctx)
					return nil, fmt.Errorf("runtime source schema differs from declared table")
				}
			}
		}
		return &multiTableBatchReader{tableReader: reader, tableInfo: actual, batchFields: tableInfoFields(actual)}, nil
	}

	if s.scopeReaderProvider != nil {
		scope := contentRefFromCatalogPath(s.path)
		scope.Role = contentio.RoleScope
		tableReader, err := s.scopeReaderProvider.OpenTableScopeReader(ctx, s.scopeReader(), scope, parseOptions)
		if err != nil {
			return nil, fmt.Errorf("open encoded source scope table reader: %w", err)
		}
		tableInfo := s.tableInfo
		spatialInfo := s.spatialInfo.Clone()
		if tableInfoEmpty(tableInfo) {
			tableInfo = tableInfoFromFormatReader(tableReader)
		}
		if spatialInfo == nil {
			spatialInfo = spatialInfoFromFormatReader(tableReader)
		}
		return &multiTableBatchReader{
			tableReader: tableReader,
			tableInfo:   tableInfo,
			spatialInfo: spatialInfo,
			batchFields: tableInfoFields(tableInfo),
		}, nil
	}

	if s.multiReaderProvider != nil {
		specs := s.multiReaderProvider.RelatedRefSpecs()
		reader, refs := s.refReader(specs)
		var verified *verifiedImportReader
		if s.privateImport != nil && len(s.privateImport.Files) > 0 {
			var err error
			verified, refs, err = newVerifiedImportReader(reader, format.SameBasenameRelatedRefs(s.path.StringPath(), specs), s.privateImport)
			if err != nil {
				return nil, err
			}
			reader = verified
		}
		tableReader, err := s.multiReaderProvider.OpenMultiTableReader(ctx, reader, refs, parseOptions)
		if err != nil {
			return nil, fmt.Errorf("open encoded source multi table reader: %w", err)
		}
		var proof *production.PrivateUploadProof
		if verified != nil {
			proof, err = verified.proof()
			if err != nil {
				_ = tableReader.Close(ctx)
				return nil, err
			}
		}
		tableInfo := s.tableInfo
		spatialInfo := s.spatialInfo.Clone()
		if tableInfoEmpty(tableInfo) {
			tableInfo = tableInfoFromFormatReader(tableReader)
		}
		if spatialInfo == nil {
			spatialInfo = spatialInfoFromFormatReader(tableReader)
		}
		return &multiTableBatchReader{
			tableReader:   tableReader,
			privateImport: proof,
			tableInfo:     tableInfo,
			spatialInfo:   spatialInfo,
			batchFields:   tableInfoFields(tableInfo),
		}, nil
	}

	tableInfo := s.tableInfo
	var described *format.TableDescribeResult
	if tableInfoEmpty(tableInfo) {
		var err error
		described, err = s.describeTable(ctx)
		if err != nil {
			return nil, err
		}
		tableInfo = format.TableInfoFromDescribeResult(described)
		if described != nil {
			s.spatialInfo = described.Spatial.Clone()
		}
	}
	if s.tableProvider == nil {
		return nil, fmt.Errorf("encoded source requires table reader provider")
	}

	input, err := s.contentReader().Open(ctx, contentRefFromCatalogPath(s.path))
	if err != nil {
		return nil, fmt.Errorf("open encoded source content: %w", err)
	}
	tableReader, err := s.tableProvider.OpenTableReader(ctx, input, parseOptions)
	if err != nil {
		_ = input.Close()
		return nil, fmt.Errorf("open encoded source table reader: %w", err)
	}
	actualFields := tableReader.Fields()
	checkIntegerTypes := s.infoProvider != nil && format.UsesTextIntegerInference(s.tableProvider.Format()) && !tableInfoEmpty(s.tableInfo)
	// A CSV reader exposes the header of its actual stream. Keep that check even
	// when a separate full Describe is needed to compare exact numeric types.
	if len(actualFields) > 0 {
		err = validateEncodedTableFields(tableInfo, actualFields, parseOptions, false)
	}
	if err == nil && !tableInfoEmpty(tableInfo) && (len(actualFields) == 0 || checkIntegerTypes) {
		if described == nil {
			described, err = s.describeTable(ctx)
		}
		if err == nil {
			if described == nil || described.Table == nil {
				err = fmt.Errorf("encoded source schema is unavailable before reading rows")
			} else {
				err = validateEncodedTableFields(tableInfo, described.Table.Fields, parseOptions, checkIntegerTypes)
			}
		}
	}
	if err != nil {
		_ = tableReader.Close(ctx)
		_ = input.Close()
		return nil, err
	}
	if tableInfoEmpty(tableInfo) {
		tableInfo = tableInfoFromFormatReader(tableReader)
	}
	spatialInfo := s.spatialInfo.Clone()
	if spatialInfo == nil && described != nil {
		spatialInfo = described.Spatial.Clone()
	}
	if spatialInfo == nil {
		spatialInfo = spatialInfoFromFormatReader(tableReader)
	}
	return &encodedTableBatchReader{input: input, tableReader: tableReader, tableInfo: tableInfo, spatialInfo: spatialInfo, batchFields: tableInfoFields(tableInfo)}, nil
}

func validateEncodedTableFields(info *datatype.TableInfo, actual []datatype.FieldInfo, options *format.ParseOptions, checkIntegerTypes bool) error {
	if tableInfoEmpty(info) {
		return nil
	}
	var selection *format.FieldSelectionOptions
	if options != nil {
		selection = options.FieldSelection
	}
	declared, err := format.ApplyFieldSelectionToTableInfo(info, selection)
	if err != nil {
		return fmt.Errorf("select encoded source declared fields: %w", err)
	}
	if len(declared.Fields) != len(actual) {
		return fmt.Errorf("encoded source field count differs from declared table")
	}
	for i, field := range declared.Fields {
		if field.Name != actual[i].Name {
			// A misread header can contain data; never include its value in errors.
			return fmt.Errorf("encoded source field %d differs from declared table", i+1)
		}
		if checkIntegerTypes && format.IntegerMetadataNeedsRefresh(actual[i], field) {
			return fmt.Errorf("encoded source field %d requires refreshed integer metadata", i+1)
		}
	}
	return nil
}

func parseOptionsWithResumeMarker(options *format.ParseOptions, marker *resume.Marker) *format.ParseOptions {
	if marker == nil {
		return options
	}
	if options == nil {
		options = format.DefaultParseOptions()
	}
	copied := *options
	copied.ResumeMarker = marker.Clone()
	return &copied
}

func cloneResumeMarker(marker *resume.Marker) *resume.Marker {
	if marker == nil {
		return nil
	}
	return marker.Clone()
}

type multiTableBatchReader struct {
	privateImport *production.PrivateUploadProof
	tableReader   format.TableReader
	tableInfo     *datatype.TableInfo
	spatialInfo   *datatype.SpatialInfo
	// Batch metadata is frozen after the first reader call. Some format readers
	// only expose spatial facts after that call.
	batchFields []datatype.FieldInfo
	offset      int64
}

func (r *multiTableBatchReader) TableInfo() *datatype.TableInfo {
	if !tableInfoEmpty(r.tableInfo) {
		return r.tableInfo
	}
	return tableInfoFromFormatReader(r.tableReader)
}

func (r *multiTableBatchReader) SpatialInfo() *datatype.SpatialInfo {
	if r.spatialInfo != nil {
		return r.spatialInfo.Clone()
	}
	return spatialInfoFromFormatReader(r.tableReader)
}

func (r *multiTableBatchReader) ReadBatch(ctx context.Context, limit int) (*engineplugin.BatchData, error) {
	rows, err := r.tableReader.ReadRows(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("read encoded source multi table rows at offset %d: %w", r.offset, err)
	}
	if r.batchFields == nil && !tableInfoEmpty(r.TableInfo()) {
		r.batchFields = tableInfoFields(r.TableInfo())
	}
	if r.spatialInfo == nil {
		r.spatialInfo = spatialInfoFromFormatReader(r.tableReader)
	}
	batch := &engineplugin.BatchData{
		Rows:    rows,
		Fields:  r.batchFields,
		Spatial: r.spatialInfo,
		Offset:  r.offset,
	}
	r.offset += int64(len(rows))
	return batch, nil
}

func (r *multiTableBatchReader) Close(ctx context.Context) error {
	if r.tableReader == nil {
		return nil
	}
	return r.tableReader.Close(ctx)
}

func (r *multiTableBatchReader) ResumeMarker() *resume.Marker {
	if markerProvider, ok := r.tableReader.(format.ResumeMarkerProvider); ok {
		return markerProvider.ResumeMarker()
	}
	return nil
}

func (s *encodedContentTableSource) describeTable(ctx context.Context) (*format.TableDescribeResult, error) {
	if s.infoProvider == nil {
		return nil, nil
	}
	input, err := s.contentReader().Open(ctx, contentRefFromCatalogPath(s.path))
	if err != nil {
		return nil, fmt.Errorf("open encoded source content for table info: %w", err)
	}
	info, describeErr := s.infoProvider.DescribeTable(ctx, input, s.parseOptions)
	closeErr := input.Close()
	if describeErr != nil {
		return nil, fmt.Errorf("describe encoded source table: %w", describeErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close encoded source content after table info: %w", closeErr)
	}
	return info, nil
}

func tableInfoFromFormatReader(reader format.TableReader) *datatype.TableInfo {
	if reader == nil {
		return nil
	}
	info := &datatype.TableInfo{
		Fields: reader.Fields(),
	}
	return info
}

func spatialInfoFromFormatReader(reader format.TableReader) *datatype.SpatialInfo {
	if spatialProvider, ok := reader.(format.TableSpatialInfoProvider); ok {
		return spatialProvider.SpatialInfo().Clone()
	}
	return nil
}

func spatialInfoFromTableInfoOrFields(info *datatype.TableInfo) *datatype.SpatialInfo {
	if info == nil {
		return nil
	}
	for _, field := range info.Fields {
		if datatype.IsSpatialFieldType(field.Type) {
			return datatype.NewSingleGeometrySpatialInfo(field.Name, "", 0, 0)
		}
	}
	return nil
}

type encodedTableBatchReader struct {
	input       io.Closer
	tableReader format.TableReader
	tableInfo   *datatype.TableInfo
	spatialInfo *datatype.SpatialInfo
	// Batch metadata is frozen after the first reader call. Some format readers
	// only expose spatial facts after that call.
	batchFields []datatype.FieldInfo
	offset      int64
}

func (r *encodedTableBatchReader) TableInfo() *datatype.TableInfo {
	if !tableInfoEmpty(r.tableInfo) {
		return r.tableInfo
	}
	return tableInfoFromFormatReader(r.tableReader)
}

func (r *encodedTableBatchReader) SpatialInfo() *datatype.SpatialInfo {
	if r.spatialInfo != nil {
		return r.spatialInfo.Clone()
	}
	return spatialInfoFromFormatReader(r.tableReader)
}

func (r *encodedTableBatchReader) ReadBatch(ctx context.Context, limit int) (*engineplugin.BatchData, error) {
	rows, err := r.tableReader.ReadRows(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("read encoded source rows at offset %d: %w", r.offset, err)
	}
	if r.batchFields == nil && !tableInfoEmpty(r.TableInfo()) {
		r.batchFields = tableInfoFields(r.TableInfo())
	}
	if r.spatialInfo == nil {
		r.spatialInfo = spatialInfoFromFormatReader(r.tableReader)
	}
	batch := &engineplugin.BatchData{
		Rows:    rows,
		Fields:  r.batchFields,
		Spatial: r.spatialInfo,
		Offset:  r.offset,
	}
	r.offset += int64(len(rows))
	return batch, nil
}

func (r *encodedTableBatchReader) Close(ctx context.Context) error {
	var firstErr error
	if r.tableReader != nil {
		firstErr = r.tableReader.Close(ctx)
	}
	if r.input != nil {
		if err := r.input.Close(); firstErr == nil && err != nil {
			firstErr = err
		}
	}
	return firstErr
}

func (r *encodedTableBatchReader) ResumeMarker() *resume.Marker {
	if markerProvider, ok := r.tableReader.(format.ResumeMarkerProvider); ok {
		return markerProvider.ResumeMarker()
	}
	return nil
}

func (s *encodedContentTableSource) contentReader() contentio.Reader {
	return contentadapter.NewMappedReader(s.reader, s.connInfo, contentadapter.FixedPathMapper(s.path), s.readOptions)
}

func (s *encodedContentTableSource) scopeReader() contentio.Reader {
	return contentadapter.NewMappedReader(s.reader, s.connInfo, contentadapter.ScopePathMapper(s.path), s.readOptions)
}

func (s *encodedContentTableSource) refReader(specs []format.RelatedRefSpec) (contentio.Reader, []format.RelatedRef) {
	if len(s.relatedRefs) > 0 {
		return contentadapter.NewReader(s.reader, s.connInfo, s.path, s.readOptions), append([]format.RelatedRef(nil), s.relatedRefs...)
	}
	return contentadapter.NewReader(s.reader, s.connInfo, s.path, s.readOptions), format.SameBasenameRelatedRefs(s.path.StringPath(), specs)
}

type nativeTableBatchTarget struct {
	preparation          engineplugin.TableTargetPreparation
	effectsPossible      bool
	definitionChecker    engineplugin.TableWriteDefinitionChecker
	deleter              *engineTargetResourceDeleter
	preparer             engineplugin.TableWritePreparer
	writer               engineplugin.BatchWritableProvider
	tableSessionProvider engineplugin.TableWriteSessionProvider
	connInfo             engineplugin.ConnectionInfo
	path                 engineplugin.EngineCatalogPath
	prepareOptions       engineplugin.TableWriteOptions
	writeOptions         engineplugin.BatchWriteOptions
	resumeMarker         *resume.Marker
	replace              bool
	managedExisting      bool
}

func (t *nativeTableBatchTarget) Open(ctx context.Context, tableInfo *datatype.TableInfo, spatialInfo *datatype.SpatialInfo) (TableBatchWriter, error) {
	t.preparation = engineplugin.TableTargetPreparation{}
	guarded := engineplugin.CurrentBoundedWrite(ctx) != nil
	if guarded {
		_, ok := t.preparer.(engineplugin.TableTargetPreparer)
		if t.tableSessionProvider == nil || !t.managedExisting && !ok {
			return nil, engineplugin.ErrBoundedTargetChanged
		}
		if err := engineplugin.CheckBoundedWrite(ctx); err != nil {
			return nil, err
		}
	}
	if t.definitionChecker != nil {
		definition := engineplugin.TableWriteDefinitionFromOptions(engineplugin.TableWriteOptions{Fields: tableInfoFields(tableInfo), SpatialInfo: spatialInfo})
		if err := t.definitionChecker.CheckTableWriteDefinition(definition).UnsupportedError(); err != nil {
			return nil, fmt.Errorf("check native table write definition before target effects: %w", err)
		}
	}
	if t.managedExisting && t.deleter != nil {
		return nil, fmt.Errorf("managed existing table target must not delete the target")
	}
	if !t.managedExisting {
		if preparer, ok := t.preparer.(engineplugin.TableTargetPreparer); ok {
			t.effectsPossible = true
			preparation, err := preparer.PrepareTableTarget(ctx, t.connInfo, t.path, engineplugin.TableTargetPrepareOptions{
				Definition:       engineplugin.TableWriteOptions{Fields: tableInfoFields(tableInfo), SpatialInfo: spatialInfo.Clone()},
				RecreateExisting: t.replace,
			})
			if err != nil {
				return nil, fmt.Errorf("prepare native table target: %w", err)
			}
			t.preparation = preparation
		} else {
			if t.deleter != nil {
				t.effectsPossible = true
				if err := t.deleter.DeleteTarget(ctx); err != nil {
					return nil, fmt.Errorf("delete native table target before write: %w", err)
				}
			}
			if err := t.prepare(ctx, tableInfo, spatialInfo); err != nil {
				return nil, err
			}
		}
	}
	fields := tableInfoFields(tableInfo)
	// A newly observed MySQL table needs one transaction through the final
	// commit even when the plan spells out its insert method.
	method := strings.ToLower(strings.TrimSpace(t.writeOptions.Method))
	createdInsert := t.preparation.CreationWitness != "" && len(t.path.Segments) == 3 && t.path.Segments[1].Term == engineplugin.EngineCatalogTermDatabase && (method == "insert" || method == "mysql_insert")
	if t.tableSessionProvider != nil && (guarded || isCopyWriteMethod(method) || createdInsert) {
		if t.replace && !t.managedExisting {
			t.effectsPossible = true
		}
		session, err := t.tableSessionProvider.OpenTableWriteSession(ctx, t.connInfo, t.path, engineplugin.TableWriteSessionOptions{
			Method:            t.writeOptions.Method,
			Fields:            fields,
			SpatialInfo:       spatialInfo,
			ResumeMarker:      cloneResumeMarker(t.resumeMarker),
			Replace:           t.replace && !t.managedExisting,
			TargetPreparation: t.preparation,
		})
		if err != nil {
			return nil, fmt.Errorf("open native table write session: %w", err)
		}
		return &nativeTableSessionBatchWriter{session: session, fields: fields, spatialInfo: spatialInfo, effectsPossible: &t.effectsPossible}, nil
	}
	if t.writer == nil {
		return nil, fmt.Errorf("native table target requires batch writer")
	}
	return &nativeDirectBatchWriter{
		effectsPossible: &t.effectsPossible,
		writer:          t.writer,
		connInfo:        t.connInfo,
		path:            t.path,
		writeOptions:    t.writeOptions,
		fields:          fields,
		spatialInfo:     spatialInfo,
	}, nil
}

func (t *nativeTableBatchTarget) prepare(ctx context.Context, tableInfo *datatype.TableInfo, spatialInfo *datatype.SpatialInfo) error {
	if t.preparer == nil {
		return fmt.Errorf("target engine does not implement table write prepare")
	}
	opts := engineplugin.TableWriteOptions{
		Fields:      tableInfoFields(tableInfo),
		SpatialInfo: spatialInfo.Clone(),
	}
	t.effectsPossible = true
	if err := t.preparer.PrepareTableWrite(ctx, t.connInfo, t.path, opts); err != nil {
		return fmt.Errorf("prepare native table write: %w", err)
	}
	return nil
}

type nativeDirectBatchWriter struct {
	effectsPossible *bool
	writer          engineplugin.BatchWritableProvider
	connInfo        engineplugin.ConnectionInfo
	path            engineplugin.EngineCatalogPath
	writeOptions    engineplugin.BatchWriteOptions
	fields          []datatype.FieldInfo
	spatialInfo     *datatype.SpatialInfo
}

func (w *nativeDirectBatchWriter) WriteBatch(ctx context.Context, batch *engineplugin.BatchData) error {
	if batch == nil || len(batch.Rows) == 0 {
		return nil
	}
	batch = batchWithTargetFields(batch, w.fields, w.spatialInfo)
	if w.effectsPossible != nil {
		*w.effectsPossible = true
	}
	if err := w.writer.WriteBatch(ctx, w.connInfo, w.path, batch, w.writeOptions); err != nil {
		return fmt.Errorf("write native table batch at offset %d: %w", batch.Offset, err)
	}
	return nil
}

func (w *nativeDirectBatchWriter) Close(context.Context) error {
	return nil
}

func (w *nativeDirectBatchWriter) Abort(context.Context) error {
	return nil
}

func (w *nativeDirectBatchWriter) CommitMarker() *resume.Marker {
	return nil
}

func (w *nativeDirectBatchWriter) TargetRefs() []format.RelatedRef {
	return nil
}

func batchWithTargetFields(batch *engineplugin.BatchData, fields []datatype.FieldInfo, spatialInfo *datatype.SpatialInfo) *engineplugin.BatchData {
	if batch == nil || (len(fields) == 0 && spatialInfo == nil) {
		return batch
	}
	copyBatch := *batch
	if len(fields) > 0 {
		// Target providers consume these frozen definitions and do not mutate them.
		copyBatch.Fields = fields
	}
	copyBatch.Spatial = spatialInfo
	return &copyBatch
}

type nativeTableSessionBatchWriter struct {
	effectsPossible *bool
	session         engineplugin.TableWriteSession
	fields          []datatype.FieldInfo
	spatialInfo     *datatype.SpatialInfo
	closed          bool
}

func (w *nativeTableSessionBatchWriter) WriteBatch(ctx context.Context, batch *engineplugin.BatchData) error {
	if batch == nil || len(batch.Rows) == 0 {
		return nil
	}
	batch = batchWithTargetFields(batch, w.fields, w.spatialInfo)
	if w.effectsPossible != nil {
		*w.effectsPossible = true
	}
	if err := w.session.WriteBatch(ctx, batch); err != nil {
		_ = w.session.Abort(ctx)
		w.closed = true
		return fmt.Errorf("write native table session batch at offset %d: %w", batch.Offset, err)
	}
	return nil
}

func (w *nativeTableSessionBatchWriter) Close(ctx context.Context) error {
	if w.closed {
		return nil
	}
	if err := w.session.Close(ctx); err != nil {
		abortErr := w.session.Abort(ctx)
		w.closed = true
		if abortErr != nil {
			return fmt.Errorf("close native table write session: %w; abort after close failure: %v", err, abortErr)
		}
		return fmt.Errorf("close native table write session: %w", err)
	}
	w.closed = true
	return nil
}

func (w *nativeTableSessionBatchWriter) Abort(ctx context.Context) error {
	if w.closed {
		return nil
	}
	w.closed = true
	return w.session.Abort(ctx)
}

func (w *nativeTableSessionBatchWriter) CommitMarker() *resume.Marker {
	if markerProvider, ok := w.session.(engineplugin.CommitMarkerProvider); ok {
		return markerProvider.CommitMarker()
	}
	return nil
}

func (w *nativeTableSessionBatchWriter) CommittedTableDigest() string {
	if evidence, ok := w.session.(engineplugin.CreatedTableCommitEvidenceProvider); ok {
		return evidence.CommittedTableDigest()
	}
	return ""
}
func (w *nativeTableSessionBatchWriter) CreatedTableCommitted() bool {
	if evidence, ok := w.session.(engineplugin.CreatedTableCommitEvidenceProvider); ok {
		return evidence.CreatedTableCommitted()
	}
	return false
}

func (w *nativeTableSessionBatchWriter) TargetRefs() []format.RelatedRef {
	return nil
}

type encodedContentTableTarget struct {
	writer              engineplugin.ContentWritableProvider
	deleter             *engineTargetResourceDeleter
	tableWriterProvider format.TableWriterProvider
	multiProvider       format.MultiTableWriterProvider
	scopeWriterProvider format.ScopeTableWriterProvider
	fileGDBArchive      bool
	connInfo            engineplugin.ConnectionInfo
	path                engineplugin.EngineCatalogPath
	refBasePath         string
	refPathMapper       contentadapter.RefCatalogPathMapper
	writeOptions        engineplugin.WriteOptions
	formatOptions       *format.WriteOptions
	resumeMarker        *resume.Marker
	crsRequirements     format.CRSDefinitionWriteRequirementProvider
	crsConverter        CRSDefinitionConverter
}

func (t *encodedContentTableTarget) Open(ctx context.Context, tableInfo *datatype.TableInfo, spatialInfo *datatype.SpatialInfo) (TableBatchWriter, error) {
	preparedSpatial, err := prepareCRSDefinitionsForWrite(ctx, spatialInfo, t.crsRequirements, t.crsConverter)
	if err != nil {
		return nil, err
	}
	formatOptions := writeOptionsWithResumeMarker(writeOptionsWithSpatialInfo(t.formatOptions, tableInfo, preparedSpatial), t.resumeMarker)
	if t.deleter != nil {
		if err := t.deleteExistingTarget(ctx); err != nil {
			return nil, err
		}
	}
	if t.scopeWriterProvider != nil {
		scope := contentRefFromCatalogPath(t.path)
		scope.Role = contentio.RoleScope
		var writer contentio.Writer
		if t.writer != nil {
			writer = contentadapter.NewMappedWriter(t.writer, t.connInfo, contentadapter.ScopePathMapper(t.path), t.writeOptions)
		}
		tableWriter, err := t.scopeWriterProvider.OpenTableScopeWriter(ctx, writer, scope, tableInfo, formatOptions)
		if err != nil {
			return nil, fmt.Errorf("open encoded scope table writer: %w", err)
		}
		if t.fileGDBArchive {
			scope.Role = contentio.RoleMain
		}
		return &scopeTableBatchWriter{tableWriter: tableWriter, targetRef: format.NewRelatedRef(scope, true, true)}, nil
	}
	if tableInfoEmpty(tableInfo) && t.multiProvider == nil {
		output, err := t.contentWriter().Create(ctx, contentRefFromCatalogPath(t.path))
		if err != nil {
			return nil, fmt.Errorf("create empty encoded target content: %w", err)
		}
		return &emptyContentBatchWriter{output: output}, nil
	}
	if t.multiProvider != nil {
		writer, refs := t.refWriter(t.multiProvider.RelatedRefSpecs())
		tableWriter, err := t.multiProvider.OpenMultiTableWriter(ctx, writer, refs, tableInfo, formatOptions)
		if err != nil {
			return nil, fmt.Errorf("open encoded multi table writer: %w", err)
		}
		return &multiTableBatchWriter{tableWriter: tableWriter, refWriter: writer}, nil
	}

	targetRef := format.NewRelatedRef(contentRefFromCatalogPath(t.path), true, true)
	output, err := t.contentWriter().Create(ctx, targetRef.Ref)
	if err != nil {
		return nil, fmt.Errorf("create encoded target content: %w", err)
	}
	tableWriter, err := t.tableWriterProvider.OpenTableWriter(ctx, output, tableInfo, formatOptions)
	if err != nil {
		_ = output.Close()
		return nil, fmt.Errorf("open encoded target table writer: %w", err)
	}
	return &contentTableBatchWriter{output: output, tableWriter: tableWriter, targetRef: targetRef}, nil
}

// A source cursor carries the current declared PostGIS shape. The saved
// catalog contributes the source CRS definition, including non-EPSG WKT.
func verifiedFileGDBSourceSpatial(catalog, observed *datatype.SpatialInfo) (*datatype.SpatialInfo, error) {
	if catalog == nil || observed == nil || len(catalog.GeometryColumns) != 1 || len(observed.GeometryColumns) != 1 {
		return nil, fmt.Errorf("FileGDB export requires one source geometry column")
	}
	expected, actual := catalog.PrimaryGeometry(), observed.PrimaryGeometry()
	if expected == nil || actual == nil || expected.Name != actual.Name ||
		!strings.EqualFold(expected.GeometryType, actual.GeometryType) ||
		catalog.PrimarySRIDValue() <= 0 || catalog.PrimarySRIDValue() != observed.PrimarySRIDValue() {
		return nil, fmt.Errorf("FileGDB source geometry or CRS changed; refresh source metadata")
	}
	if dimension := catalog.PrimaryDimensionValue(); (dimension != 0 && dimension != 2) || observed.PrimaryDimensionValue() != 2 {
		return nil, fmt.Errorf("FileGDB export requires a declared XY source geometry")
	}
	result := catalog.Clone()
	result.PrimaryGeometry().Dimension = actual.Dimension
	return result, nil
}

func prepareCRSDefinitionsForWrite(
	ctx context.Context,
	spatialInfo *datatype.SpatialInfo,
	requirementProvider format.CRSDefinitionWriteRequirementProvider,
	converter CRSDefinitionConverter,
) (*datatype.SpatialInfo, error) {
	if requirementProvider == nil {
		return spatialInfo, nil
	}
	requirements, err := requirementProvider.CRSDefinitionWriteRequirements(spatialInfo)
	if err != nil {
		return nil, fmt.Errorf("resolve target CRS definition requirements: %w", err)
	}
	if len(requirements) == 0 {
		return spatialInfo, nil
	}
	if converter == nil {
		return nil, fmt.Errorf("target CRS definition conversion requires a converter")
	}
	next := spatialInfo.Clone()
	if next == nil {
		return nil, fmt.Errorf("target CRS definition conversion requires spatial info")
	}
	convertedRefs := map[string]bool{}
	for _, requirement := range requirements {
		crsRef := strings.TrimSpace(requirement.CRSRef)
		targetEncoding := strings.TrimSpace(requirement.DefinitionEncoding)
		if crsRef == "" || targetEncoding == "" {
			return nil, fmt.Errorf("target returned an invalid CRS definition requirement")
		}
		key := strings.ToUpper(crsRef) + "\x00" + strings.ToLower(targetEncoding)
		if convertedRefs[key] {
			continue
		}
		convertedRefs[key] = true

		var source *datatype.CRSDefinition
		if existing := next.CRSDefinitionByID(crsRef); existing != nil {
			copied := *existing
			source = &copied
		}
		converted, err := converter.ConvertCRSDefinition(ctx, crsRef, source, targetEncoding)
		if err != nil {
			return nil, fmt.Errorf("convert CRS definition %q to %q: %w", crsRef, targetEncoding, err)
		}
		if converted == nil || !strings.EqualFold(strings.TrimSpace(converted.ID), crsRef) {
			return nil, fmt.Errorf("converted CRS definition identity does not match %q", crsRef)
		}
		if !strings.EqualFold(strings.TrimSpace(converted.DefinitionEncoding), targetEncoding) {
			return nil, fmt.Errorf("converted CRS definition %q returned encoding %q, want %q", crsRef, converted.DefinitionEncoding, targetEncoding)
		}
		if strings.TrimSpace(converted.Definition) == "" {
			return nil, fmt.Errorf("converted CRS definition %q is empty", crsRef)
		}
		replaceCRSDefinition(next, *converted)
	}
	return next, nil
}

func replaceCRSDefinition(spatialInfo *datatype.SpatialInfo, definition datatype.CRSDefinition) {
	for i := range spatialInfo.CRSDefinitions {
		if strings.EqualFold(strings.TrimSpace(spatialInfo.CRSDefinitions[i].ID), strings.TrimSpace(definition.ID)) {
			spatialInfo.CRSDefinitions[i] = definition
			return
		}
	}
	spatialInfo.CRSDefinitions = append(spatialInfo.CRSDefinitions, definition)
}

type scopeTableBatchWriter struct {
	tableWriter format.TableWriter
	targetRef   format.RelatedRef
	closed      bool
}

func (w *scopeTableBatchWriter) WriteBatch(ctx context.Context, batch *engineplugin.BatchData) error {
	if batch == nil || len(batch.Rows) == 0 {
		return nil
	}
	if err := w.tableWriter.WriteRows(ctx, batch.Rows); err != nil {
		return fmt.Errorf("write encoded scope target rows at offset %d: %w", batch.Offset, err)
	}
	return nil
}

func (w *scopeTableBatchWriter) Close(ctx context.Context) error {
	if w.closed {
		return nil
	}
	if err := w.tableWriter.Close(ctx); err != nil {
		return fmt.Errorf("close encoded scope table writer: %w", err)
	}
	w.closed = true
	return nil
}

func (w *scopeTableBatchWriter) Abort(ctx context.Context) error {
	if w.closed {
		return nil
	}
	w.closed = true
	if writer, ok := w.tableWriter.(format.AbortableTableWriter); ok {
		return writer.Abort(ctx)
	}
	return w.tableWriter.Close(ctx)
}

func (w *scopeTableBatchWriter) CommitMarker() *resume.Marker {
	if provider, ok := w.tableWriter.(format.CommitMarkerProvider); ok {
		return provider.CommitMarker()
	}
	return nil
}

func (w *scopeTableBatchWriter) TargetRefs() []format.RelatedRef {
	return []format.RelatedRef{w.targetRef}
}

func writeOptionsWithResumeMarker(options *format.WriteOptions, marker *resume.Marker) *format.WriteOptions {
	if marker == nil {
		return options
	}
	if options == nil {
		options = format.DefaultWriteOptions()
	}
	copied := *options
	copied.ResumeMarker = marker.Clone()
	return &copied
}

func (t *encodedContentTableTarget) deleteExistingTarget(ctx context.Context) error {
	if t.multiProvider == nil {
		if err := t.deleter.DeleteTarget(ctx); err != nil {
			return fmt.Errorf("delete encoded target before write: %w", err)
		}
		return nil
	}
	refBasePath := t.relatedRefBasePath()
	multiDeleter := &multiTargetResourceDeleter{
		provider: t.deleter.provider,
		connInfo: t.deleter.connInfo,
		basePath: t.path,
		mapRef:   t.refPathMapper,
		refs:     format.SameBasenameRelatedRefs(refBasePath, t.multiProvider.RelatedRefSpecs()),
	}
	if err := multiDeleter.DeleteTarget(ctx); err != nil {
		return fmt.Errorf("delete encoded multi target before write: %w", err)
	}
	return nil
}

func (t *encodedContentTableTarget) contentWriter() contentio.Writer {
	return contentadapter.NewMappedWriter(t.writer, t.connInfo, contentadapter.FixedPathMapper(t.path), t.writeOptions)
}

func (t *encodedContentTableTarget) refWriter(specs []format.RelatedRefSpec) (*trackingContentWriter, []format.RelatedRef) {
	refBasePath := t.relatedRefBasePath()
	refs := format.SameBasenameRelatedRefs(refBasePath, specs)
	reportedRefs := refs
	if reportedBasePath := strings.Trim(t.path.StringPath(), "/"); reportedBasePath != "" && reportedBasePath != refBasePath {
		reportedRefs = format.SameBasenameRelatedRefs(reportedBasePath, specs)
	}
	delegate := contentadapter.NewWriter(t.writer, t.connInfo, t.path, t.writeOptions)
	if t.refPathMapper != nil {
		delegate = contentadapter.NewMappedWriter(t.writer, t.connInfo, t.refPathMapper, t.writeOptions)
	}
	writer := &trackingContentWriter{
		delegate:    delegate,
		plannedRefs: reportedRefsByCreatedPath(refs, reportedRefs),
	}
	return writer, refs
}

func (t *encodedContentTableTarget) relatedRefBasePath() string {
	if t != nil && strings.TrimSpace(t.refBasePath) != "" {
		return strings.Trim(t.refBasePath, "/")
	}
	if t == nil {
		return ""
	}
	return t.path.StringPath()
}

type trackingContentWriter struct {
	delegate    contentio.Writer
	plannedRefs map[string]format.RelatedRef
	refs        []format.RelatedRef
}

func (w *trackingContentWriter) Create(ctx context.Context, ref contentio.Ref) (io.WriteCloser, error) {
	if w == nil || w.delegate == nil {
		return nil, fmt.Errorf("tracking content writer requires delegate")
	}
	created, err := w.delegate.Create(ctx, ref)
	if err != nil {
		return nil, err
	}
	relatedRef := format.NewRelatedRef(ref, false, false)
	if planned, ok := w.plannedRefs[normalizedRelatedRefPath(ref.Path)]; ok {
		relatedRef = planned
	}
	w.refs = append(w.refs, relatedRef)
	return created, nil
}

func (w *trackingContentWriter) TargetRefs() []format.RelatedRef {
	if w == nil || len(w.refs) == 0 {
		return nil
	}
	return append([]format.RelatedRef(nil), w.refs...)
}

func reportedRefsByCreatedPath(createdRefs, reportedRefs []format.RelatedRef) map[string]format.RelatedRef {
	result := make(map[string]format.RelatedRef, len(createdRefs))
	reportedByRoleAndExt := make(map[string]format.RelatedRef, len(reportedRefs))
	for _, ref := range reportedRefs {
		reportedByRoleAndExt[relatedRefRoleExtKey(ref)] = ref
	}
	for _, created := range createdRefs {
		path := normalizedRelatedRefPath(created.Ref.Path)
		if path == "" {
			continue
		}
		reported, ok := reportedByRoleAndExt[relatedRefRoleExtKey(created)]
		if !ok {
			reported = created
		}
		result[path] = reported
	}
	return result
}

func relatedRefRoleExtKey(ref format.RelatedRef) string {
	return strings.TrimSpace(ref.Ref.Role) + "\x00" + strings.ToLower(strings.TrimSpace(filepath.Ext(ref.Ref.Path)))
}

func normalizedRelatedRefPath(path string) string {
	return strings.Trim(path, "/ ")
}

type emptyContentBatchWriter struct {
	output io.Closer
	closed bool
}

func (w *emptyContentBatchWriter) WriteBatch(ctx context.Context, batch *engineplugin.BatchData) error {
	if batch == nil || len(batch.Rows) == 0 {
		return nil
	}
	return fmt.Errorf("empty encoded target cannot accept non-empty batch")
}

func (w *emptyContentBatchWriter) Close(context.Context) error {
	if w.closed {
		return nil
	}
	w.closed = true
	return w.output.Close()
}

func (w *emptyContentBatchWriter) Abort(context.Context) error {
	if w.closed {
		return nil
	}
	w.closed = true
	return w.output.Close()
}

func (w *emptyContentBatchWriter) CommitMarker() *resume.Marker {
	return nil
}

func (w *emptyContentBatchWriter) TargetRefs() []format.RelatedRef {
	return nil
}

type contentTableBatchWriter struct {
	output      io.Closer
	tableWriter format.TableWriter
	targetRef   format.RelatedRef
	closed      bool
}

func (w *contentTableBatchWriter) WriteBatch(ctx context.Context, batch *engineplugin.BatchData) error {
	if batch == nil || len(batch.Rows) == 0 {
		return nil
	}
	if err := w.tableWriter.WriteRows(ctx, batch.Rows); err != nil {
		return fmt.Errorf("write encoded target rows at offset %d: %w", batch.Offset, err)
	}
	return nil
}

func (w *contentTableBatchWriter) Close(ctx context.Context) error {
	if w.closed {
		return nil
	}
	w.closed = true
	if err := w.tableWriter.Close(ctx); err != nil {
		return fmt.Errorf("close encoded target table writer: %w", err)
	}
	if err := w.output.Close(); err != nil {
		return fmt.Errorf("close encoded target content: %w", err)
	}
	return nil
}

func (w *contentTableBatchWriter) Abort(context.Context) error {
	if w.closed {
		return nil
	}
	w.closed = true
	return w.output.Close()
}

func (w *contentTableBatchWriter) CommitMarker() *resume.Marker {
	if markerProvider, ok := w.tableWriter.(format.CommitMarkerProvider); ok {
		return markerProvider.CommitMarker()
	}
	return nil
}

func (w *contentTableBatchWriter) TargetRefs() []format.RelatedRef {
	if strings.TrimSpace(w.targetRef.Ref.Path) == "" {
		return nil
	}
	return []format.RelatedRef{w.targetRef}
}

type multiTableBatchWriter struct {
	tableWriter format.TableWriter
	refWriter   *trackingContentWriter
	closed      bool
}

func (w *multiTableBatchWriter) WriteBatch(ctx context.Context, batch *engineplugin.BatchData) error {
	if batch == nil || len(batch.Rows) == 0 {
		return nil
	}
	if err := w.tableWriter.WriteRows(ctx, batch.Rows); err != nil {
		return fmt.Errorf("write encoded multi target rows at offset %d: %w", batch.Offset, err)
	}
	return nil
}

func (w *multiTableBatchWriter) Close(ctx context.Context) error {
	if w.closed {
		return nil
	}
	w.closed = true
	return w.tableWriter.Close(ctx)
}

func (w *multiTableBatchWriter) Abort(ctx context.Context) error {
	if w.closed {
		return nil
	}
	w.closed = true
	if w.tableWriter != nil {
		return w.tableWriter.Close(ctx)
	}
	return nil
}

func (w *multiTableBatchWriter) CommitMarker() *resume.Marker {
	if markerProvider, ok := w.tableWriter.(format.CommitMarkerProvider); ok {
		return markerProvider.CommitMarker()
	}
	return nil
}

func (w *multiTableBatchWriter) TargetRefs() []format.RelatedRef {
	if w.refWriter == nil {
		return nil
	}
	return w.refWriter.TargetRefs()
}
