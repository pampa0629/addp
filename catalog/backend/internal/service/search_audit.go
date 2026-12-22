package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/addp/catalog/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type SearchAudit struct {
	TenantID         int64            `json:"tenant_id"`
	Expected         int              `json:"expected"`
	Indexed          int              `json:"indexed"`
	OutstandingTasks int64            `json:"outstanding_tasks"`
	Missing          auditDifferences `json:"missing"`
	Stale            auditDifferences `json:"stale"`
	Extra            auditDifferences `json:"extra"`
}

type auditDifferences struct {
	Count  int      `json:"count"`
	Sample []string `json:"sample_ids,omitempty"`
}

func (d *auditDifferences) add(id uuid.UUID) {
	d.Count++
	// Keep a deterministic sample, including when iterating unmatched IDs.
	const limit = 10
	key := id.String()
	pos, _ := slices.BinarySearch(d.Sample, key)
	if pos < limit {
		d.Sample = slices.Insert(d.Sample, pos, key)
		if len(d.Sample) > limit {
			d.Sample = d.Sample[:limit]
		}
	}
}

// AuditSearch compares a tenant's stored search documents to a read-only
// database snapshot. No database transaction is held during provider calls.
func AuditSearch(ctx context.Context, db *gorm.DB, index auditReader, tenantID int64) (*SearchAudit, error) {
	if tenantID <= 0 {
		return nil, errors.New("positive Catalog tenant ID required")
	}
	indexed, err := readIndexDigests(ctx, index, tenantID)
	if err != nil {
		return nil, err
	}
	report := SearchAudit{TenantID: tenantID, Indexed: len(indexed)}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.ProjectionTask{}).Where("tenant_id = ? AND projection IN ? AND status IN ?", tenantID,
			[]string{"search", "catalog_entries"}, []string{"pending", "processing"}).Count(&report.OutstandingTasks).Error; err != nil {
			return err
		}
		var entries []models.Entry
		return tx.Where("tenant_id = ? AND entry_status <> ?", tenantID, models.EntryStatusMerged).
			FindInBatches(&entries, auditPageSize, func(batch *gorm.DB, _ int) error {
				ids := make([]uuid.UUID, len(entries))
				for j, entry := range entries {
					ids[j] = entry.ID
				}
				facts, err := readSearchFacts(batch, tenantID, ids)
				if err != nil {
					return err
				}
				for _, entry := range entries {
					report.Expected++
					got, ok := indexed[entry.ID]
					if !ok {
						report.Missing.add(entry.ID)
						continue
					}
					want, err := json.Marshal(facts[entry.ID].document(entry))
					if err != nil {
						return err
					}
					if got != sha256.Sum256(want) {
						report.Stale.add(entry.ID)
					}
					delete(indexed, entry.ID)
				}
				return nil
			}).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("read Catalog projection snapshot: %w", err)
	}
	for id := range indexed {
		report.Extra.add(id)
	}
	return &report, nil
}

func readIndexDigests(ctx context.Context, index auditReader, tenantID int64) (map[uuid.UUID][sha256.Size]byte, error) {
	seen := make(map[uuid.UUID][sha256.Size]byte)
	var cursor auditCursor
	total := -1
	for {
		page, count, err := index.auditPage(ctx, tenantID, cursor)
		if err != nil {
			return nil, fmt.Errorf("read Catalog index at offset %d: %w", cursor.offset, err)
		}
		if total == -1 {
			total = count
		}
		if count != total || count < cursor.offset || len(page) != min(auditPageSize, count-cursor.offset) {
			return nil, fmt.Errorf("incomplete Catalog index scan (offset %d, received %d, total %d, initial %d)", cursor.offset, len(page), count, total)
		}
		for _, doc := range page {
			id, err := uuid.Parse(doc.ID)
			if err != nil || id == uuid.Nil || id.String() != doc.ID || doc.TenantID != tenantID {
				return nil, errors.New("unexpected Catalog document identity or tenant")
			}
			if _, ok := seen[id]; ok {
				return nil, errors.New("duplicate Catalog document during scan")
			}
			raw, err := json.Marshal(doc)
			if err != nil {
				return nil, err
			}
			seen[id] = sha256.Sum256(raw)
			cursor.after = doc.ID
		}
		cursor.offset += len(page)
		if cursor.offset == total {
			return seen, nil
		}
	}
}
