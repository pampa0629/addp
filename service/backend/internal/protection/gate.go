package protection

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/service/internal/models"
	"gorm.io/gorm"
)

var ErrRequired = errors.New("service data protection gate is required")

type Gate struct {
	store *projectionstore.Store
	reads *projectionstore.ReadRegistry
}

func NewGate(store *projectionstore.Store, db *gorm.DB, instance string) *Gate {
	return &Gate{store: store, reads: projectionstore.NewReadRegistry(db, models.ProtectionRead{}, instance)}
}

func (g *Gate) RecoverFinished(ctx context.Context) { g.reads.RecoverFinished(ctx) }

type PreparedQueryProtection struct {
	Apply         func(*plugin.QueryResult) error
	DerivedFields []string
}

func (g *Gate) BeginPreparedQuery(ctx context.Context, tenantID uint, enginePlugin plugin.EnginePlugin, prepared plugin.PreparedQuery, selection *dataprotection.QueryRoleSelection, tokenFields ...string) (*PreparedQueryProtection, func(), error) {
	end, err := g.begin(ctx, tenantID)
	if err != nil {
		return nil, nil, err
	}
	modelProvider, ok := enginePlugin.(plugin.EngineCatalogModelProvider)
	if !ok || prepared == nil {
		end()
		return nil, nil, fmt.Errorf("%w: query provider has no catalog model", ErrRequired)
	}
	protect, err := g.store.PrepareQueryProtection(ctx, int64(tenantID), modelProvider.EngineCatalogModel(), prepared, "service_execute", dataprotection.SubjectReference{}, selection, time.Now().UTC(), tokenFields...)
	if err != nil {
		end()
		return nil, nil, fmt.Errorf("%w: %w", ErrRequired, err)
	}
	apply := func(result *plugin.QueryResult) error {
		if selection != nil {
			if err := g.store.ValidateRoleChoices(ctx, int64(tenantID), selection, "service_execute", time.Now().UTC()); err != nil {
				return fmt.Errorf("%w: %w", ErrRequired, err)
			}
		}
		if err := protect.Apply(result); err != nil {
			return fmt.Errorf("%w: %w", ErrRequired, err)
		}
		return nil
	}
	return &PreparedQueryProtection{Apply: apply, DerivedFields: protect.DerivedFields}, end, nil
}

func (g *Gate) BeginCatalogPath(ctx context.Context, tenantID uint, enginePlugin plugin.EnginePlugin, path plugin.EngineCatalogPath) (func(), error) {
	return g.BeginCatalogPaths(ctx, tenantID, enginePlugin, []plugin.EngineCatalogPath{path})
}

func (g *Gate) BeginCatalogPaths(ctx context.Context, tenantID uint, enginePlugin plugin.EnginePlugin, paths []plugin.EngineCatalogPath) (func(), error) {
	end, err := g.begin(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	modelProvider, ok := enginePlugin.(plugin.EngineCatalogModelProvider)
	if !ok {
		end()
		return nil, fmt.Errorf("%w: source provider has no catalog model", ErrRequired)
	}
	targets := make([]dataprotection.ResourceReference, 0, len(paths))
	model := modelProvider.EngineCatalogModel()
	for _, path := range paths {
		target, err := dataprotection.DataItemTargetFromCatalogPath(model, path)
		if err != nil {
			end()
			return nil, fmt.Errorf("%w: %w", ErrRequired, err)
		}
		targets = append(targets, target)
	}
	if err := g.store.RequireUnmanaged(ctx, int64(tenantID), targets, time.Now().UTC()); err != nil {
		end()
		return nil, fmt.Errorf("%w: %w", ErrRequired, err)
	}
	return end, nil
}

func (g *Gate) BeginUnresolvedRead(ctx context.Context, tenantID uint) (func(), error) {
	end, err := g.begin(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if err := g.store.EnsureCurrent(ctx, int64(tenantID)); err != nil {
		end()
		return nil, fmt.Errorf("%w: %w", ErrRequired, err)
	}
	if g.store.HasManagedTargets(int64(tenantID)) {
		end()
		return nil, fmt.Errorf("%w: protected resource read set is unresolved", ErrRequired)
	}
	return end, nil
}

func (g *Gate) begin(ctx context.Context, tenantID uint) (func(), error) {
	if g == nil || g.store == nil || tenantID == 0 {
		return nil, ErrRequired
	}
	end, err := g.reads.Begin(ctx, int64(tenantID))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRequired, err)
	}
	return end, nil
}
