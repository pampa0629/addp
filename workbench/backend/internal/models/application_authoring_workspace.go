package models

import "time"

const (
	ApplicationAuthoringWorkspaceStatusActive   = "active"
	ApplicationAuthoringWorkspaceStatusImported = "imported"
	ApplicationAuthoringWorkspaceStatusExpired  = "expired"
	ApplicationAuthoringWorkspaceStatusRevoked  = "revoked"
	ApplicationArtifactSchemaVersion            = "addp.workbench_application_artifact/v1"
)

// ApplicationAuthoringWorkspace is a short-lived external authoring context.
// It owns no runtime credential and is only a bridge to a Workbench draft.
type ApplicationAuthoringWorkspace struct {
	ID                    string    `gorm:"type:uuid;primaryKey" json:"workspace_id"`
	TenantID              int64     `gorm:"not null;index:idx_workbench_authoring_workspace_owner,priority:1" json:"-"`
	OwnerUserID           int64     `gorm:"not null;index:idx_workbench_authoring_workspace_owner,priority:2" json:"-"`
	Name                  string    `gorm:"type:varchar(200);not null" json:"name"`
	Description           string    `gorm:"type:text;not null" json:"description"`
	ApplicationID         *string   `gorm:"type:uuid;index" json:"application_id,omitempty"`
	ArtifactSchemaVersion string    `gorm:"type:varchar(96);not null" json:"artifact_schema_version"`
	Status                string    `gorm:"type:varchar(32);not null" json:"status"`
	ApplicationVersion    int64     `gorm:"not null" json:"application_version"`
	CurrentArtifactHash   string    `gorm:"type:varchar(71);not null" json:"current_artifact_hash"`
	Version               int64     `gorm:"not null" json:"version"`
	ExpiresAt             time.Time `gorm:"not null" json:"expires_at"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

func (ApplicationAuthoringWorkspace) TableName() string {
	return "workbench.application_authoring_workspaces"
}

type ApplicationAuthoringWorkspaceCreateRequest struct {
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
}

type ApplicationCapabilityManifest struct {
	ArtifactSchemaVersion      string   `json:"artifact_schema_version"`
	DataApplicationSchema      string   `json:"data_application_schema_version"`
	ServiceTypes               []string `json:"service_types"`
	RendererTypes              []string `json:"renderer_types"`
	SupportedOperations        []string `json:"supported_operations"`
	DisallowedArtifactContents []string `json:"disallowed_artifact_contents"`
}

type ApplicationAuthoringWorkspaceResponse struct {
	Workspace   ApplicationAuthoringWorkspace `json:"workspace"`
	Manifest    ApplicationCapabilityManifest `json:"capability_manifest"`
	Application *DataApplicationResponse      `json:"application,omitempty"`
}

type ApplicationArtifact struct {
	ArtifactSchemaVersion string                  `json:"artifact_schema_version" binding:"required"`
	WorkspaceID           string                  `json:"workspace_id" binding:"required"`
	ApplicationID         string                  `json:"application_id,omitempty"`
	SourceRevision        string                  `json:"source_revision" binding:"required"`
	ContentHash           string                  `json:"content_hash" binding:"required"`
	Name                  string                  `json:"name" binding:"required"`
	Description           string                  `json:"description"`
	Snapshot              DataApplicationSnapshot `json:"snapshot" binding:"required"`
}

type ApplicationArtifactDiagnostic struct {
	Code    string `json:"code"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

type ApplicationArtifactValidationResponse struct {
	Status      string                          `json:"status"`
	Diagnostics []ApplicationArtifactDiagnostic `json:"diagnostics"`
	Normalized  *ApplicationArtifact            `json:"normalized_artifact,omitempty"`
	Workspace   ApplicationAuthoringWorkspace   `json:"workspace"`
}

type ApplicationArtifactImportResponse struct {
	Status      string                        `json:"status"`
	Workspace   ApplicationAuthoringWorkspace `json:"workspace"`
	Application DataApplicationResponse       `json:"application"`
}
