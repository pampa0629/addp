package service

import (
	"context"
	"testing"
	"time"

	"github.com/addp/workbench/internal/models"
)

type memoryApplicationAuthoringWorkspaceRepository struct {
	workspace   *models.ApplicationAuthoringWorkspace
	createCalls int
	markCalls   int
}

func (r *memoryApplicationAuthoringWorkspaceRepository) Create(workspace *models.ApplicationAuthoringWorkspace) error {
	r.createCalls++
	copy := *workspace
	r.workspace = &copy
	return nil
}

func (r *memoryApplicationAuthoringWorkspaceRepository) Get(tenantID, ownerUserID int64, id string) (*models.ApplicationAuthoringWorkspace, error) {
	if r.workspace == nil || r.workspace.TenantID != tenantID || r.workspace.OwnerUserID != ownerUserID || r.workspace.ID != id {
		return nil, ErrApplicationAuthoringWorkspaceNotFound
	}
	copy := *r.workspace
	return &copy, nil
}

func (r *memoryApplicationAuthoringWorkspaceRepository) GetForUpdate(tenantID, ownerUserID int64, id string) (*models.ApplicationAuthoringWorkspace, error) {
	return r.Get(tenantID, ownerUserID, id)
}

func (r *memoryApplicationAuthoringWorkspaceRepository) MarkImported(tenantID, ownerUserID int64, id, applicationID string, expectedVersion, applicationVersion int64, artifactHash string) (*models.ApplicationAuthoringWorkspace, error) {
	r.markCalls++
	if r.workspace == nil || r.workspace.TenantID != tenantID || r.workspace.OwnerUserID != ownerUserID || r.workspace.ID != id {
		return nil, ErrApplicationAuthoringWorkspaceNotFound
	}
	if r.workspace.Version != expectedVersion {
		return nil, ErrApplicationAuthoringWorkspaceVersionConflict
	}
	copy := *r.workspace
	copy.ApplicationID = &applicationID
	copy.ApplicationVersion = applicationVersion
	copy.CurrentArtifactHash = artifactHash
	copy.Status = models.ApplicationAuthoringWorkspaceStatusImported
	copy.Version++
	r.workspace = &copy
	return &copy, nil
}

func TestApplicationAuthoringCreateWorkspaceIsEmptyAndHasNoApplication(t *testing.T) {
	repository := &memoryApplicationAuthoringWorkspaceRepository{}
	applications := NewDataApplicationService(newMemoryDataApplicationRepository(), &fakeDescriptorReader{descriptor: testDescriptor(false)}, nil)
	service := NewApplicationAuthoringService(repository, applications, nil)
	service.now = func() time.Time { return time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC) }

	response, err := service.CreateWorkspace(7, 11, models.ApplicationAuthoringWorkspaceCreateRequest{Name: "External workspace", Description: "AI authoring"})
	if err != nil {
		t.Fatal(err)
	}
	if repository.createCalls != 1 || response.Workspace.ApplicationID != nil || response.Application != nil {
		t.Fatalf("workspace unexpectedly created application: %#v", response)
	}
	if response.Workspace.Name != "External workspace" || response.Workspace.Description != "AI authoring" {
		t.Fatalf("workspace identity = %#v", response.Workspace)
	}
	if response.Workspace.Status != models.ApplicationAuthoringWorkspaceStatusActive || response.Workspace.ExpiresAt.IsZero() {
		t.Fatalf("workspace lifecycle = %#v", response.Workspace)
	}
	if response.Manifest.ArtifactSchemaVersion != models.ApplicationArtifactSchemaVersion {
		t.Fatalf("manifest = %#v", response.Manifest)
	}
}

func TestApplicationAuthoringValidateDoesNotWrite(t *testing.T) {
	repository := &memoryApplicationAuthoringWorkspaceRepository{}
	applications := NewDataApplicationService(newMemoryDataApplicationRepository(), &fakeDescriptorReader{descriptor: testDescriptor(false)}, nil)
	service := NewApplicationAuthoringService(repository, applications, nil)
	created, err := service.CreateWorkspace(7, 11, models.ApplicationAuthoringWorkspaceCreateRequest{Name: "External workspace", Description: "AI authoring"})
	if err != nil {
		t.Fatal(err)
	}
	artifact := testApplicationArtifact(created.Workspace.ID)
	result := service.Validate(context.Background(), 7, 11, created.Workspace.ID, DescriptorRequest{BearerToken: "user-token"}, artifact)
	if result.Status != "ready_for_review" || repository.markCalls != 0 || repository.createCalls != 1 {
		t.Fatalf("validate changed state or failed: status=%s create=%d mark=%d", result.Status, repository.createCalls, repository.markCalls)
	}
}

func TestApplicationAuthoringImportCreatesDraftAndRejectsStaleRevision(t *testing.T) {
	applicationsRepository := newMemoryDataApplicationRepository()
	applications := NewDataApplicationService(applicationsRepository, &fakeDescriptorReader{descriptor: testDescriptor(false)}, nil)
	workspaceRepository := &memoryApplicationAuthoringWorkspaceRepository{}
	service := NewApplicationAuthoringService(workspaceRepository, applications, nil)
	created, err := service.CreateWorkspace(7, 11, models.ApplicationAuthoringWorkspaceCreateRequest{Name: "External workspace", Description: "AI authoring"})
	if err != nil {
		t.Fatal(err)
	}
	artifact := testApplicationArtifact(created.Workspace.ID)
	validated := service.Validate(context.Background(), 7, 11, created.Workspace.ID, DescriptorRequest{BearerToken: "user-token"}, artifact)
	if validated.Status != "ready_for_review" || validated.Normalized == nil {
		t.Fatalf("initial validation = %#v", validated)
	}
	normalizedArtifact := *validated.Normalized
	imported, err := service.Import(context.Background(), 7, 11, created.Workspace.ID, DescriptorRequest{BearerToken: "user-token"}, normalizedArtifact)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Application.ID == "" || imported.Workspace.ApplicationID == nil || *imported.Workspace.ApplicationID != imported.Application.ID {
		t.Fatalf("import response = %#v", imported)
	}
	if imported.Application.Snapshot.Components[0].ContractFingerprint != testFingerprint() {
		t.Fatalf("contract fingerprint was not normalized: %#v", imported.Application.Snapshot.Components[0])
	}
	repeated, err := service.Import(context.Background(), 7, 11, created.Workspace.ID, DescriptorRequest{BearerToken: "user-token"}, normalizedArtifact)
	if err != nil {
		t.Fatal(err)
	}
	if repeated.Status != "draft_reused" || repeated.Application.ID != imported.Application.ID || len(applicationsRepository.apps) != 1 || workspaceRepository.markCalls != 1 {
		t.Fatalf("repeated import was not idempotent: repeated=%#v apps=%d marks=%d", repeated, len(applicationsRepository.apps), workspaceRepository.markCalls)
	}

	stale := testApplicationArtifact(created.Workspace.ID)
	stale.ApplicationID = imported.Application.ID
	stale.SourceRevision = "0"
	stale.ContentHash = applicationArtifactContentHash(stale)
	response := service.Validate(context.Background(), 7, 11, created.Workspace.ID, DescriptorRequest{BearerToken: "user-token"}, stale)
	if response.Status != "invalid_artifact" || len(response.Diagnostics) == 0 || response.Diagnostics[0].Code != "source_revision_mismatch" {
		t.Fatalf("stale validation = %#v", response)
	}
}

func TestApplicationAuthoringRejectsInvalidHash(t *testing.T) {
	applications := NewDataApplicationService(newMemoryDataApplicationRepository(), &fakeDescriptorReader{descriptor: testDescriptor(false)}, nil)
	workspaceRepository := &memoryApplicationAuthoringWorkspaceRepository{}
	service := NewApplicationAuthoringService(workspaceRepository, applications, nil)
	created, err := service.CreateWorkspace(7, 11, models.ApplicationAuthoringWorkspaceCreateRequest{Name: "External workspace", Description: "AI authoring"})
	if err != nil {
		t.Fatal(err)
	}
	artifact := testApplicationArtifact(created.Workspace.ID)
	artifact.ContentHash = "sha256:invalid"
	response := service.Validate(context.Background(), 7, 11, created.Workspace.ID, DescriptorRequest{BearerToken: "user-token"}, artifact)
	if response.Status != "invalid_artifact" || len(response.Diagnostics) != 1 || response.Diagnostics[0].Code != "content_hash_mismatch" {
		t.Fatalf("invalid hash response = %#v", response)
	}
	if workspaceRepository.markCalls != 0 {
		t.Fatalf("invalid hash changed workspace")
	}
}

func testApplicationArtifact(workspaceID string) models.ApplicationArtifact {
	artifact := models.ApplicationArtifact{
		ArtifactSchemaVersion: models.ApplicationArtifactSchemaVersion,
		WorkspaceID:           workspaceID,
		SourceRevision:        "0",
		Name:                  "External AI application",
		Description:           "Generated declarationally",
		Snapshot:              testDataApplicationSnapshot(),
	}
	artifact.ContentHash = applicationArtifactContentHash(artifact)
	return artifact
}
