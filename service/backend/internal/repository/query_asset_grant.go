package repository

import (
	"errors"
	"time"

	"github.com/addp/service/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrQueryAssetGrantConflict = errors.New("query Asset grant source identity conflict")

type QueryAssetGrantRepository struct{ db *gorm.DB }

func NewQueryAssetGrantRepository(db *gorm.DB) *QueryAssetGrantRepository {
	return &QueryAssetGrantRepository{db: db}
}

func (r *QueryAssetGrantRepository) Fulfill(input models.QueryAssetGrant) (*models.QueryAssetGrant, error) {
	input.ID = uuid.New()
	input.SourceModule = models.QueryAssetGrantSourceAsset
	input.Permission = models.QueryAssetGrantPermission
	input.Effect = models.QueryAssetGrantEffectAllow
	var result models.QueryAssetGrant
	err := r.db.Transaction(func(tx *gorm.DB) error {
		existing, err := lockQueryAssetGrant(tx, &input)
		if err != nil {
			return err
		}
		if !sameQueryAssetGrant(existing, input) || existing.RevokedAt != nil {
			return ErrQueryAssetGrantConflict
		}
		result = existing
		return nil
	})
	return &result, err
}

func (r *QueryAssetGrantRepository) Revoke(input models.QueryAssetGrant, revokedAt time.Time) (*models.QueryAssetGrant, error) {
	input.ID = uuid.New()
	input.SourceModule = models.QueryAssetGrantSourceAsset
	input.Permission = models.QueryAssetGrantPermission
	input.Effect = models.QueryAssetGrantEffectAllow
	input.RevokedAt = &revokedAt
	var result models.QueryAssetGrant
	err := r.db.Transaction(func(tx *gorm.DB) error {
		existing, err := lockQueryAssetGrant(tx, &input)
		if err != nil {
			return err
		}
		if !sameQueryAssetGrant(existing, input) {
			return ErrQueryAssetGrantConflict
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

func (r *QueryAssetGrantRepository) Allows(tenant, serviceID, membership uint, now time.Time) (bool, error) {
	var count int64
	err := r.db.Model(&models.QueryAssetGrant{}).
		Where("tenant_id = ? AND query_service_id = ? AND membership_id = ? AND permission = ? AND effect = ? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)",
			tenant, serviceID, membership, models.QueryAssetGrantPermission, models.QueryAssetGrantEffectAllow, now).
		Count(&count).Error
	return count > 0, err
}

func lockQueryAssetGrant(tx *gorm.DB, input *models.QueryAssetGrant) (models.QueryAssetGrant, error) {
	var existing models.QueryAssetGrant
	conflict := clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "source_module"}, {Name: "source_identity"}},
		DoNothing: true,
	}
	if err := tx.Clauses(conflict).Create(input).Error; err != nil {
		return existing, err
	}
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND source_module = ? AND source_identity = ?", input.TenantID, input.SourceModule, input.SourceIdentity).
		First(&existing).Error
	if err == nil && existing.ID == input.ID {
		return *input, nil
	}
	return existing, err
}

func sameQueryAssetGrant(existing, input models.QueryAssetGrant) bool {
	return existing.QueryServiceID == input.QueryServiceID &&
		existing.MembershipID == input.MembershipID &&
		existing.PrincipalID == input.PrincipalID &&
		existing.Permission == models.QueryAssetGrantPermission &&
		existing.Effect == models.QueryAssetGrantEffectAllow &&
		existing.ContractFingerprint == input.ContractFingerprint &&
		sameGrantTime(existing.ExpiresAt, input.ExpiresAt)
}

func sameGrantTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.UTC().Equal(right.UTC())
}
