package projectionstore

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ProtectionRead is persisted in each owner's own schema, before consulting
// its current projection. No lease or elapsed time proves the output has ended.
type ProtectionRead struct {
	ReadID            string    `gorm:"primaryKey;size:36"`
	TenantID          int64     `gorm:"not null;index:idx_protection_reads_tenant"`
	ProcessInstanceID string    `gorm:"size:100;not null"`
	StartedAt         time.Time `gorm:"not null"`
}

type ReadRegistry struct {
	db              *gorm.DB
	instance, table string
	// Only entries whose local output is finished are eligible for retry.
	finished sync.Map
}

func NewReadRegistry(db *gorm.DB, table interface{ TableName() string }, instance string) *ReadRegistry {
	return &ReadRegistry{db: db, table: table.TableName(), instance: instance}
}

func (b *ReadRegistry) Begin(ctx context.Context, tenantID int64) (func(), error) {
	if b == nil || b.db == nil || b.instance == "" || b.table == "" || tenantID <= 0 {
		return nil, errors.New("protection read registry unavailable")
	}
	row := ProtectionRead{ReadID: uuid.NewString(), TenantID: tenantID, ProcessInstanceID: b.instance, StartedAt: time.Now().UTC()}
	inserted := false
	err := b.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table(b.table).Create(&row).Error; err != nil {
			return err
		}
		inserted = true
		return nil
	})
	if err != nil {
		// Commit can lose its reply. No output has started in that case.
		if inserted {
			b.finished.Store(row.ReadID, tenantID)
		}
		return nil, fmt.Errorf("register protection read: %w", err)
	}
	end := sync.OnceFunc(func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := b.release(releaseCtx, row.ReadID, tenantID); err != nil {
			b.finished.Store(row.ReadID, tenantID)
			slog.Warn("读取结束登记待释放", "read_id", row.ReadID, "instance_id", b.instance)
		}
	})
	return end, nil
}

func (b *ReadRegistry) release(ctx context.Context, id string, tenant int64) error {
	return b.db.WithContext(ctx).Table(b.table).Where("read_id = ? AND tenant_id = ? AND process_instance_id = ?", id, tenant, b.instance).Delete(&ProtectionRead{}).Error
}

func (b *ReadRegistry) RecoverFinished(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.RetryFinished(ctx)
		}
	}
}

func (b *ReadRegistry) RetryFinished(ctx context.Context) {
	b.finished.Range(func(key, value any) bool {
		if err := b.release(ctx, key.(string), value.(int64)); err != nil {
			return false
		}
		b.finished.Delete(key)
		return true
	})
}

func (b *ReadRegistry) RequireDrained(ctx context.Context, tenantID int64) error {
	if b == nil || b.db == nil || b.table == "" || tenantID <= 0 {
		return errors.New("protection read registry unavailable")
	}
	var active int
	if err := b.db.WithContext(ctx).Table(b.table).Select("1").Where("tenant_id = ?", tenantID).Limit(1).Find(&active).Error; err != nil {
		return fmt.Errorf("check active protection reads: %w", err)
	}
	if active != 0 {
		return errors.New("protection reads are still active")
	}
	return nil
}
