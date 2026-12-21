package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/manager/internal/dataprofile"
	"github.com/addp/manager/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Bound each statement (eight values per field), never the profile or transaction.
const profileBatchSize = 256

type DataProfileRepository struct {
	db *gorm.DB
}

func NewDataProfileRepository(db *gorm.DB) *DataProfileRepository {
	return &DataProfileRepository{db: db}
}

func (r *DataProfileRepository) GetCurrent(
	ctx context.Context,
	tenantID uint,
	itemFingerprint string,
	mode string,
	configHash string,
) (*models.DataProfile, *dataprofile.Profile, error) {
	var state models.DataProfile
	err := r.db.WithContext(ctx).
		Where(
			"tenant_id = ? AND item_fingerprint = ? AND profile_mode = ? AND profile_config_hash = ?",
			tenantID,
			itemFingerprint,
			mode,
			configHash,
		).
		Preload("Fields", func(db *gorm.DB) *gorm.DB {
			return db.Order("position ASC")
		}).
		First(&state).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}

	profile, err := decodeStoredProfile(&state)
	if err != nil {
		return nil, nil, err
	}
	return &state, profile, nil
}

func (r *DataProfileRepository) ReplaceCurrent(
	ctx context.Context,
	tx *gorm.DB,
	state *models.DataProfile,
	profile dataprofile.Profile,
) error {
	if state == nil || tx == nil {
		return errors.New("data profile state and protection transaction are required")
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return errors.New("data profile write requires an active protection transaction")
	}
	observations, err := json.Marshal(profile.Observations)
	if err != nil {
		return fmt.Errorf("marshal profile observations: %w", err)
	}
	state.Observations = observations
	dataScope, err := json.Marshal(profile.DataScope)
	if err != nil {
		return fmt.Errorf("marshal profile data scope: %w", err)
	}
	state.DataScope = dataScope
	state.SchemaVersion = profile.SchemaVersion
	state.ProfileMode = profile.Mode
	state.SampleMethod = profile.SampleMethod
	state.SampleSize = profile.SampleSize
	state.RowsScanned = profile.RowsScanned
	state.RowCount = profile.RowCount
	state.RowCountExact = profile.RowCountExact
	state.FieldCount = profile.FieldCount
	state.Truncated = profile.Truncated
	state.Partial = profile.Partial
	state.ProfiledAt = profile.ProfiledAt

	return tx.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if lease, ok := commonExecution.LeaseFromContext(ctx); ok {
			if err := commonExecution.UpdateWithLease(ctx, tx, lease, map[string]interface{}{}); err != nil {
				return err
			}
		}
		var current models.DataProfile
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(
				"tenant_id = ? AND item_fingerprint = ? AND profile_mode = ? AND profile_config_hash = ?",
				state.TenantID,
				state.ItemFingerprint,
				state.ProfileMode,
				state.ProfileConfigHash,
			).
			First(&current).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if err := tx.Omit("Fields").Create(state).Error; err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			state.ID = current.ID
			state.CreatedAt = current.CreatedAt
			if err := tx.Omit("Fields").Save(state).Error; err != nil {
				return err
			}
		}

		if err := tx.Where("profile_id = ?", state.ID).Delete(&models.DataProfileField{}).Error; err != nil {
			return err
		}
		fields := make([]models.DataProfileField, 0, min(profileBatchSize, len(profile.Fields)))
		for position, field := range profile.Fields {
			payload, err := json.Marshal(field)
			if err != nil {
				return fmt.Errorf("marshal profile field %q: %w", field.Name, err)
			}
			fields = append(fields, models.DataProfileField{
				ProfileID: state.ID,
				Position:  position,
				Name:      field.Name,
				Type:      string(field.Type),
				Status:    field.Status,
				Profile:   payload,
			})
			if len(fields) == profileBatchSize || position+1 == len(profile.Fields) {
				if err := tx.Create(&fields).Error; err != nil {
					return err
				}
				fields = fields[:0]
			}
		}
		return nil
	})
}

// DeleteByItemFingerprints removes every cached profile for projection-change
// targets. The caller supplies the transaction that also owns the projection
// rows and checkpoint.
func (r *DataProfileRepository) DeleteByItemFingerprints(
	ctx context.Context,
	tx *gorm.DB,
	tenantID int64,
	itemFingerprints []string,
) error {
	if r == nil || tx == nil || tenantID <= 0 || len(itemFingerprints) == 0 {
		return errors.New("data profile cleanup requires transaction, tenant and item fingerprints")
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return errors.New("data profile cleanup requires an active protection transaction")
	}
	tx = tx.WithContext(ctx)
	for keys := range slices.Chunk(itemFingerprints, profileBatchSize) {
		var profileIDs []uint
		if err := tx.Model(&models.DataProfile{}).
			Where("tenant_id = ? AND item_fingerprint IN ?", tenantID, keys).
			Pluck("id", &profileIDs).Error; err != nil {
			return err
		}
		// One fingerprint can match multiple profile configurations.
		for ids := range slices.Chunk(profileIDs, profileBatchSize) {
			if err := tx.Where("profile_id IN ?", ids).Delete(&models.DataProfileField{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id IN ?", ids).Delete(&models.DataProfile{}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func decodeStoredProfile(state *models.DataProfile) (*dataprofile.Profile, error) {
	profile := &dataprofile.Profile{
		SchemaVersion: state.SchemaVersion,
		Mode:          state.ProfileMode,
		SampleMethod:  state.SampleMethod,
		SampleSize:    state.SampleSize,
		RowsScanned:   state.RowsScanned,
		RowCount:      state.RowCount,
		RowCountExact: state.RowCountExact,
		FieldCount:    state.FieldCount,
		Truncated:     state.Truncated,
		Partial:       state.Partial,
		ProfiledAt:    state.ProfiledAt,
		Fields:        make([]dataprofile.FieldProfile, 0, len(state.Fields)),
	}
	if err := json.Unmarshal(state.DataScope, &profile.DataScope); err != nil {
		return nil, fmt.Errorf("decode profile data scope: %w", err)
	}
	if len(state.Observations) > 0 {
		if err := json.Unmarshal(state.Observations, &profile.Observations); err != nil {
			return nil, fmt.Errorf("decode profile observations: %w", err)
		}
	}
	for _, stored := range state.Fields {
		var field dataprofile.FieldProfile
		if err := json.Unmarshal(stored.Profile, &field); err != nil {
			return nil, fmt.Errorf("decode profile field %q: %w", stored.Name, err)
		}
		profile.Fields = append(profile.Fields, field)
	}
	return profile, nil
}
