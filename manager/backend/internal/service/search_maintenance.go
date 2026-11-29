package service

import (
	"context"
	"errors"
	"fmt"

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
