package plugin

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/addp/common/datatype"
	commoninference "github.com/addp/common/inference"
	"github.com/addp/common/resume"
)

// EngineCatalogModelProvider declares an engine's catalog shape and terminology.
type EngineCatalogModelProvider interface {
	EnginePlugin
	EngineCatalogModel() EngineCatalogModelSpec
}

// EngineCatalogProvider lists real catalog entries from an engine.
//
// ListChildren requires an explicit structural root path or a business branch
// path below that root. It must not treat an empty EngineCatalogPath as "root"; callers
// that need the structural root entry should use EngineCatalogRootEntry instead.
type EngineCatalogProvider interface {
	EnginePlugin
	ListChildren(ctx context.Context, connInfo ConnectionInfo, parent EngineCatalogPath, opts ListOptions) ([]EngineCatalogEntry, error)
	ResolvePath(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath) (*EngineCatalogEntry, error)
}

// EngineCatalogFactsProvider describes engine-native facts for catalog leaves.
//
// DescribeEngineCatalogFacts requires a business leaf path below the explicit
// structural root. Root paths and empty paths are not facts targets.
type EngineCatalogFactsProvider interface {
	EnginePlugin
	DescribeEngineCatalogFacts(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts EngineCatalogFactsOptions) (*EngineCatalogFacts, error)
}

// DynamicSchemaSamplingProvider samples schema-flexible catalog leaves to infer dynamic field info.
type DynamicSchemaSamplingProvider interface {
	EnginePlugin
	SampleDynamicSchema(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts EngineCatalogFactsOptions) (*EngineCatalogFacts, error)
}

// GraphSampleProvider samples graph nodes and relationships for lightweight previews.
type GraphSampleProvider interface {
	EnginePlugin
	SampleGraph(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts GraphSampleOptions) (*GraphData, error)
}

// StoreProvider is a marker for catalog-path content access capabilities.
type StoreProvider interface {
	EnginePlugin
	StoreSemantics() StoreSemantics
}

type ContentReadableProvider interface {
	StoreProvider
	OpenContent(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts ReadOptions) (io.ReadCloser, error)
}

// ContentRevisionProvider lists immutable revisions for an exact content leaf.
// The provider owns the revision spelling. Callers must use the returned
// revision identifier when constructing a pinned catalog path for a later read.
type ContentRevisionProvider interface {
	StoreProvider
	ListContentRevisions(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts ContentRevisionListOptions) ([]ContentRevision, error)
}

type ContentRevisionListOptions struct {
	Limit  int
	Offset int
	Ref    string
}

type ContentRevision struct {
	Revision       string    `json:"revision"`
	ParentRevision []string  `json:"parent_revision,omitempty"`
	AuthorName     string    `json:"author_name,omitempty"`
	AuthorEmail    string    `json:"author_email,omitempty"`
	CommitterName  string    `json:"committer_name,omitempty"`
	CommitterEmail string    `json:"committer_email,omitempty"`
	Message        string    `json:"message,omitempty"`
	CommittedAt    time.Time `json:"committed_at,omitempty"`
	Path           string    `json:"path,omitempty"`
	ChangeType     string    `json:"change_type,omitempty"`
}

type ContentWritableProvider interface {
	StoreProvider
	CreateContent(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts WriteOptions) (io.WriteCloser, error)
}

type ResourceDeleteProvider interface {
	StoreProvider
	DeleteResource(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath) error
}

type RangeReadableProvider interface {
	StoreProvider
	OpenRange(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts ReadOptions) (io.ReadCloser, error)
}

type RangeWritableProvider interface {
	StoreProvider
	WriteRange(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, offset int64, r io.Reader, opts WriteOptions) (int64, error)
}

type BatchReadableProvider interface {
	StoreProvider
	ReadBatch(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts BatchReadOptions) (*BatchData, error)
}

type TableReadSessionProvider interface {
	StoreProvider
	OpenTableReadSession(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts TableReadSessionOptions) (TableReadSession, error)
}

type TableReadSession interface {
	ReadBatch(ctx context.Context, limit int) (*BatchData, error)
	Close(ctx context.Context) error
}

// RecordReadSessionProvider opens a native cursor for schema-flexible records.
// It is intentionally separate from TableReadSessionProvider: a collection is
// not a table and records may introduce different fields over the cursor lifetime.
type RecordReadSessionProvider interface {
	StoreProvider
	OpenRecordReadSession(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts RecordReadSessionOptions) (RecordReadSession, error)
}

type RecordReadSessionOptions struct {
	Hints map[string]interface{}
}

type RecordReadSession interface {
	ReadBatch(ctx context.Context, limit int) (*RecordBatchData, error)
	Close(ctx context.Context) error
}

type RecordBatchData struct {
	Records []map[string]interface{} `json:"records"`
	Offset  int64                    `json:"offset,omitempty"`
}

// EncodedRecordReadSessionProvider opens a type-preserving encoded stream for
// schema-flexible records. It is separate from ContentReadableProvider because
// a collection has no pre-existing single content byte stream.
type EncodedRecordReadSessionProvider interface {
	StoreProvider
	OpenEncodedRecordReadSession(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts EncodedRecordReadSessionOptions) (EncodedRecordReadSession, error)
}

type EncodedRecordReadSessionOptions struct {
	Format       string
	Hints        map[string]interface{}
	BeforeEncode EncodedRecordTransform
}

type EncodedRecordTransform func(document map[string]interface{}) error

type EncodedRecordReadSession interface {
	ReadBatch(ctx context.Context, limit int) (*EncodedRecordBatchData, error)
	Close(ctx context.Context) error
}

type EncodedRecordBatchData struct {
	Content []byte `json:"-"`
	Records int64  `json:"records"`
	Offset  int64  `json:"offset,omitempty"`
}

// WatermarkCursor is a provider-owned composite position. Values are encoded as
// canonical strings and interpreted using the source column types.
type WatermarkCursor struct {
	Values []string `json:"values"`
}

type BoundedWatermarkReadOptions struct {
	WatermarkField string
	TieBreakers    []string
	Start          *WatermarkCursor
}

// BoundedWatermarkReadProvider opens a finite, consistently bounded table read.
type BoundedWatermarkReadProvider interface {
	StoreProvider
	OpenBoundedWatermarkRead(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts BoundedWatermarkReadOptions) (BoundedWatermarkReadSession, error)
}

type BoundedWatermarkReadSession interface {
	UpperBound() *WatermarkCursor
	TableInfo() (*datatype.TableInfo, *datatype.SpatialInfo)
	PositionForRow(row map[string]interface{}) (*WatermarkCursor, error)
	ReadBatch(ctx context.Context, limit int) (*BatchData, error)
	Close(ctx context.Context) error
}

// ResumeMarkerProvider is an optional capability implemented by read sessions
// that can expose a stable read marker after successful reads.
type ResumeMarkerProvider interface {
	ResumeMarker() *resume.Marker
}

type BatchWritableProvider interface {
	StoreProvider
	WriteBatch(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, batch *BatchData, opts BatchWriteOptions) error
}

type TableWriteSessionProvider interface {
	StoreProvider
	OpenTableWriteSession(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts TableWriteSessionOptions) (TableWriteSession, error)
}

type TableWriteSession interface {
	WriteBatch(ctx context.Context, batch *BatchData) error
	Close(ctx context.Context) error
	Abort(ctx context.Context) error
}

// CommitMarkerProvider is an optional capability implemented by write sessions
// that can expose a stable commit marker after successful commits.
type CommitMarkerProvider interface {
	CommitMarker() *resume.Marker
}

// CreatedTableCommitEvidenceProvider exposes an execution fact only after a
// successful write commit to the very table created by the supplied preparation,
// under the documented namespace-maintenance operating precondition.
// False means unproven, not a failed transfer. This evidence cannot grant access by itself.
type CreatedTableCommitEvidenceProvider interface {
	CreatedTableCommitted() bool
	// Empty unless this session proved the new physical table through commit.
	CommittedTableDigest() string
}

type TableWritePreparer interface {
	StoreProvider
	PrepareTableWrite(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts TableWriteOptions) error
}

// TableTargetPreparer owns observation and preparation of a single target.
// Callers must not delete the target separately before invoking it.
type TableTargetPreparer interface {
	StoreProvider
	PrepareTableTarget(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts TableTargetPrepareOptions) (TableTargetPreparation, error)
}

type TableTargetPrepareOptions struct {
	Definition       TableWriteOptions
	RecreateExisting bool
}

type TableTargetDisposition string

const (
	TableTargetCreated   TableTargetDisposition = "created"
	TableTargetRecreated TableTargetDisposition = "recreated"
	TableTargetReused    TableTargetDisposition = "reused"
)

// TableTargetPreparation describes preparation only, never commit or permission.
// The zero value is unavailable, not a newly created target.
type TableTargetPreparation struct {
	Disposition TableTargetDisposition
	// Opaque Provider-owned handoff, not a public DTO or durable resource ID.
	CreationWitness string `json:"-"`
}

type TableUpsertOptions struct {
	Fields      []datatype.FieldInfo
	SpatialInfo *datatype.SpatialInfo
	Keys        []string
}

// TableUpsertProvider prepares and applies idempotent key-based table changes.
type TableUpsertProvider interface {
	StoreProvider
	PrepareTableUpsert(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts TableUpsertOptions) error
	UpsertBatch(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, batch *BatchData, opts TableUpsertOptions) error
}

const (
	ChangeStreamPositionTypeKafkaOffset = "kafka_offset"
	ChangeStreamPositionVersionV1       = "v1"
	TableChangeOperationUpsert          = "upsert"
	TableChangeOperationDelete          = "delete"
	TableChangeOperationSkip            = "skip"
	ChangeStreamInitialEarliest         = "earliest"
	ChangeStreamInitialLatest           = "latest"
	// ChangeStreamInitialZero requires the original log from offset zero until
	// a checkpoint exists. Never reset an out-of-range cursor in this mode.
	ChangeStreamInitialZero = "zero"
)

// ChangeStreamPosition is a provider-owned partition position. Values use
// canonical strings so the provider can preserve exact native values.
type ChangeStreamPosition struct {
	Type      string            `json:"type"`
	Version   string            `json:"version"`
	Partition string            `json:"partition"`
	Values    map[string]string `json:"values"`
}

type ChangeRecordHeader struct {
	Key   string `json:"key"`
	Value []byte `json:"value"`
}

// ChangeRecord is an undecoded native record returned by a change stream.
type ChangeRecord struct {
	Topic     string               `json:"topic"`
	Partition string               `json:"partition"`
	Offset    int64                `json:"offset"`
	Timestamp time.Time            `json:"timestamp"`
	Headers   []ChangeRecordHeader `json:"headers,omitempty"`
	Key       []byte               `json:"key,omitempty"`
	Value     []byte               `json:"value"`
	Position  ChangeStreamPosition `json:"position"`
}

type ChangeRecordBatch struct {
	Records      []ChangeRecord                  `json:"records"`
	EndPositions map[string]ChangeStreamPosition `json:"end_positions"`
}

type ChangeStreamReadOptions struct {
	ConsumerGroup      string
	CommittedPositions map[string]ChangeStreamPosition
	InitialPosition    string
	PollTimeout        time.Duration
	MaxBytes           int
}

// ChangeStreamPositionRange describes the currently retained provider range
// for one partition. Earliest and Latest use the same position identity as
// records returned by OpenChangeStream; Latest is the next offset at the end
// of the partition, not the last record offset.
type ChangeStreamPositionRange struct {
	Partition string               `json:"partition"`
	Earliest  ChangeStreamPosition `json:"earliest"`
	Latest    ChangeStreamPosition `json:"latest"`
}

type ChangeStreamReaderProvider interface {
	StoreProvider
	OpenChangeStream(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts ChangeStreamReadOptions) (ChangeStreamReader, error)
}

type ChangeStreamReader interface {
	Poll(ctx context.Context, maxRecords int) (*ChangeRecordBatch, error)
	PositionRanges(ctx context.Context) ([]ChangeStreamPositionRange, error)
	Assignments() []string
	Pause(ctx context.Context, partitions []string) error
	Resume(ctx context.Context, partitions []string) error
	Close(ctx context.Context) error
}

type PartitionedTableChange struct {
	Operation string                 `json:"operation"`
	Position  ChangeStreamPosition   `json:"position"`
	Row       map[string]interface{} `json:"row"`
}

type PartitionedTableChangeBatch struct {
	Partition     string                   `json:"partition"`
	StartPosition ChangeStreamPosition     `json:"start_position"`
	EndPosition   ChangeStreamPosition     `json:"end_position"`
	Changes       []PartitionedTableChange `json:"changes"`
}

type PartitionedTableChangeApplyOptions struct {
	ApplyIdentity       string
	SourceIdentity      string
	Fields              []datatype.FieldInfo
	SpatialInfo         *datatype.SpatialInfo
	Keys                []string
	RequireTargetAbsent bool
	// CDC uses a target ledger provisioned by the database administrator.
	RequireExistingLedger bool
}

type PartitionedTableChangeApplyResult struct {
	AppliedRecords int                  `json:"applied_records"`
	SkippedRecords int                  `json:"skipped_records"`
	Position       ChangeStreamPosition `json:"position"`
}

// PartitionedTableChangeApplyProvider atomically applies mapped changes and a
// monotonic target-side partition position in the target engine.
type PartitionedTableChangeApplyProvider interface {
	StoreProvider
	PreparePartitionedTableChangeApply(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts PartitionedTableChangeApplyOptions) error
	ApplyPartitionedTableChanges(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, batch *PartitionedTableChangeBatch, opts PartitionedTableChangeApplyOptions) (*PartitionedTableChangeApplyResult, error)
}

// CDCTargetChecker checks the ledger and optionally requires the approved table name to be free.
type CDCTargetChecker interface {
	CheckCDCTarget(ctx context.Context, conn ConnectionInfo, namespace, table string, requireAbsent bool) error
}

type QueryRuntimeProvider interface {
	EnginePlugin
	QueryLanguages() []string
	GenerateSampleQuery(ctx context.Context, connInfo ConnectionInfo, opts SampleQueryOptions) (query string, language string)
	PrepareQuery(ctx context.Context, connInfo ConnectionInfo, req QueryRequest) (PreparedQuery, error)
}

// QueryReadSessionProvider opens a cursor-backed, read-only query result
// session for production data movement from the same immutable PreparedQuery
// used by pre-execution gates. It must not impose an implicit preview limit or
// materialize the complete result in memory.
type QueryReadSessionProvider interface {
	QueryRuntimeProvider
	OpenQueryReadSession(ctx context.Context, prepared PreparedQuery) (QueryReadSession, error)
}

type QueryReadSession interface {
	ReadBatch(ctx context.Context, limit int) (*BatchData, error)
	Close(ctx context.Context) error
}

type FederatedQueryRuntimeProvider interface {
	EnginePlugin
	QueryLanguages() []string
	AnalyzeFederatedQuery(ctx context.Context, req FederatedQueryRequest) (*QueryAnalysis, error)
	ResolveSourceEngineIDs(query string, candidates []FederatedQuerySource) []uint
	ResolveObjectTableReferences(query string, candidates []FederatedQuerySource) []FederatedQueryObjectTableReference
	ExecuteFederatedQuery(ctx context.Context, runtimeConn ConnectionInfo, req FederatedQueryRequest) (*QueryResult, error)
}

// NativeFederatedQueryProvider defines the coordinator endpoint for federation
// handled by a consumer's native protocol adapter.
type NativeFederatedQueryProvider interface {
	EnginePlugin
	NativeFederationEndpoint(ConnectionInfo) (string, error)
}

type FederatedQuerySource struct {
	ID             uint
	Name           string
	EngineType     string
	LifecycleState string
}

type FederatedQueryObjectTableReference struct {
	SourceName string
	TableName  string
}

type SQLDialectProvider interface {
	EnginePlugin
	SQLDialect() string
}

// TextPredicateDialect renders trusted compiler expressions, never user SQL.
// Contains is a case-sensitive literal substring predicate with SQL NULL semantics.
type TextPredicateDialect interface {
	Contains(valueSQL, substringSQL string) string
}

// TextPredicateSQLProvider is optional. A nil dialect means unsupported.
type TextPredicateSQLProvider interface {
	EnginePlugin
	TextPredicateDialect() TextPredicateDialect
}

type SQLQueryRuntimeProvider interface {
	QueryRuntimeProvider
	SQLDialectProvider
	ExecuteSQL(ctx context.Context, connInfo ConnectionInfo, sql string, opts QueryOptions) (*QueryResult, error)
}

type ControlledReadOnlySQLBoundary string

const (
	ControlledReadOnlySQLBoundaryDatabaseTransaction ControlledReadOnlySQLBoundary = "database_transaction"
	ControlledReadOnlySQLBoundaryValidatedStatement  ControlledReadOnlySQLBoundary = "validated_statement"
)

func (boundary ControlledReadOnlySQLBoundary) Valid() bool {
	switch boundary {
	case ControlledReadOnlySQLBoundaryDatabaseTransaction, ControlledReadOnlySQLBoundaryValidatedStatement:
		return true
	default:
		return false
	}
}

// ControlledReadOnlySQLProvider declares how the SQL runtime establishes its
// controlled read-only execution boundary. Callers consume this contract
// instead of maintaining engine_type allowlists.
type ControlledReadOnlySQLProvider interface {
	SQLQueryRuntimeProvider
	ControlledReadOnlySQLBoundary() ControlledReadOnlySQLBoundary
}

// ParameterizedSQLQueryRuntimeProvider explicitly declares that QueryOptions.Args
// are bound by the driver instead of interpolated into SQL text.
type ParameterizedSQLQueryRuntimeProvider interface {
	SQLQueryRuntimeProvider
	SupportsParameterizedQueries() bool
}

// GraphQueryProvider is a dedicated runtime for graph-shaped queries and results.
// It is intentionally separate from QueryRuntimeProvider so graph modules can
// consume graph-specific results without coupling ordinary table-oriented query flows.
type GraphQueryProvider interface {
	EnginePlugin
	ExecuteGraphQuery(ctx context.Context, connInfo ConnectionInfo, cypher string, opts QueryOptions) (*GraphQueryResult, error)
}

// PreparedGraphQueryProvider binds graph read facts and execution to one request.
type PreparedGraphQueryProvider interface {
	PrepareGraphQuery(context.Context, ConnectionInfo, QueryRequest) (PreparedGraphQuery, error)
}

type WorkflowRuntimeProvider interface {
	EnginePlugin
	RuntimeEndpoint(ctx context.Context, connInfo ConnectionInfo) (string, error)
	ListOperators(ctx context.Context, connInfo ConnectionInfo) ([]OperatorDescriptor, error)
	ExecuteWorkflow(ctx context.Context, connInfo ConnectionInfo, req WorkflowExecuteRequest) (*WorkflowExecuteResult, error)
	InvokeOperator(ctx context.Context, connInfo ConnectionInfo, operatorName string, req OperatorInvokeRequest) (*OperatorInvokeResult, error)
	GetExecutionStatus(ctx context.Context, connInfo ConnectionInfo, executionID string) (*WorkflowExecutionStatus, error)
}

type ScriptRuntimeProvider interface {
	EnginePlugin
	RuntimeEndpoint(ctx context.Context, connInfo ConnectionInfo) (string, error)
	OpenSession(ctx context.Context, connInfo ConnectionInfo, req ScriptSessionRequest) (*ScriptSession, error)
}

type InferenceRuntimeProvider interface {
	Segment(ctx context.Context, connInfo ConnectionInfo, req commoninference.SegmentRequest) (*commoninference.SegmentResponse, error)
	EnginePlugin
	ResolveProfile(ctx context.Context, connInfo ConnectionInfo, req commoninference.ResolveProfileRequest) (*commoninference.ResolveProfileResponse, error)
	Chat(ctx context.Context, connInfo ConnectionInfo, req commoninference.ChatRequest) (*commoninference.ChatResponse, error)
	Embed(ctx context.Context, connInfo ConnectionInfo, req commoninference.EmbeddingRequest) (*commoninference.EmbeddingResponse, error)
	Rerank(ctx context.Context, connInfo ConnectionInfo, req commoninference.RerankRequest) (*commoninference.RerankResponse, error)
}

type RuntimeHTTPError struct {
	StatusCode int
	Body       []byte
}

func (e *RuntimeHTTPError) Error() string {
	return fmt.Sprintf("runtime returned HTTP %d", e.StatusCode)
}

type EngineCatalogPath struct {
	Version  string                 `json:"version"`
	EngineID uint                   `json:"engine_id,omitempty"`
	Segments []EngineCatalogSegment `json:"segments"`
}

func (p EngineCatalogPath) StringPath() string {
	parts := make([]string, 0, len(p.Segments))
	for i, segment := range p.Segments {
		if i == 0 && IsEngineCatalogRootSegment(segment) {
			continue
		}
		if segment.Name != "" {
			part := strings.Trim(segment.Name, "/")
			if part != "" {
				parts = append(parts, part)
			}
		}
	}
	return strings.Join(parts, "/")
}

type EngineCatalogSegment struct {
	Term string `json:"term"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

const (
	EngineCatalogRoleBranch = "branch"
	EngineCatalogRoleLeaf   = "leaf"
)

type EngineCatalogEntry struct {
	Name      string                     `json:"name"`
	Path      EngineCatalogPath          `json:"path"`
	Term      string                     `json:"term"`
	Kind      string                     `json:"kind"`
	Role      string                     `json:"role"`
	Table     *datatype.TableInfo        `json:"table,omitempty"`
	Storage   *EngineCatalogStorageFacts `json:"storage,omitempty"`
	LeafCount *int                       `json:"leaf_count,omitempty"`
	UpdatedAt *time.Time                 `json:"updated_at,omitempty"`
}

type ListOptions struct {
	Recursive bool
	Limit     int
	Offset    int
}

type EngineCatalogFactsOptions struct {
	IncludeStatistics   bool
	IncludeIndexes      bool
	IncludeConstraints  bool
	IncludePartitioning bool
	IncludeSpatialFacts bool
	IncludeSamples      bool
	SampleSize          int
}

const (
	GraphSampleKindNodeShape         = "node_shape"
	GraphSampleKindRelationshipShape = "relationship_shape"
)

// GraphSampleFilter describes the graph shape selected for sampling.
type GraphSampleFilter struct {
	Kind             string
	Labels           []string
	RelationshipType string
	FromLabels       []string
	ToLabels         []string
}

func (f GraphSampleFilter) IsZero() bool {
	return strings.TrimSpace(f.Kind) == "" &&
		len(cleanGraphSampleFilterStrings(f.Labels)) == 0 &&
		strings.TrimSpace(f.RelationshipType) == "" &&
		len(cleanGraphSampleFilterStrings(f.FromLabels)) == 0 &&
		len(cleanGraphSampleFilterStrings(f.ToLabels)) == 0
}

func (f GraphSampleFilter) Clone() GraphSampleFilter {
	return GraphSampleFilter{
		Kind:             strings.TrimSpace(f.Kind),
		Labels:           cleanGraphSampleFilterStrings(f.Labels),
		RelationshipType: strings.TrimSpace(f.RelationshipType),
		FromLabels:       cleanGraphSampleFilterStrings(f.FromLabels),
		ToLabels:         cleanGraphSampleFilterStrings(f.ToLabels),
	}
}

type GraphSampleOptions struct {
	Limit  int
	Filter GraphSampleFilter
}

type EngineCatalogFacts struct {
	Keyspace     *KeyspaceFacts             `json:"keyspace,omitempty"`
	Path         EngineCatalogPath          `json:"path"`
	Kind         string                     `json:"kind"`
	Table        *datatype.TableInfo        `json:"table,omitempty"`
	Graph        *datatype.GraphInfo        `json:"graph,omitempty"`
	Topic        *TopicFacts                `json:"topic,omitempty"`
	Spatial      *datatype.SpatialInfo      `json:"spatial,omitempty"`
	Storage      *EngineCatalogStorageFacts `json:"storage,omitempty"`
	Indexes      []IndexFacts               `json:"indexes,omitempty"`
	Constraints  []ConstraintFacts          `json:"constraints,omitempty"`
	Partitioning *TablePartitioningFacts    `json:"partitioning,omitempty"`
	UpdatedAt    *time.Time                 `json:"updated_at,omitempty"`
}

type TopicFacts struct {
	PartitionCount    int                   `json:"partition_count"`
	ReplicationFactor int                   `json:"replication_factor"`
	Partitions        []TopicPartitionFacts `json:"partitions,omitempty"`
}

type TopicPartitionFacts struct {
	Partition      int32   `json:"partition"`
	Leader         int32   `json:"leader"`
	Replicas       []int32 `json:"replicas,omitempty"`
	ISR            []int32 `json:"isr,omitempty"`
	EarliestOffset int64   `json:"earliest_offset"`
	LatestOffset   int64   `json:"latest_offset"`
}

type EngineCatalogStorageFacts struct {
	Name        string `json:"name,omitempty"`
	Path        string `json:"path,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	ETag        string `json:"etag,omitempty"`
	Extension   string `json:"extension,omitempty"`
	SizeBytes   *int64 `json:"size_bytes,omitempty"`
}

func cleanGraphSampleFilterStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if text := strings.TrimSpace(value); text != "" {
			result = append(result, text)
		}
	}
	return result
}

type StoreSemantics struct {
	Semantics    []string `json:"semantics,omitempty"`
	NotSupported []string `json:"not_supported,omitempty"`
}

type ReadOptions struct {
	Offset int64
	Length int64
}

type WriteOptions struct {
	ContentType  string
	Overwrite    bool
	UserMetadata map[string]string
}

type BatchReadOptions struct {
	Limit  int
	Offset int64
	Query  string
	Args   []interface{}
	Hints  map[string]interface{}
}

type TableReadSessionOptions struct {
	// Page is a server-compiled bounded catalog read, supported only by guarded
	// sessions. Query and Args remain empty; page values use Page.Args.
	Page         *CatalogTablePageOptions
	Query        string
	Args         []interface{}
	Hints        map[string]interface{}
	ResumeMarker *resume.Marker
}

// SpatialFeatureReadProvider reads one geometry feature by an exact identity
// field without exposing engine-native spatial SQL to consumers.
type SpatialFeatureReadProvider interface {
	EnginePlugin
	ReadSpatialFeature(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts SpatialFeatureReadOptions) (*SpatialFeatureData, error)
}

type SpatialFeatureReadOptions struct {
	GeometryField string
	IdentityField string
	IdentityValue interface{}
}

type SpatialFeatureData struct {
	GeometryEWKB []byte                `json:"geometry_ewkb,omitempty"`
	CentroidEWKB []byte                `json:"centroid_ewkb,omitempty"`
	SRID         int                   `json:"srid,omitempty"`
	Spatial      *datatype.SpatialInfo `json:"spatial,omitempty"`
}

const (
	TableReadHintGeometryEncoding        = "geometry_encoding"
	TableReadHintGeometryField           = "geometry_field"
	TableReadHintGeometryTargetSRID      = "geometry_target_srid"
	TableReadHintGeometryTransformPolicy = "geometry_transform_policy"
)

type BatchWriteOptions struct {
	Method string
}

type TableWriteSessionOptions struct {
	Method            string
	Fields            []datatype.FieldInfo
	SpatialInfo       *datatype.SpatialInfo
	ResumeMarker      *resume.Marker
	Replace           bool
	TargetPreparation TableTargetPreparation
}

type TableWriteOptions struct {
	Fields      []datatype.FieldInfo
	SpatialInfo *datatype.SpatialInfo
}

type BatchData struct {
	Rows    []map[string]interface{} `json:"rows"`
	Fields  []datatype.FieldInfo     `json:"fields,omitempty"`
	Spatial *datatype.SpatialInfo    `json:"spatial,omitempty"`
	Hints   map[string]interface{}   `json:"hints,omitempty"`
	Offset  int64                    `json:"offset,omitempty"`
}

type SampleQueryOptions struct {
	Path EngineCatalogPath
}

type QueryRequest struct {
	// analytical is set only by the immutable compiled-query bridge.
	analytical *CompiledQuery
	EngineID   uint
	Language   string
	Query      string
	// TargetPath identifies the catalog resource used by this query. Runtime
	// providers must use it to select the concrete namespace when applicable.
	TargetPath *EngineCatalogPath
	Options    QueryOptions
}

type FederatedQueryRequest struct {
	TargetEngineID           uint                         `json:"target_engine_id,omitempty"`
	ExecutionID              string                       `json:"execution_id"`
	ExecutionAuthorizationID string                       `json:"execution_authorization_id"`
	SourceEngineIDs          []uint                       `json:"source_engine_ids"`
	ObjectTables             map[string]map[string]string `json:"object_tables,omitempty"`
	Query                    string                       `json:"query"`
	Language                 string                       `json:"language"`
	Options                  QueryOptions                 `json:"options"`
	CallerAccessToken        string                       `json:"-"`
}

type QueryOptions struct {
	// Provider-owned preflight; never accepted over the wire.
	outputPreflight func(context.Context, *sql.Tx) error
	// Set only inside the immutable compiled-query execution bridge.
	analytical *CompiledQuery
	EngineID   uint                   `json:"engine_id,omitempty"`
	EngineType string                 `json:"engine_type,omitempty"`
	Limit      int                    `json:"limit,omitempty"`
	Offset     int                    `json:"offset,omitempty"`
	Timeout    time.Duration          `json:"timeout,omitempty"`
	ReadOnly   bool                   `json:"read_only"`
	Args       []interface{}          `json:"args,omitempty"`
	Parameters map[string]interface{} `json:"parameters,omitempty"`
	Describe   bool                   `json:"describe,omitempty"`
	Spatial    bool                   `json:"spatial,omitempty"`
}

type OperatorDescriptor struct {
	ID                  string                 `json:"id,omitempty"`
	Name                string                 `json:"name"`
	DisplayName         string                 `json:"display_name,omitempty"`
	EngineType          string                 `json:"engine_type,omitempty"`
	Type                string                 `json:"type,omitempty"`
	Category            string                 `json:"category,omitempty"`
	CategoryPath        []string               `json:"category_path,omitempty"`
	Description         string                 `json:"description,omitempty"`
	BriefDescription    string                 `json:"brief_description,omitempty"`
	DetailedDescription map[string]interface{} `json:"detailed_description,omitempty"`
	Parameters          []ParameterDescriptor  `json:"parameters,omitempty"`
	Inputs              []interface{}          `json:"inputs,omitempty"`
	OutputPorts         []OutputPortDescriptor `json:"output_ports,omitempty"`
	ExecutionModes      []string               `json:"execution_modes,omitempty"`
	Effects             []string               `json:"effects,omitempty"`
	Attributes          map[string]interface{} `json:"attributes,omitempty"`
}

type ParameterDescriptor struct {
	Name        string                         `json:"name"`
	DisplayName string                         `json:"display_name,omitempty"`
	Type        string                         `json:"type"`
	ParamType   string                         `json:"param_type,omitempty"`
	Required    bool                           `json:"required"`
	Default     interface{}                    `json:"default,omitempty"`
	Description string                         `json:"description,omitempty"`
	Enum        []string                       `json:"enum,omitempty"`
	Min         *float64                       `json:"min,omitempty"`
	Max         *float64                       `json:"max,omitempty"`
	Pattern     string                         `json:"pattern,omitempty"`
	ItemType    string                         `json:"item_type,omitempty"`
	Properties  map[string]ParameterDescriptor `json:"properties,omitempty"`
	DependsOn   string                         `json:"depends_on,omitempty"`
	ShowWhen    map[string]interface{}         `json:"show_when,omitempty"`
	Notes       string                         `json:"notes,omitempty"`
	UIType      string                         `json:"ui_type,omitempty"`
	UIConfig    map[string]interface{}         `json:"ui_config,omitempty"`
}

type OutputPortDescriptor struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	IsDefault   bool   `json:"is_default"`
}

type WorkflowExecuteRequest struct {
	ServiceCredential WorkflowRuntimeCredential `json:"-"`
	// DisplayLanguage is the frozen execution language, sent only as Accept-Language.
	DisplayLanguage string                  `json:"-"`
	WorkflowDef     map[string]interface{}  `json:"workflow_def"`
	InputData       map[string]interface{}  `json:"input_data,omitempty"`
	EngineID        uint                    `json:"engine_id,omitempty"`
	Runtime         *WorkflowRuntimeContext `json:"runtime,omitempty"`
	Timeout         time.Duration           `json:"-"`
}

// SparkClusterDispatch contains only the Master endpoint resolved under the platform execution authorization.
type SparkClusterDispatch struct {
	ExecutionID string    `json:"execution_id"`
	ExpiresAt   time.Time `json:"expires_at"`
	Host        string    `json:"host"`
	Port        int       `json:"port"`
}

type WorkflowRuntimeContext struct {
	SemanticExecution      *commoninference.SemanticExecution `json:"semantic_execution,omitempty"`
	SparkCluster           *SparkClusterDispatch              `json:"spark_cluster,omitempty"`
	TenantID               uint                               `json:"tenant_id"`
	ExecutionAuthorization WorkflowExecutionAuthorization     `json:"execution_authorization"`
	PrivateFiles           *WorkflowPrivateFilesReference     `json:"private_files,omitempty"`
}

type WorkflowPrivateFilesReference struct {
	ExecutionID string `json:"execution_id"`
}

type WorkflowExecutionAuthorization struct {
	ID      int64    `json:"id"`
	Effects []string `json:"effects"`
}

type WorkflowExecuteResult struct {
	Status          string                 `json:"status"`
	ExecutionID     string                 `json:"execution_id,omitempty"`
	Result          map[string]interface{} `json:"result,omitempty"`
	Error           string                 `json:"error,omitempty"`
	ErrorCode       string                 `json:"error_code,omitempty"`
	Details         string                 `json:"details,omitempty"`
	ExecutionTimeMs *float64               `json:"execution_time_ms,omitempty"`
}

type OperatorInvokeRequest struct {
	TenantID      uint                   `json:"tenant_id,omitempty"`
	Params        map[string]interface{} `json:"params,omitempty"`
	EngineID      uint                   `json:"engine_id,omitempty"`
	BinaryPayload *BinaryPayload         `json:"binary_payload,omitempty"`
	Timeout       time.Duration          `json:"-"`
	// UseNumber preserves numeric tokens for callers that decode typed result fields.
	UseNumber bool `json:"-"`
}

type OperatorInvokeResult struct {
	Status          string                 `json:"status"`
	ExecutionID     string                 `json:"execution_id,omitempty"`
	Result          map[string]interface{} `json:"result,omitempty"`
	BinaryPayload   *BinaryPayload         `json:"binary_payload,omitempty"`
	Error           string                 `json:"error,omitempty"`
	ErrorCode       string                 `json:"error_code,omitempty"`
	Details         string                 `json:"details,omitempty"`
	ExecutionTimeMs *float64               `json:"execution_time_ms,omitempty"`
}

type BinaryPayload struct {
	ContentType string                 `json:"content_type,omitempty"`
	Encoding    string                 `json:"encoding,omitempty"`
	Name        string                 `json:"name,omitempty"`
	Data        []byte                 `json:"data,omitempty"`
	Metadata    map[string]interface{} `json:"metadata,omitempty"`
}

type WorkflowExecutionStatus struct {
	Logs            []WorkflowExecutionLog   `json:"logs,omitempty"`
	Status          string                   `json:"status"`
	ExecutionID     string                   `json:"execution_id,omitempty"`
	Result          interface{}              `json:"result,omitempty"`
	AllResults      map[string]interface{}   `json:"all_results,omitempty"`
	Message         string                   `json:"message,omitempty"`
	TaskOrder       []string                 `json:"task_order,omitempty"`
	Error           string                   `json:"error,omitempty"`
	Diagnostic      *WorkflowInputDiagnostic `json:"diagnostic,omitempty"`
	ErrorCode       string                   `json:"error_code,omitempty"`
	Details         string                   `json:"details,omitempty"`
	Progress        int                      `json:"progress,omitempty"`
	StartedAt       string                   `json:"started_at,omitempty"`
	ExecutionTimeMs *float64                 `json:"execution_time_ms,omitempty"`
	Raw             map[string]interface{}   `json:"raw,omitempty"`
}

type ScriptSessionRequest struct {
	Mode     string                 `json:"mode"`
	Language string                 `json:"language,omitempty"`
	Options  map[string]interface{} `json:"options,omitempty"`
}

type ScriptSession struct {
	ID       string                 `json:"id"`
	Endpoint string                 `json:"endpoint,omitempty"`
	Info     map[string]interface{} `json:"info,omitempty"`
}

// InteractiveScriptSessionRequest is the standard control-plane request for
// a short-lived, owner-proxied interactive script session.
type InteractiveScriptSessionRequest struct {
	SessionID                     string `json:"session_id"`
	TenantID                      uint   `json:"tenant_id"`
	UserID                        uint   `json:"user_id"`
	TaskID                        uint   `json:"task_id"`
	NotebookLocator               string `json:"notebook_locator"`
	Kernel                        string `json:"kernel"`
	BasePath                      string `json:"base_path"`
	TTLSeconds                    int    `json:"ttl_seconds"`
	OwnerAPIEndpoint              string `json:"owner_api_endpoint"`
	OwnerEngineCatalogAPIEndpoint string `json:"owner_catalog_api_endpoint"`
	OwnerTableScanAPIEndpoint     string `json:"owner_table_scan_api_endpoint"`
	OwnerRecordScanAPIEndpoint    string `json:"owner_record_scan_api_endpoint"`
	OwnerQueryAPIEndpoint         string `json:"owner_query_api_endpoint"`
	OwnerGraphSampleAPIEndpoint   string `json:"owner_graph_sample_api_endpoint"`
	OwnerGraphQueryAPIEndpoint    string `json:"owner_graph_query_api_endpoint"`
	OwnerContentReadAPIEndpoint   string `json:"owner_content_read_api_endpoint"`
	OwnerChangeStreamAPIEndpoint  string `json:"owner_change_stream_api_endpoint"`
	OwnerCapabilityToken          string `json:"owner_capability_token"`
}

// InteractiveScriptSession contains internal proxy facts. Callers must never
// expose Endpoint or RuntimeToken to a browser.
type InteractiveScriptSession struct {
	SessionID    string    `json:"session_id"`
	Endpoint     string    `json:"endpoint"`
	RuntimeToken string    `json:"runtime_token"`
	NotebookName string    `json:"notebook_name"`
	ExpiresAt    time.Time `json:"expires_at"`
}
