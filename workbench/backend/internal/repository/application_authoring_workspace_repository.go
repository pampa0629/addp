package repository

import (
	"errors"
	"time"

	"github.com/addp/workbench/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrApplicationAuthoringWorkspaceNotFound        = errors.New("application authoring workspace not found")
	ErrApplicationAuthoringWorkspaceVersionConflict = errors.New("application authoring workspace version conflict")
)

type ApplicationAuthoringWorkspaceRepository struct {
	db *gorm.DB
}

func NewApplicationAuthoringWorkspaceRepository(db *gorm.DB) *ApplicationAuthoringWorkspaceRepository {
	return &ApplicationAuthoringWorkspaceRepository{db: db}
}

func (r *ApplicationAuthoringWorkspaceRepository) Create(workspace *models.ApplicationAuthoringWorkspace) error {
	return r.db.Create(workspace).Error
}

func (r *ApplicationAuthoringWorkspaceRepository) Get(tenantID, ownerUserID int64, id string) (*models.ApplicationAuthoringWorkspace, error) {
	return r.get(tenantID, ownerUserID, id, false)
}

func (r *ApplicationAuthoringWorkspaceRepository) GetForUpdate(tenantID, ownerUserID int64, id string) (*models.ApplicationAuthoringWorkspace, error) {
	return r.get(tenantID, ownerUserID, id, true)
}

func (r *ApplicationAuthoringWorkspaceRepository) get(tenantID, ownerUserID int64, id string, forUpdate bool) (*models.ApplicationAuthoringWorkspace, error) {
	var workspace models.ApplicationAuthoringWorkspace
	query := r.db
	if forUpdate {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.Where("tenant_id = ? AND owner_user_id = ? AND id = ?", tenantID, ownerUserID, id).First(&workspace).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrApplicationAuthoringWorkspaceNotFound
		}
		return nil, err
	}
	return &workspace, nil
}

func (r *ApplicationAuthoringWorkspaceRepository) MarkImported(tenantID, ownerUserID int64, id, applicationID string, expectedVersion, applicationVersion int64, artifactHash string) (*models.ApplicationAuthoringWorkspace, error) {
	result := r.db.Model(&models.ApplicationAuthoringWorkspace{}).
		Where("tenant_id = ? AND owner_user_id = ? AND id = ? AND version = ? AND status IN ?", tenantID, ownerUserID, id, expectedVersion, []string{models.ApplicationAuthoringWorkspaceStatusActive, models.ApplicationAuthoringWorkspaceStatusImported}).
		Updates(map[string]interface{}{
			"status":                models.ApplicationAuthoringWorkspaceStatusImported,
			"application_id":        applicationID,
			"application_version":   applicationVersion,
			"current_artifact_hash": artifactHash,
			"version":               gorm.Expr("version + 1"),
			"updated_at":            gorm.Expr("CURRENT_TIMESTAMP"),
		})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		workspace, err := r.Get(tenantID, ownerUserID, id)
		if err != nil {
			return nil, err
		}
		if workspace.Version != expectedVersion {
			return nil, ErrApplicationAuthoringWorkspaceVersionConflict
		}
		return nil, ErrApplicationAuthoringWorkspaceVersionConflict
	}
	return r.Get(tenantID, ownerUserID, id)
}

func NewApplicationAuthoringWorkspace(tenantID, ownerUserID int64, name, description string, expiresAt time.Time) *models.ApplicationAuthoringWorkspace {
	return &models.ApplicationAuthoringWorkspace{
		ID:                    uuid.NewString(),
		TenantID:              tenantID,
		OwnerUserID:           ownerUserID,
		Name:                  name,
		Description:           description,
		ArtifactSchemaVersion: models.ApplicationArtifactSchemaVersion,
		Status:                models.ApplicationAuthoringWorkspaceStatusActive,
		ApplicationVersion:    1,
		CurrentArtifactHash:   "",
		Version:               1,
		ExpiresAt:             expiresAt,
	}
}
