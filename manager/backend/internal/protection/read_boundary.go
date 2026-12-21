package protection

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/manager/internal/models"

	"gorm.io/gorm"
)

type ProjectionFreshener interface {
	EnsureCurrent(context.Context, int64) error
}

type ReadBoundary struct {
	store         ProjectionFreshener
	reads         *projectionstore.ReadRegistry
	waitForTenant func(context.Context, int64) error
}

func NewReadBoundary(store ProjectionFreshener, db *gorm.DB, instance string) *ReadBoundary {
	return &ReadBoundary{store: store, reads: projectionstore.NewReadRegistry(db, models.ProtectionRead{}, instance)}
}

// SetTenantWaiter connects the single background projection runner.
func (b *ReadBoundary) SetTenantWaiter(wait func(context.Context, int64) error) {
	b.waitForTenant = wait
}

func (b *ReadBoundary) BeginRead(ctx context.Context, tenantID int64) (func(), error) {
	if b == nil || b.store == nil || b.reads == nil || tenantID <= 0 {
		return nil, ErrRequired
	}
	end, err := b.beginRead(ctx, tenantID)
	if !errors.Is(err, projectionstore.ErrNotInitialized) || b.waitForTenant == nil {
		return end, err
	}
	// Do not hold the failed read across the acknowledgement barrier.
	waitCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if waitErr := b.waitForTenant(waitCtx, tenantID); waitErr != nil {
		return nil, errors.Join(err, waitErr)
	}
	return b.beginRead(ctx, tenantID)
}

func (b *ReadBoundary) beginRead(ctx context.Context, tenantID int64) (func(), error) {
	end, err := b.reads.Begin(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRequired, err)
	}
	if err := b.store.EnsureCurrent(ctx, tenantID); err != nil {
		end()
		return nil, fmt.Errorf("%w: %w", ErrRequired, err)
	}
	return end, nil
}

func (b *ReadBoundary) RequireDrained(ctx context.Context, tenantID int64) error {
	if b == nil {
		return ErrRequired
	}
	return b.reads.RequireDrained(ctx, tenantID)
}
func (b *ReadBoundary) RecoverFinished(ctx context.Context) { b.reads.RecoverFinished(ctx) }
