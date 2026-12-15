package models

// EnvironmentResource is either a query engine, a locator, or a parent locator and child name.
type EnvironmentResource struct {
	EngineID uint   `json:"engine_id,omitempty"`
	Locator  string `json:"locator,omitempty"`
	Name     string `json:"name,omitempty"`
}

// TaskBinding identifies a slot by its meaning and original resource, not by array position.
type TaskBinding struct {
	Role        string              `json:"role" enums:"engine,input,target,result,context"`
	Node        string              `json:"node,omitempty"`
	Operator    string              `json:"operator,omitempty"`
	Field       string              `json:"field"`
	Development EnvironmentResource `json:"development"`
	Production  EnvironmentResource `json:"production"`
}

type TaskEnvironmentRequest struct {
	Version  int64         `json:"version" binding:"required,gt=0"`
	Bindings []TaskBinding `json:"bindings" binding:"required"`
}

type EnvironmentSlot struct {
	TaskBinding
	ResourceType string `json:"resource_type,omitempty"`
	SharedWrite  bool   `json:"shared_write,omitempty"`
}

type TaskEnvironment struct {
	Version        int64                            `json:"version"`
	Slots          []EnvironmentSlot                `json:"slots"`
	Stale          []TaskBinding                    `json:"stale,omitempty"`
	Engines        []WorkflowStorageEngineCandidate `json:"engines"`
	QueryEngineIDs []uint                           `json:"query_engine_ids,omitempty"`
	RuntimeID      uint                             `json:"runtime_id,omitempty"`
	Incomplete     bool                             `json:"incomplete,omitempty"`
}
