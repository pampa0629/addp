package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/addp/catalog/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Search candidates are held constant. Include visibility checks, result
// assembly and DB round trips, excluding provider latency and fixture setup.
func BenchmarkCatalogSearchPage(b *testing.B) {
	db := openCatalogServiceTestDB(b)
	pool, err := db.DB()
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Close()
	if err := db.Exec("CREATE UNIQUE INDEX catalog.current_source ON source_bindings (tenant_id, catalog_entry_id) WHERE is_current").Error; err != nil {
		b.Fatal(err)
	}
	benchmarkSearchPage(b, db)
}

func BenchmarkPostgresCatalogSearchPage(b *testing.B) {
	benchmarkSearchPage(b, openProjectionPostgresDB(b))
}

type searchPageMeter struct {
	logger.Interface
	calls   int
	elapsed time.Duration
	last    time.Duration
}

func (m *searchPageMeter) Trace(_ context.Context, begin time.Time, _ func() (string, int64), _ error) {
	m.calls++
	m.last = time.Since(begin)
	m.elapsed += m.last
}

func benchmarkSearchPage(b *testing.B, db *gorm.DB) {
	const size = 10000
	ids := make([]uuid.UUID, size)
	entries := make([]models.Entry, size)
	sources := make([]models.SourceBinding, size)
	now := time.Now().UTC()
	for i := range ids {
		id := uuid.New()
		ids[i] = id
		visibility := models.VisibilityInventory
		if i%10 == 0 {
			visibility = models.VisibilityTenant
		}
		entries[i] = models.Entry{ID: id, TenantID: 7, EntryStatus: models.EntryStatusActive, EntryType: models.EntryTypeDataItem,
			GovernanceStatus: models.GovernanceStatusCurated, Visibility: visibility, Version: 1}
		sources[i] = models.SourceBinding{ID: uuid.New(), TenantID: 7, CatalogEntryID: id, SourceModule: models.SourceModuleMeta, SourceType: models.SourceTypeDataItem,
			SourceIdentity: id.String(), SourceVersion: "00000000000000000001", SourceStatus: models.SourceStatusActive, IsCurrent: true,
			ObservedSnapshot: map[string]any{"name": "orders"}, BoundAt: now, ObservedAt: now}
	}
	if err := db.CreateInBatches(entries, 500).Error; err != nil {
		b.Fatal(err)
	}
	if err := db.CreateInBatches(sources, 500).Error; err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{100, 1000, size} {
		for _, step := range []int{10, 1} {
			b.Run(fmt.Sprintf("hits=%d/visible=%d", n, 100/step), func(b *testing.B) {
				meter := &searchPageMeter{Interface: logger.Discard}
				svc := NewEntryService(db.Session(&gorm.Session{Logger: meter}), nil, nil).WithSearch(&fakeCatalogSearchResolver{ids: ids[:n]})
				filter := EntryListFilter{Search: "orders", Page: 1, PageSize: 20}
				access := EntryAccess{Inventory: step == 1}
				b.ReportAllocs()
				var detail time.Duration
				for b.Loop() {
					got, err := svc.List(b.Context(), 7, access, filter)
					if err != nil || got.Total != int64(n/step) || len(got.Data) != min(n/step, filter.PageSize) {
						b.Fatalf("unexpected page %+v, %v", got, err)
					}
					for i, row := range got.Data {
						if row.ID != ids[i*step] {
							b.Fatalf("wrong rank %d: %v", i, row.ID)
						}
					}
					detail += meter.last
				}
				b.ReportMetric(float64(meter.calls)/float64(b.N), "queries/op")
				b.ReportMetric(float64(meter.elapsed-detail)/1e6/float64(b.N), "check-ms/op")
				b.ReportMetric(float64(detail)/1e6/float64(b.N), "summary-ms/op")
			})
		}
	}
}
