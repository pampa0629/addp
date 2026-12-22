package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/addp/catalog/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Exclude fixture creation and provider HTTP. Include the document digest,
// projection reads and diff. Real Meilisearch requests are counted in T2.
func BenchmarkCatalogSearchAudit(b *testing.B) {
	for _, size := range []int{1000, 10000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			db := openCatalogServiceTestDB(b)
			pool, err := db.DB()
			if err != nil {
				b.Fatal(err)
			}
			defer pool.Close()
			if err := db.Exec("CREATE UNIQUE INDEX catalog.current_source ON source_bindings (tenant_id,catalog_entry_id) WHERE is_current").Error; err != nil {
				b.Fatal(err)
			}
			entries := make([]models.Entry, size)
			sources := make([]models.SourceBinding, size)
			docs := make(auditDocuments, size)
			now := time.Now().UTC()
			for j := range entries {
				id := uuid.New()
				entries[j] = models.Entry{ID: id, TenantID: 7, EntryStatus: models.EntryStatusActive, EntryType: models.EntryTypeDataItem, Visibility: models.VisibilityInventory, GovernanceStatus: models.GovernanceStatusDiscovered, Version: 1, UpdatedAt: now}
				sources[j] = models.SourceBinding{ID: uuid.New(), TenantID: 7, CatalogEntryID: id, SourceModule: models.SourceModuleMeta, SourceType: models.SourceTypeDataItem, SourceIdentity: id.String(), SourceStatus: models.SourceStatusActive, IsCurrent: true, ObservedSnapshot: map[string]any{"name": "orders"}, ObservedAt: now, BoundAt: now}
				docs[j] = *(&searchFacts{source: sources[j]}).document(entries[j])
			}
			if err := db.CreateInBatches(entries, 500).Error; err != nil {
				b.Fatal(err)
			}
			if err := db.CreateInBatches(sources, 500).Error; err != nil {
				b.Fatal(err)
			}
			meter := &searchPageMeter{Interface: logger.Discard}
			db = db.Session(&gorm.Session{Logger: meter})
			b.ReportAllocs()
			for b.Loop() {
				report, err := AuditSearch(b.Context(), db, docs, 7)
				if err != nil || report.Expected != size || report.Indexed != size || report.Missing.Count+report.Stale.Count+report.Extra.Count != 0 {
					b.Fatalf("report %+v, err %v", report, err)
				}
			}
			b.ReportMetric(float64(meter.calls)/float64(b.N), "SQL/op")
		})
	}
}
