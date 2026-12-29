package repository

import (
	"errors"
	"time"

	"github.com/addp/service/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrTileAssetGrantConflict = errors.New("tile Asset grant source identity conflict")

type TileAssetGrantRepository struct{ db *gorm.DB }

func NewTileAssetGrantRepository(db *gorm.DB) *TileAssetGrantRepository {
	return &TileAssetGrantRepository{db: db}
}

func (r *TileAssetGrantRepository) Fulfill(input models.TileAssetGrant) (*models.TileAssetGrant, error) {
	input.ID = uuid.New()
	input.SourceModule = models.TileAssetGrantSourceAsset
	input.Permission = models.TileAssetGrantPermission
	input.Effect = models.TileAssetGrantEffectAllow
	var result models.TileAssetGrant
	err := r.db.Transaction(func(tx *gorm.DB) error {
		existing, err := lockTileAssetGrant(tx, &input)
		if err != nil {
			return err
		}
		if !sameTileAssetGrant(existing, input) || existing.RevokedAt != nil {
			return ErrTileAssetGrantConflict
		}
		result = existing
		return nil
	})
	return &result, err
}

func (r *TileAssetGrantRepository) Revoke(input models.TileAssetGrant, revokedAt time.Time) (*models.TileAssetGrant, error) {
	input.ID = uuid.New()
	input.SourceModule = models.TileAssetGrantSourceAsset
	input.Permission = models.TileAssetGrantPermission
	input.Effect = models.TileAssetGrantEffectAllow
	input.RevokedAt = &revokedAt
	var result models.TileAssetGrant
	err := r.db.Transaction(func(tx *gorm.DB) error {
		existing, err := lockTileAssetGrant(tx, &input)
		if err != nil {
			return err
		}
		if !sameTileAssetGrant(existing, input) {
			return ErrTileAssetGrantConflict
		}
		if existing.RevokedAt == nil {
			if err := tx.Model(&existing).Updates(map[string]any{"revoked_at": revokedAt, "updated_at": revokedAt}).Error; err != nil {
				return err
			}
			existing.RevokedAt = &revokedAt
		}
		result = existing
		return nil
	})
	return &result, err
}

func (r *TileAssetGrantRepository) Allows(tenant, serviceID, membership uint, now time.Time) (bool, error) {
	var count int64
	err := r.db.Model(&models.TileAssetGrant{}).
		Where("tenant_id = ? AND tile_service_id = ? AND membership_id = ? AND permission = ? AND effect = ? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)",
			tenant, serviceID, membership, models.TileAssetGrantPermission, models.TileAssetGrantEffectAllow, now).
		Count(&count).Error
	return count > 0, err
}

func lockTileAssetGrant(tx *gorm.DB, input *models.TileAssetGrant) (models.TileAssetGrant, error) {
	var existing models.TileAssetGrant
	conflict := clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "source_module"}, {Name: "source_identity"}}, DoNothing: true}
	if err := tx.Clauses(conflict).Create(input).Error; err != nil {
		return existing, err
	}
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND source_module = ? AND source_identity = ?", input.TenantID, input.SourceModule, input.SourceIdentity).First(&existing).Error
	if err == nil && existing.ID == input.ID {
		return *input, nil
	}
	return existing, err
}

func sameTileAssetGrant(existing, input models.TileAssetGrant) bool {
	return existing.TileServiceID == input.TileServiceID && existing.MembershipID == input.MembershipID && existing.PrincipalID == input.PrincipalID &&
		existing.Permission == models.TileAssetGrantPermission && existing.Effect == models.TileAssetGrantEffectAllow &&
		existing.ContractFingerprint == input.ContractFingerprint && sameGrantTime(existing.ExpiresAt, input.ExpiresAt)
}
