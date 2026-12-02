package plugin

import "context"

// PreparedFederatedQuery binds remote native read facts and execution to the
// same short-lived Runtime session. Closing it releases that session, not a task.
type PreparedFederatedQuery interface {
	QueryReadPlan
	SourceCatalogModels() map[uint]EngineCatalogModelSpec
	EngineVersions() map[uint]string
	Execute(context.Context) (*QueryResult, error)
	Close(context.Context) error
}

// PreparedFederatedQueryProvider is optional: runtimes without complete native
// read facts retain the unresolved protection gate, never an inferred read set.
type PreparedFederatedQueryProvider interface {
	PrepareFederatedQuery(context.Context, ConnectionInfo, FederatedQueryRequest) (PreparedFederatedQuery, error)
}

// FederatedQueryPreparation is the Runtime's response before reading business values.
type FederatedQueryPreparation struct {
	QueryID       string                   `json:"query_id"`
	TargetVersion string                   `json:"target_engine_version,omitempty"`
	Sources       []FederatedSourceVersion `json:"sources"`
	Scope         *QueryEngineReadScope    `json:"engine_read_scope"`
	Reads         *QueryReadSet            `json:"read_set"`
}

type FederatedSourceVersion struct {
	ID      uint   `json:"engine_id"`
	Type    string `json:"engine_type"`
	Version string `json:"version"`
}
