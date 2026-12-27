package repository

import (
	"context"
	"errors"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	commonrepo "github.com/addp/common/repository"
	"github.com/addp/system/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type APIConsumerRepository struct {
	db *gorm.DB
}

func NewAPIConsumerRepository(db *gorm.DB) *APIConsumerRepository {
	return &APIConsumerRepository{db: db}
}

func (r *APIConsumerRepository) Create(consumer *models.APIConsumer) error {
	return r.db.Omit("ServiceGrants").Create(consumer).Error
}

func (r *APIConsumerRepository) FindByIDAndTenant(id, tenantID uint) (*models.APIConsumer, error) {
	var consumer models.APIConsumer
	err := r.db.Preload("ServiceGrants").
		Preload("Credentials", "status = ?", "active").
		Where("id = ? AND tenant_id = ?", id, tenantID).
		First(&consumer).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &consumer, nil
}

func (r *APIConsumerRepository) FindByTenantID(tenantID uint) ([]models.APIConsumer, error) {
	var consumers []models.APIConsumer
	err := r.db.Preload("ServiceGrants").
		Where("tenant_id = ?", tenantID).
		Order("created_at DESC").
		Find(&consumers).Error
	return consumers, err
}

func (r *APIConsumerRepository) Update(consumer *models.APIConsumer) error {
	return r.db.Model(&models.APIConsumer{}).
		Where("id = ? AND tenant_id = ?", consumer.ID, consumer.TenantID).
		Updates(map[string]any{
			"name": consumer.Name, "description": consumer.Description,
			"rate_limit_per_minute": consumer.RateLimitPerMinute,
			"status":                consumer.Status, "updated_at": time.Now().UTC(),
		}).Error
}

func (r *APIConsumerRepository) Delete(id, tenantID uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Where("id = ? AND tenant_id = ?", id, tenantID).
			Delete(&models.APIConsumer{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return commonrepo.WrapDBError(gorm.ErrRecordNotFound)
		}
		return nil
	})
}

func (r *APIConsumerRepository) CreateCredential(credential *models.APIConsumerCredential) error {
	return r.db.Create(credential).Error
}

func (r *APIConsumerRepository) CreateCredentialWithAudit(
	ctx context.Context,
	credential *models.APIConsumerCredential,
	audit func(*gorm.DB) error,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(credential).Error; err != nil {
			return err
		}
		if audit != nil {
			return audit(tx)
		}
		return nil
	})
}

func (r *APIConsumerRepository) FindCredentials(consumerID uint) ([]models.APIConsumerCredential, error) {
	var credentials []models.APIConsumerCredential
	err := r.db.Where("api_consumer_id = ?", consumerID).
		Order("created_at DESC").Find(&credentials).Error
	return credentials, err
}

func (r *APIConsumerRepository) UpdateCredentialLastUsed(id uint) error {
	return r.db.Model(&models.APIConsumerCredential{}).
		Where("id = ?", id).
		Update("last_used_at", gorm.Expr("CURRENT_TIMESTAMP")).Error
}

func (r *APIConsumerRepository) RevokeCredential(consumerID, credentialID, revokedBy uint) error {
	return r.RevokeCredentialWithAudit(context.Background(), consumerID, credentialID, revokedBy, nil)
}

func (r *APIConsumerRepository) RevokeCredentialWithAudit(
	ctx context.Context,
	consumerID, credentialID, revokedBy uint,
	audit func(*gorm.DB, *models.APIConsumerCredential) error,
) error {
	now := time.Now().UTC()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var credential models.APIConsumerCredential
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND api_consumer_id = ? AND status = ?", credentialID, consumerID, "active").
			First(&credential).Error; err != nil {
			return commonrepo.WrapDBError(err)
		}
		if err := tx.Model(&models.APIConsumerCredential{}).
			Where("id = ? AND api_consumer_id = ? AND status = ?", credentialID, consumerID, "active").
			Updates(map[string]any{
				"status": "revoked", "revoked_at": now, "revoked_by_principal_id": revokedBy,
			}).Error; err != nil {
			return err
		}
		credential.Status = "revoked"
		credential.RevokedAt = &now
		credential.RevokedByPrincipalID = &revokedBy
		if audit != nil {
			return audit(tx, &credential)
		}
		return nil
	})
}

func (r *APIConsumerRepository) UpdateCredentialPolicyWithAudit(
	ctx context.Context,
	consumerID, credentialID uint,
	updates map[string]any,
	audit func(*gorm.DB, *models.APIConsumerCredential, *models.APIConsumerCredential) error,
) (*models.APIConsumerCredential, error) {
	var updated models.APIConsumerCredential
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var before models.APIConsumerCredential
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND api_consumer_id = ? AND status = ?", credentialID, consumerID, "active").
			First(&before).Error; err != nil {
			return commonrepo.WrapDBError(err)
		}
		if len(updates) > 0 {
			if err := tx.Model(&models.APIConsumerCredential{}).
				Where("id = ? AND api_consumer_id = ? AND status = ?", credentialID, consumerID, "active").
				Updates(updates).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("id = ?", credentialID).First(&updated).Error; err != nil {
			return err
		}
		if audit != nil {
			return audit(tx, &before, &updated)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (r *APIConsumerRepository) FindCredentialWithConsumer(
	keyHash string,
) (*models.APIConsumerCredential, *models.APIConsumer, error) {
	var credential models.APIConsumerCredential
	if err := r.db.Where("key_hash = ? AND status = ?", keyHash, "active").
		First(&credential).Error; err != nil {
		return nil, nil, commonrepo.WrapDBError(err)
	}
	var consumer models.APIConsumer
	if err := r.db.Preload("ServiceGrants").
		Where("id = ?", credential.APIConsumerID).First(&consumer).Error; err != nil {
		return nil, nil, commonrepo.WrapDBError(err)
	}
	return &credential, &consumer, nil
}

func (r *APIConsumerRepository) ServiceApplications(ctx context.Context, tenant uint, ref client.APIConsumerServiceReference) ([]client.ApplicationOption, error) {
	rows := make([]client.ApplicationOption, 0)
	err := r.db.WithContext(ctx).Table("system.api_consumers AS a").
		Select("a.id,a.name,a.status='active' AS active,g.id IS NOT NULL AS granted").
		Joins("LEFT JOIN system.api_consumer_service_grants AS g ON g.api_consumer_id=a.id AND g.service_type=? AND g.service_id=?", ref.ServiceType, ref.ServiceID).
		Where("a.tenant_id=? AND (a.status='active' OR g.id IS NOT NULL)", tenant).
		Order("a.name,a.id").Scan(&rows).Error
	return rows, err
}

func (r *APIConsumerRepository) SetApplicationGrant(ctx context.Context, tenant uint, ref client.APIConsumerServiceReference, id uint, allow bool) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var consumer models.APIConsumer
		q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id=? AND tenant_id=?", id, tenant)
		if allow {
			q = q.Where("status='active'")
		}
		if err := q.Take(&consumer).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return commonapi.ErrForbidden
			}
			return err
		}
		rule := models.APIConsumerServiceGrant{APIConsumerID: id, ServiceType: ref.ServiceType, ServiceID: ref.ServiceID}
		if allow {
			return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rule).Error
		}
		return tx.Where(&rule).Delete(&models.APIConsumerServiceGrant{}).Error
	})
}
