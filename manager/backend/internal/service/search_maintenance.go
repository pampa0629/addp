package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	platformsearch "github.com/addp/common/infra/search"
	"github.com/addp/common/infra/search/elasticsearch"
	"github.com/addp/manager/internal/config"
	"github.com/addp/manager/internal/repository"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type searchMaintenanceBackend interface {
	advance(context.Context, *repository.ContentIndexDeliveryRepository, *repository.SearchMaintenance) error
}

// RecoverSearchWrite locates a single lost Meilisearch receipt without
// resubmitting documents, changing the outlet or claiming delivery success.
func RecoverSearchWrite(ctx context.Context, db *gorm.DB, cfg *config.Config, tenant int64, id string) (int64, error) {
	parsed, err := uuid.Parse(id)
	if tenant <= 0 || err != nil || parsed == uuid.Nil || parsed.String() != id || cfg.Search.Provider != platformsearch.Meilisearch || cfg.Search.Endpoint == "" || cfg.SearchIndex == "" {
		return 0, errors.New("expected Meilisearch, a positive tenant ID and a canonical delivery UUID")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	repo := repository.NewContentIndexDeliveryRepository(db, cfg.SearchIndex)
	endpoint := config.SearchEndpointID(cfg.Search.BindingTarget())
	epoch, err := repo.JoinTarget(ctx, endpoint, true)
	if err != nil {
		return 0, err
	}
	op, err := repo.Get(ctx, tenant, id)
	if err != nil {
		return 0, err
	}
	if op.EndpointID != endpoint || op.TaskCorrelation != id || op.Kind != repository.IndexDeliveryWrite || op.Status != repository.IndexDeliveryUnknown || op.TaskUID != nil {
		return 0, repository.ErrContentIndexDeliveryConflict
	}
	writer := meiliContentWriter{newMeiliSearchMaintenance(cfg.Search).client, cfg.SearchIndex}
	receipt, err := writer.findReceipt(ctx, op, 1000000, 1000, true)
	if err != nil {
		return 0, fmt.Errorf("cannot prove unique receipt from complete task history: %w", err)
	}
	probe := *op
	probe.TaskUID = &receipt.uid
	probe.TaskEnqueuedAt = receipt.at.UTC().Format(time.RFC3339Nano)
	if status, err := writer.status(ctx, &probe); err != nil || status != repository.IndexDeliverySucceeded {
		return 0, repository.ErrContentIndexIsolated
	}
	if err := repo.RecoverWriteReceipt(ctx, epoch, op, receipt.uid, receipt.at); err != nil {
		return 0, err
	}
	return receipt.uid, nil
}

// MaintainSearch runs only from the offline deployment command. The API has no
// endpoint for full-index maintenance. Repeating its operation ID resumes it.
func MaintainSearch(ctx context.Context, db *gorm.DB, cfg *config.Config, action, id string) error {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id || parsed == uuid.Nil || (action != "clear" && action != "rebuild") {
		return errors.New("expected clear or rebuild and a canonical operation UUID")
	}
	if cfg.Search.Endpoint == "" || cfg.SearchIndex == "" {
		return ErrSearchDisabled
	}
	index := cfg.SearchIndex
	repo := repository.NewContentIndexDeliveryRepository(db, index)
	var backend searchMaintenanceBackend
	switch cfg.Search.Provider {
	case platformsearch.Meilisearch:
		backend = newMeiliSearchMaintenance(cfg.Search)
	case platformsearch.Elasticsearch:
		client, err := elasticsearch.New(cfg.Search.Endpoint, cfg.Search.User, cfg.Search.Secret)
		if err != nil {
			return err
		}
		backend = elasticSearchMaintenance{elasticProofIndex{client, index}}
	default:
		return fmt.Errorf("unsupported Manager search provider %q", cfg.Search.Provider)
	}
	endpoint := config.SearchEndpointID(cfg.Search.BindingTarget())
	for {
		op, err := repo.BeginSearchMaintenance(ctx, id, endpoint, action)
		if err != nil {
			return err
		}
		if op.Phase == "done" {
			return nil
		}
		if err := backend.advance(ctx, repo, op); err != nil {
			return err
		}
	}
}
