package models

import "github.com/addp/common/datatype"
import commonquery "github.com/addp/common/query"

const ConsumerDescriptorSchemaVersion = "addp.service_consumer/v1"

const (
	ConsumerServiceTypeQuery      = "query"
	ConsumerServiceTypeGraph      = "graph"
	ConsumerServiceTypeTile       = "tile"
	ConsumerServiceTypeRegistered = "registered"
)

const (
	ConsumerOutputKindTabular        = "tabular"
	ConsumerOutputKindSpatialTabular = "spatial_tabular"
	ConsumerOutputKindTile           = "tile"
)

// ConsumerAuthorizationState is the stable consumer-facing authorization
// state. The catalog only returns authorized resources in this phase. The
// other values document the states a Portal may receive when Asset/Service
// request projection is connected, without exposing management records.
type ConsumerAuthorizationState string

const (
	ConsumerAuthorizationAuthorized      ConsumerAuthorizationState = "authorized"
	ConsumerAuthorizationRequestRequired ConsumerAuthorizationState = "request_required"
	ConsumerAuthorizationRequestPending  ConsumerAuthorizationState = "request_pending"
	ConsumerAuthorizationExpired         ConsumerAuthorizationState = "expired"
	ConsumerAuthorizationRevoked         ConsumerAuthorizationState = "revoked"
	ConsumerAuthorizationUnavailable     ConsumerAuthorizationState = "unavailable"
)

type ConsumerServiceReference struct {
	ServiceType string `json:"service_type" enums:"query,graph,tile,registered"`
	ServiceID   uint   `json:"service_id"`
}

// ConsumerServiceSummary is the lightweight Service Consumer Catalog item.
type ConsumerServiceSummary struct {
	Ref                 ConsumerServiceReference `json:"ref"`
	Title               string                   `json:"title"`
	Description         string                   `json:"description"`
	AccessMode          string                   `json:"access_mode" enums:"public,private"`
	OutputKind          string                   `json:"output_kind" enums:"tabular,spatial_tabular,tile"`
	ContractFingerprint string                   `json:"contract_fingerprint"`
}

type ConsumerServiceListResponse struct {
	Data       []ConsumerServiceSummary `json:"data"`
	Total      int64                    `json:"total"`
	Page       int                      `json:"page"`
	PageSize   int                      `json:"page_size"`
	TotalPages int64                    `json:"total_pages"`
}

// ConsumerDescriptor is the public, read-only service consumption contract.
// It intentionally excludes management DTO fields and internal execution facts.
type ConsumerDescriptor struct {
	PublishedOrigin      string                                `json:"published_origin"`
	SchemaVersion        string                                `json:"schema_version"`
	Ref                  ConsumerServiceReference              `json:"ref"`
	Title                string                                `json:"title"`
	Description          string                                `json:"description"`
	Status               string                                `json:"status" enums:"active"`
	AccessMode           string                                `json:"access_mode" enums:"public,private"`
	ContractFingerprint  string                                `json:"contract_fingerprint"`
	ProtocolFingerprints map[string]string                     `json:"protocol_fingerprints,omitempty"`
	ProtocolCapabilities map[string]ConsumerProtocolCapability `json:"protocol_capabilities,omitempty"`
	Operations           []ConsumerOperation                   `json:"operations"`
	InputContract        StructuredQueryInputContract          `json:"input_contract"`
	OutputContract       TabularOutputContract                 `json:"output_contract"`
	Tile                 *TileConsumerContract                 `json:"tile,omitempty"`
}

// ConsumerProtocolCapability describes one independently callable protocol.
type ConsumerProtocolCapability struct {
	Version     string `json:"version"`
	Path        string `json:"path"`
	Fingerprint string `json:"fingerprint"`
}

type ConsumerOperation struct {
	Key        string `json:"key" enums:"query"`
	Method     string `json:"method" enums:"POST"`
	Path       string `json:"path"`
	InputKind  string `json:"input_kind" enums:"structured_query"`
	OutputKind string `json:"output_kind" enums:"tabular,spatial_tabular"`
}

// TileConsumerContract is the public, read-only map contract. It contains
// protocol templates relative to the Service origin and excludes tile storage
// paths, source configuration, engine IDs and credentials.
type TileConsumerContract struct {
	Authorization ConsumerAuthorizationState `json:"authorization" enums:"authorized,request_required,request_pending,expired,revoked,unavailable"`
	CRS           TileConsumerCRS            `json:"crs"`
	Extent        []float64                  `json:"extent,omitempty" minItems:"4" maxItems:"4"`
	RenderModes   []string                   `json:"render_modes" enums:"2d"`
	Protocols     []TileConsumerProtocol     `json:"protocols"`
	Layers        []TileConsumerLayer        `json:"layers"`
}

type TileConsumerCRS struct {
	SRID   int    `json:"srid"`
	CRSRef string `json:"crs_ref"`
}

type TileConsumerProtocol struct {
	Name          string `json:"name" enums:"xyz,ogc_tiles"`
	RenderMode    string `json:"render_mode" enums:"2d"`
	Format        string `json:"format"`
	PathTemplate  string `json:"path_template"`
	TileMatrixSet string `json:"tile_matrix_set,omitempty"`
}

type TileConsumerLayer struct {
	Identifier  string `json:"identifier"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

type StructuredQueryInputContract struct {
	Kind             string                   `json:"kind" enums:"structured_query"`
	NamedParameters  []ConsumerNamedParameter `json:"named_parameters"`
	Fields           []ConsumerQueryField     `json:"fields"`
	DefaultSelection []string                 `json:"default_selection"`
	Filter           ConsumerFilterContract   `json:"filter"`
	Order            ConsumerOrderContract    `json:"order"`
	Page             ConsumerPageContract     `json:"page"`
	Formats          []string                 `json:"formats"`
	Intent           ConsumerQueryIntent      `json:"intent"`
}

type ConsumerNamedParameter struct {
	Presentation *commonquery.ParameterPresentation `json:"presentation,omitempty"`
	Options      []commonquery.ParameterOption      `json:"options,omitempty"`
	Name         string                             `json:"name"`
	Type         datatype.FieldType                 `json:"type"`
	Required     bool                               `json:"required"`
	Description  string                             `json:"description,omitempty"`
	Default      interface{}                        `json:"default,omitempty" swaggertype:"object"`
}

type ConsumerQueryField struct {
	Name        string             `json:"name"`
	Type        datatype.FieldType `json:"type"`
	ElementType datatype.FieldType `json:"element_type,omitempty"`
	Nullable    bool               `json:"nullable"`
	Selectable  bool               `json:"selectable"`
	Filterable  bool               `json:"filterable"`
	Operators   []string           `json:"operators"`
	Sortable    bool               `json:"sortable"`
}

type ConsumerFilterContract struct {
	Combinators []string `json:"combinators"`
	MaxDepth    int      `json:"max_depth"`
	MaxNodes    int      `json:"max_nodes"`
	MaxInValues int      `json:"max_in_values"`
}

type ConsumerOrderContract struct {
	Directions []string `json:"directions"`
	StableKey  []string `json:"stable_key"`
}

type ConsumerPageContract struct {
	Kind         string `json:"kind" enums:"cursor"`
	DefaultLimit int    `json:"default_limit"`
	MaxLimit     int    `json:"max_limit"`
}

// ConsumerQueryIntent declares the optional header used to distinguish an
// interactive query from a single bounded export over the same operation.
type ConsumerQueryIntent struct {
	Header        string   `json:"header"`
	AllowedValues []string `json:"allowed_values"`
	DefaultValue  string   `json:"default_value"`
}

type TabularOutputContract struct {
	Kind    string                   `json:"kind" enums:"tabular,spatial_tabular"`
	Fields  []ConsumerOutputField    `json:"fields"`
	Spatial *ConsumerSpatialContract `json:"spatial,omitempty"`
}

type ConsumerOutputField struct {
	Name        string             `json:"name"`
	Type        datatype.FieldType `json:"type"`
	ElementType datatype.FieldType `json:"element_type,omitempty"`
	Nullable    bool               `json:"nullable"`
	Comment     string             `json:"comment,omitempty"`
}

type ConsumerSpatialContract struct {
	PrimaryGeometryField string                  `json:"primary_geometry_field"`
	SRID                 *int                    `json:"srid,omitempty"`
	CRSRef               string                  `json:"crs_ref,omitempty"`
	GeometryFields       []ConsumerGeometryField `json:"geometry_fields"`
}

type ConsumerGeometryField struct {
	Name         string `json:"name"`
	GeometryType string `json:"geometry_type,omitempty"`
	SRID         *int   `json:"srid,omitempty"`
	CRSRef       string `json:"crs_ref,omitempty"`
	Dimension    *int   `json:"dimension,omitempty"`
}

type ConsumerServiceListFilter struct {
	Actor      ServiceActor
	TenantID   uint
	Search     string
	OutputKind string
	Offset     int
	Limit      int
}
