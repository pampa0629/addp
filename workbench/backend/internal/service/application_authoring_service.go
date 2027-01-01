package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/addp/workbench/internal/models"
	"github.com/addp/workbench/internal/repository"
	"gorm.io/gorm"
)

const applicationAuthoringWorkspaceTTL = 24 * time.Hour

type applicationAuthoringWorkspaceRepository interface {
	Create(*models.ApplicationAuthoringWorkspace) error
	Get(tenantID, ownerUserID int64, id string) (*models.ApplicationAuthoringWorkspace, error)
	GetForUpdate(tenantID, ownerUserID int64, id string) (*models.ApplicationAuthoringWorkspace, error)
	MarkImported(tenantID, ownerUserID int64, id, applicationID string, expectedVersion, applicationVersion int64, artifactHash string) (*models.ApplicationAuthoringWorkspace, error)
}

type ApplicationAuthoringService struct {
	workspaces   applicationAuthoringWorkspaceRepository
	applications *DataApplicationService
	db           *gorm.DB
	now          func() time.Time
}

func NewApplicationAuthoringService(workspaces applicationAuthoringWorkspaceRepository, applications *DataApplicationService, db *gorm.DB) *ApplicationAuthoringService {
	return &ApplicationAuthoringService{workspaces: workspaces, applications: applications, db: db, now: time.Now}
}

func (s *ApplicationAuthoringService) CreateWorkspace(tenantID, ownerUserID int64, input models.ApplicationAuthoringWorkspaceCreateRequest) (*models.ApplicationAuthoringWorkspaceResponse, error) {
	if tenantID <= 0 || ownerUserID <= 0 {
		return nil, ErrInvalidDataApplication
	}
	name, description, err := validateDataApplicationIdentity(input.Name, input.Description)
	if err != nil {
		return nil, ErrInvalidDataApplication
	}
	workspace := repository.NewApplicationAuthoringWorkspace(tenantID, ownerUserID, name, description, s.now().UTC().Add(applicationAuthoringWorkspaceTTL))
	if err := s.workspaces.Create(workspace); err != nil {
		return nil, err
	}
	return s.response(workspace, nil), nil
}

func (s *ApplicationAuthoringService) GetWorkspace(tenantID, ownerUserID int64, id string) (*models.ApplicationAuthoringWorkspaceResponse, error) {
	workspace, err := s.workspaces.Get(tenantID, ownerUserID, id)
	if err != nil {
		return nil, mapApplicationAuthoringRepositoryError(err)
	}
	if s.workspaceExpired(workspace) {
		workspace.Status = models.ApplicationAuthoringWorkspaceStatusExpired
	}
	var application *models.DataApplicationResponse
	if workspace.ApplicationID != nil {
		application, err = s.applications.Get(tenantID, ownerUserID, *workspace.ApplicationID)
		if err != nil {
			return nil, err
		}
	}
	return s.response(workspace, application), nil
}

// Validate returns a normalized artifact without changing the workspace or application.
func (s *ApplicationAuthoringService) Validate(ctx context.Context, tenantID, ownerUserID int64, workspaceID string, descriptorRequest DescriptorRequest, artifact models.ApplicationArtifact) models.ApplicationArtifactValidationResponse {
	workspace, err := s.workspaces.Get(tenantID, ownerUserID, workspaceID)
	if err != nil {
		return models.ApplicationArtifactValidationResponse{Status: "invalid_artifact", Diagnostics: []models.ApplicationArtifactDiagnostic{{Code: "workspace_not_found", Message: "application authoring workspace was not found"}}}
	}
	if diagnostics := s.validateWorkspace(workspace, artifact); len(diagnostics) > 0 {
		return models.ApplicationArtifactValidationResponse{Status: "invalid_artifact", Diagnostics: diagnostics, Workspace: *workspace}
	}
	if workspace.ApplicationID != nil {
		application, getErr := s.applications.Get(tenantID, ownerUserID, *workspace.ApplicationID)
		if getErr != nil {
			return models.ApplicationArtifactValidationResponse{Status: "invalid_artifact", Diagnostics: []models.ApplicationArtifactDiagnostic{{Code: "application_not_found", Message: "workspace application was not found"}}, Workspace: *workspace}
		}
		if artifact.SourceRevision != strconv.FormatInt(application.Version, 10) {
			return models.ApplicationArtifactValidationResponse{Status: "invalid_artifact", Diagnostics: []models.ApplicationArtifactDiagnostic{{Code: "source_revision_mismatch", Message: "artifact source_revision does not match the current application version"}}, Workspace: *workspace}
		}
	}
	if err := validateArtifactContentHash(artifact); err != nil {
		return models.ApplicationArtifactValidationResponse{Status: "invalid_artifact", Diagnostics: []models.ApplicationArtifactDiagnostic{{Code: "content_hash_mismatch", Message: "artifact content_hash does not match the submitted content"}}, Workspace: *workspace}
	}
	if err := validateDataApplicationIdentityForArtifact(artifact.Name, artifact.Description); err != nil {
		return models.ApplicationArtifactValidationResponse{Status: "invalid_artifact", Diagnostics: []models.ApplicationArtifactDiagnostic{{Code: "invalid_identity", Message: "application name or description is invalid"}}, Workspace: *workspace}
	}
	normalized, err := s.applications.NormalizeAuthoringSnapshot(ctx, descriptorRequest, artifact.Snapshot)
	if err != nil {
		return models.ApplicationArtifactValidationResponse{Status: artifactErrorStatus(err), Diagnostics: []models.ApplicationArtifactDiagnostic{{Code: artifactErrorCode(err), Message: "application snapshot failed Workbench validation"}}, Workspace: *workspace}
	}
	artifact.Snapshot = normalized
	artifact.ContentHash = applicationArtifactContentHash(artifact)
	return models.ApplicationArtifactValidationResponse{Status: "ready_for_review", Diagnostics: []models.ApplicationArtifactDiagnostic{}, Normalized: &artifact, Workspace: *workspace}
}

func (s *ApplicationAuthoringService) Import(ctx context.Context, tenantID, ownerUserID int64, workspaceID string, descriptorRequest DescriptorRequest, artifact models.ApplicationArtifact) (*models.ApplicationArtifactImportResponse, error) {
	if response, handled, err := s.idempotentImport(tenantID, ownerUserID, workspaceID, artifact); handled {
		return response, err
	}
	validation := s.Validate(ctx, tenantID, ownerUserID, workspaceID, descriptorRequest, artifact)
	if validation.Status != "ready_for_review" || validation.Normalized == nil {
		return nil, ErrInvalidApplicationArtifact
	}
	if s.db != nil {
		return s.importTransaction(ctx, tenantID, ownerUserID, workspaceID, *validation.Normalized)
	}
	return s.importValidated(ctx, tenantID, ownerUserID, workspaceID, descriptorRequest, validation.Workspace, *validation.Normalized)
}

func (s *ApplicationAuthoringService) importValidated(ctx context.Context, tenantID, ownerUserID int64, workspaceID string, descriptorRequest DescriptorRequest, workspace models.ApplicationAuthoringWorkspace, normalizedArtifact models.ApplicationArtifact) (*models.ApplicationArtifactImportResponse, error) {
	var application *models.DataApplicationResponse
	var err error
	if workspace.ApplicationID == nil {
		application, err = s.applications.Create(ctx, tenantID, ownerUserID, descriptorRequest, models.DataApplicationCreateRequest{
			Name: normalizedArtifact.Name, Description: normalizedArtifact.Description, Snapshot: normalizedArtifact.Snapshot,
		})
	} else {
		current, getErr := s.applications.Get(tenantID, ownerUserID, *workspace.ApplicationID)
		if getErr != nil {
			return nil, getErr
		}
		if strconv.FormatInt(current.Version, 10) != normalizedArtifact.SourceRevision {
			return nil, ErrApplicationAuthoringWorkspaceVersionConflict
		}
		application, err = s.applications.Update(ctx, tenantID, ownerUserID, *workspace.ApplicationID, descriptorRequest, models.DataApplicationUpdateRequest{
			Name: normalizedArtifact.Name, Description: normalizedArtifact.Description, Snapshot: normalizedArtifact.Snapshot, Version: current.Version,
		})
	}
	if err != nil {
		return nil, err
	}
	applicationID := application.ID
	updatedWorkspace, err := s.workspaces.MarkImported(tenantID, ownerUserID, workspaceID, applicationID, workspace.Version, application.Version, normalizedArtifact.ContentHash)
	if err != nil {
		return nil, mapApplicationAuthoringRepositoryError(err)
	}
	return &models.ApplicationArtifactImportResponse{Status: "draft_imported", Workspace: *updatedWorkspace, Application: *application}, nil
}

func (s *ApplicationAuthoringService) idempotentImport(tenantID, ownerUserID int64, workspaceID string, artifact models.ApplicationArtifact) (*models.ApplicationArtifactImportResponse, bool, error) {
	if validateArtifactContentHash(artifact) != nil {
		return nil, false, nil
	}
	workspace, err := s.workspaces.Get(tenantID, ownerUserID, workspaceID)
	if err != nil || s.workspaceExpired(workspace) || workspace.Status != models.ApplicationAuthoringWorkspaceStatusImported || workspace.ApplicationID == nil || workspace.CurrentArtifactHash != artifact.ContentHash {
		return nil, false, nil
	}
	if artifact.ArtifactSchemaVersion != models.ApplicationArtifactSchemaVersion || artifact.WorkspaceID != workspace.ID || (artifact.ApplicationID != "" && artifact.ApplicationID != *workspace.ApplicationID) {
		return nil, false, nil
	}
	application, err := s.applications.Get(tenantID, ownerUserID, *workspace.ApplicationID)
	if err != nil {
		return nil, true, err
	}
	return &models.ApplicationArtifactImportResponse{Status: "draft_reused", Workspace: *workspace, Application: *application}, true, nil
}

func (s *ApplicationAuthoringService) importTransaction(ctx context.Context, tenantID, ownerUserID int64, workspaceID string, artifact models.ApplicationArtifact) (*models.ApplicationArtifactImportResponse, error) {
	var response *models.ApplicationArtifactImportResponse
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		workspaceRepository := repository.NewApplicationAuthoringWorkspaceRepository(tx)
		workspace, err := workspaceRepository.GetForUpdate(tenantID, ownerUserID, workspaceID)
		if err != nil {
			return err
		}
		if s.workspaceExpired(workspace) {
			return ErrInvalidApplicationArtifact
		}

		applications := s.applications.withRepository(repository.NewDataApplicationRepository(tx))
		if workspace.Status == models.ApplicationAuthoringWorkspaceStatusImported && workspace.ApplicationID != nil && workspace.CurrentArtifactHash == artifact.ContentHash {
			if artifact.ArtifactSchemaVersion != models.ApplicationArtifactSchemaVersion || artifact.WorkspaceID != workspace.ID || (artifact.ApplicationID != "" && artifact.ApplicationID != *workspace.ApplicationID) {
				return ErrInvalidApplicationArtifact
			}
			application, err := applications.Get(tenantID, ownerUserID, *workspace.ApplicationID)
			if err != nil {
				return err
			}
			response = &models.ApplicationArtifactImportResponse{Status: "draft_reused", Workspace: *workspace, Application: *application}
			return nil
		}
		if len(s.validateWorkspace(workspace, artifact)) > 0 {
			return ErrInvalidApplicationArtifact
		}

		var application *models.DataApplicationResponse
		if workspace.ApplicationID == nil {
			application, err = applications.createNormalizedDraft(tenantID, ownerUserID, artifact.Name, artifact.Description, artifact.Snapshot)
		} else {
			application, err = applications.Get(tenantID, ownerUserID, *workspace.ApplicationID)
			if err != nil {
				return err
			}
			if artifact.SourceRevision != strconv.FormatInt(application.Version, 10) {
				return ErrInvalidApplicationArtifact
			}
			application, err = applications.updateNormalizedDraft(tenantID, ownerUserID, *workspace.ApplicationID, artifact.Name, artifact.Description, artifact.Snapshot, application.Version)
		}
		if err != nil {
			return err
		}

		artifact.Snapshot = application.Snapshot
		artifact.ContentHash = applicationArtifactContentHash(artifact)
		updatedWorkspace, err := workspaceRepository.MarkImported(tenantID, ownerUserID, workspaceID, application.ID, workspace.Version, application.Version, artifact.ContentHash)
		if err != nil {
			return err
		}
		response = &models.ApplicationArtifactImportResponse{Status: "draft_imported", Workspace: *updatedWorkspace, Application: *application}
		return nil
	})
	if err != nil {
		return nil, mapApplicationAuthoringRepositoryError(err)
	}
	return response, nil
}

func (s *ApplicationAuthoringService) response(workspace *models.ApplicationAuthoringWorkspace, application *models.DataApplicationResponse) *models.ApplicationAuthoringWorkspaceResponse {
	return &models.ApplicationAuthoringWorkspaceResponse{
		Workspace: *workspace,
		Manifest: models.ApplicationCapabilityManifest{
			ArtifactSchemaVersion:      models.ApplicationArtifactSchemaVersion,
			DataApplicationSchema:      models.DataApplicationSnapshotSchemaVersion,
			ServiceTypes:               []string{"query"},
			RendererTypes:              []string{"table", "chart", "map", "value"},
			SupportedOperations:        []string{"workspace.inspect", "workspace.capabilities.get", "artifact.validate", "artifact.submit"},
			DisallowedArtifactContents: []string{"credentials", "tokens", "arbitrary_code", "service_urls", "query_results"},
		},
		Application: application,
	}
}

func (s *ApplicationAuthoringService) workspaceExpired(workspace *models.ApplicationAuthoringWorkspace) bool {
	return !workspace.ExpiresAt.IsZero() && !s.now().UTC().Before(workspace.ExpiresAt)
}

func (s *ApplicationAuthoringService) validateWorkspace(workspace *models.ApplicationAuthoringWorkspace, artifact models.ApplicationArtifact) []models.ApplicationArtifactDiagnostic {
	diagnostics := make([]models.ApplicationArtifactDiagnostic, 0)
	if s.workspaceExpired(workspace) {
		diagnostics = append(diagnostics, models.ApplicationArtifactDiagnostic{Code: "workspace_expired", Message: "application authoring workspace has expired"})
	}
	if workspace.Status != models.ApplicationAuthoringWorkspaceStatusActive && workspace.Status != models.ApplicationAuthoringWorkspaceStatusImported {
		diagnostics = append(diagnostics, models.ApplicationArtifactDiagnostic{Code: "workspace_unavailable", Message: "application authoring workspace is not available"})
	}
	if artifact.ArtifactSchemaVersion != models.ApplicationArtifactSchemaVersion {
		diagnostics = append(diagnostics, models.ApplicationArtifactDiagnostic{Code: "unsupported_artifact_schema", Message: "unsupported application artifact schema"})
	}
	if artifact.WorkspaceID != workspace.ID {
		diagnostics = append(diagnostics, models.ApplicationArtifactDiagnostic{Code: "workspace_mismatch", Message: "artifact workspace_id does not match the workspace"})
	}
	if workspace.ApplicationID != nil && artifact.ApplicationID != *workspace.ApplicationID {
		diagnostics = append(diagnostics, models.ApplicationArtifactDiagnostic{Code: "application_mismatch", Message: "artifact application_id does not match the workspace application"})
	}
	if workspace.ApplicationID == nil && artifact.ApplicationID != "" {
		diagnostics = append(diagnostics, models.ApplicationArtifactDiagnostic{Code: "application_mismatch", Message: "a new workspace cannot submit an application_id"})
	}
	if workspace.ApplicationID == nil && artifact.SourceRevision != "0" {
		diagnostics = append(diagnostics, models.ApplicationArtifactDiagnostic{Code: "source_revision_mismatch", Message: "a new workspace must use source_revision 0"})
	}
	return diagnostics
}

func validateArtifactContentHash(artifact models.ApplicationArtifact) error {
	if strings.TrimSpace(artifact.ContentHash) != applicationArtifactContentHash(artifact) {
		return ErrInvalidApplicationArtifact
	}
	return nil
}

func applicationArtifactContentHash(artifact models.ApplicationArtifact) string {
	copyArtifact := struct {
		Name        string                         `json:"name"`
		Description string                         `json:"description"`
		Snapshot    models.DataApplicationSnapshot `json:"snapshot"`
	}{Name: artifact.Name, Description: artifact.Description, Snapshot: artifact.Snapshot}
	content, err := json.Marshal(copyArtifact)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(digest[:])
}

func artifactErrorStatus(err error) string {
	if err == ErrServiceAccessDenied {
		return "permission_missing"
	}
	return "invalid_artifact"
}

func artifactErrorCode(err error) string {
	switch err {
	case ErrServiceAccessDenied:
		return "permission_missing"
	case ErrServiceUnavailable:
		return "service_unavailable"
	case ErrInvalidApplicationArtifact:
		return "invalid_artifact"
	default:
		return "invalid_snapshot"
	}
}

func validateDataApplicationIdentityForArtifact(name, description string) error {
	_, _, err := validateDataApplicationIdentity(name, description)
	return err
}

func mapApplicationAuthoringRepositoryError(err error) error {
	switch err {
	case repository.ErrApplicationAuthoringWorkspaceNotFound:
		return ErrApplicationAuthoringWorkspaceNotFound
	case repository.ErrApplicationAuthoringWorkspaceVersionConflict:
		return ErrApplicationAuthoringWorkspaceVersionConflict
	default:
		return err
	}
}

var (
	ErrInvalidApplicationArtifact                   = errorString("invalid application artifact")
	ErrApplicationAuthoringWorkspaceNotFound        = errorString("application authoring workspace not found")
	ErrApplicationAuthoringWorkspaceVersionConflict = errorString("application authoring workspace version conflict")
)

type errorString string

func (e errorString) Error() string { return string(e) }
