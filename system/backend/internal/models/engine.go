package models

import (
	commonModels "github.com/addp/common/models"
)

// 直接使用 Common 模块的类型，避免重复定义
type ConnectionInfo = commonModels.ConnectionInfo
type Engine = commonModels.Engine
type EngineRuntimeDescriptor = commonModels.EngineRuntimeDescriptor
type EngineRuntimeEndpoint = commonModels.EngineRuntimeEndpoint
type JSONString = commonModels.JSONString

const (
	EngineLifecycleActive    = commonModels.EngineLifecycleActive
	EngineLifecycleDisabled  = commonModels.EngineLifecycleDisabled
	EngineLifecycleDeleting  = commonModels.EngineLifecycleDeleting
	EngineLifecycleDeleted   = commonModels.EngineLifecycleDeleted
	EngineConnectionOnline   = commonModels.EngineConnectionOnline
	EngineConnectionOffline  = commonModels.EngineConnectionOffline
	EngineConnectionUnknown  = commonModels.EngineConnectionUnknown
	EngineConnectionChecking = commonModels.EngineConnectionChecking

	ExternalArtifactPolicyDelete  = commonModels.ExternalArtifactPolicyDelete
	ExternalArtifactPolicyAbandon = commonModels.ExternalArtifactPolicyAbandon
)

// DorisReplicaRegistration selects an unbound replica by ID and version or registers a new connection.
type DorisReplicaRegistration struct {
	EngineID       uint           `json:"engine_id,omitempty"`
	Version        int64          `json:"version,omitempty"`
	Name           string         `json:"name,omitempty"`
	Description    string         `json:"description,omitempty"`
	ConnectionInfo ConnectionInfo `json:"connection_info,omitempty"`
}

type EngineCreateRequest struct {
	DorisReadOnly  bool                      `json:"doris_read_only,omitempty"`
	DorisReplica   *DorisReplicaRegistration `json:"doris_replica,omitempty"`
	Name           string                    `json:"name" binding:"required"` // 显示名称（中文或英文）
	EngineType     string                    `json:"engine_type" binding:"required"`
	EngineOrigin   string                    `json:"engine_origin"` // 引擎来源：general/extension
	ConnectionInfo ConnectionInfo            `json:"connection_info" binding:"required"`
	Description    string                    `json:"description"`
	Capabilities   *JSONString               `json:"capabilities"` // 能力声明JSON
	// CreatedByMembershipID is populated by the authenticated tenant registration route.
	CreatedByMembershipID *uint `json:"-"`
}

type EngineUpdateRequest struct {
	DorisReplica      *DorisReplicaRegistration `json:"doris_replica,omitempty"`
	Version           int64                     `json:"version" binding:"required,gt=0"`
	Name              *string                   `json:"name"` // 显示名称
	ConnectionInfo    *ConnectionInfo           `json:"connection_info"`
	ConfirmSameEngine bool                      `json:"confirm_same_engine"` // 地址变更时确认仍为同一实际引擎
	Description       *string                   `json:"description"`
	LifecycleState    *string                   `json:"lifecycle_state"`
	Capabilities      *JSONString               `json:"capabilities"` // 能力声明JSON
}

type EngineConnectionTestRequest struct {
	ConnectionInfo *ConnectionInfo `json:"connection_info"`
}

type EngineDeleteRequest struct {
	Version                int64  `json:"version" binding:"required,gt=0"`
	AssessmentID           string `json:"assessment_id" binding:"required"`
	ConfirmationToken      string `json:"confirmation_token" binding:"required"`
	ExternalArtifactPolicy string `json:"external_artifact_policy"`
}

type EngineRestoreRequest struct {
	Version           int64          `json:"version" binding:"required,gt=0"`
	Name              string         `json:"name" binding:"required"`
	ConnectionInfo    ConnectionInfo `json:"connection_info" binding:"required"`
	ConfirmSameEngine bool           `json:"confirm_same_engine"`
	Description       string         `json:"description"`
	Capabilities      *JSONString    `json:"capabilities"`
}

type EngineDeletionAssessmentRequest struct {
	RequestID              string `json:"request_id" binding:"required,uuid"`
	ExternalArtifactPolicy string `json:"external_artifact_policy"`
}

type EngineDeletionAssessmentResponse struct {
	AssessmentID string `json:"assessment_id"`
}
