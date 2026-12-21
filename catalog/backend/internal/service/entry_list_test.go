package service

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/addp/catalog/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type fakeCatalogSearchResolver struct {
	ids    []uuid.UUID
	filter EntryListFilter
}

func (f *fakeCatalogSearchResolver) SearchCatalogEntries(_ context.Context, _ int64, _ EntryAccess, filter EntryListFilter) ([]uuid.UUID, error) {
	f.filter = filter
	return f.ids, nil
}

func TestEntryListUsesSearchProjectionOrderAndStillReadsAuthoritativeFacts(t *testing.T) {
	db := openCatalogServiceTestDB(t)
	first, _ := createEditableCatalogEntry(t, db, 7)
	second, _ := createEditableCatalogEntry(t, db, 7)
	search := &fakeCatalogSearchResolver{ids: []uuid.UUID{second.ID, first.ID}}
	result, err := NewEntryService(db, nil, nil).WithSearch(search).List(context.Background(), 7, EntryAccess{Inventory: true}, EntryListFilter{
		View: EntryViewInventory, Search: "orders", GovernanceStatus: "discovered", Page: 1, PageSize: 20,
	})
	if err != nil {
		t.Fatalf("list entries: %v", err)
	}
	if len(result.Data) != 2 || result.Data[0].ID != second.ID || result.Data[1].ID != first.ID || result.Total != 2 {
		t.Fatalf("result = %#v", result)
	}
	if search.filter.Search != "orders" || search.filter.GovernanceStatus != "discovered" {
		t.Fatalf("search filter = %#v", search.filter)
	}
}

func TestEntryListDoesNotFallbackToDatabaseLikeSearch(t *testing.T) {
	db := openCatalogServiceTestDB(t)
	createEditableCatalogEntry(t, db, 7)
	_, err := NewEntryService(db, nil, nil).List(context.Background(), 7, EntryAccess{Inventory: true}, EntryListFilter{
		View: EntryViewInventory, Search: "orders", Page: 1, PageSize: 20,
	})
	if !errors.Is(err, ErrSearchUnavailable) {
		t.Fatalf("error = %v, want search unavailable", err)
	}
}

func TestEntryListRejectsInvalidCoverageGapCombinations(t *testing.T) {
	tests := []EntryListFilter{
		{View: EntryViewInventory, CoverageDimension: CoverageDimensionAccountableDepartment, Page: 1, PageSize: 20},
		{View: EntryViewInventory, CoverageState: CoverageStateMissing, Page: 1, PageSize: 20},
		{View: EntryViewGovernance, CoverageDimension: CoverageDimensionAccountableDepartment, CoverageState: CoverageStateMissing, Page: 1, PageSize: 20},
		{View: EntryViewInventory, CoverageDimension: "unknown", CoverageState: CoverageStateMissing, Page: 1, PageSize: 20},
		{View: EntryViewInventory, CoverageDimension: "accountability", CoverageState: CoverageStateMissing, Page: 1, PageSize: 20},
		{View: EntryViewInventory, Search: "orders", CoverageDimension: CoverageDimensionAccountableDepartment, CoverageState: CoverageStateMissing, Page: 1, PageSize: 20},
	}
	service := NewEntryService(nil, nil, nil)
	for _, filter := range tests {
		if _, err := service.List(context.Background(), 7, EntryAccess{Inventory: true}, filter); !errors.Is(err, ErrInvalidPage) {
			t.Fatalf("List(%#v) error = %v, want invalid page", filter, err)
		}
	}
}

func TestEntryListAcceptsDataApplicationType(t *testing.T) {
	db := openCatalogServiceTestDB(t)
	entry, _ := createEditableCatalogEntry(t, db, 7)
	if err := db.Model(&models.Entry{}).Where("id = ?", entry.ID).Update("entry_type", models.EntryTypeDataApplication).Error; err != nil {
		t.Fatal(err)
	}
	result, err := NewEntryService(db, nil, nil).List(context.Background(), 7, EntryAccess{Inventory: true}, EntryListFilter{
		View: EntryViewInventory, EntryType: models.EntryTypeDataApplication, Page: 1, PageSize: 20,
	})
	if err != nil {
		t.Fatalf("list Data Application entries: %v", err)
	}
	if result.Total != 1 || len(result.Data) != 1 || result.Data[0].ID != entry.ID {
		t.Fatalf("Data Application result = %#v", result)
	}
}

func TestEntryListPaginatesOnlyCurrentVisibleSearchMatches(t *testing.T) {
	exerciseVisibleSearchPage(t, openCatalogServiceTestDB(t))
}

func exerciseVisibleSearchPage(t *testing.T, db *gorm.DB) {
	t.Helper()
	add := func(tenant int64, visibility string) uuid.UUID {
		t.Helper()
		entry, _ := createEditableCatalogEntry(t, db, tenant)
		if err := db.Model(&models.Entry{}).Where("id = ?", entry.ID).Updates(map[string]any{
			"governance_status": models.GovernanceStatusCurated, "visibility": visibility,
		}).Error; err != nil {
			t.Fatal(err)
		}
		return entry.ID
	}
	first := add(7, models.VisibilityTenant)
	second := add(7, models.VisibilityTenant)
	third := add(7, models.VisibilityTenant)
	foreign := add(8, models.VisibilityTenant)
	restricted := add(7, models.VisibilityDepartment)
	missing := add(7, models.VisibilityTenant)
	if err := db.Model(&models.SourceBinding{}).Where("catalog_entry_id = ?", missing).Update("source_status", models.SourceStatusMissing).Error; err != nil {
		t.Fatal(err)
	}
	// Fill the first batch with just two identities. The first page spans
	// batches after revocation, while page two always skips the first batch.
	ids := slices.Repeat([]uuid.UUID{restricted, second}, searchVisibilityBatchSize/2)
	ids = append(ids, slices.Repeat([]uuid.UUID{second}, searchVisibilityBatchSize)...)
	ids = append(ids, first, first, second)
	for len(ids) < 3*searchVisibilityBatchSize {
		ids = append(ids, uuid.New())
	}
	// Count-only batches still have to enforce tenant, source and access filters.
	ids = append(ids, foreign, missing, restricted, third, third)
	search := &fakeCatalogSearchResolver{ids: ids}
	svc := NewEntryService(db, nil, nil).WithSearch(search)
	filter := EntryListFilter{Search: "orders", PageSize: 2, SourceStatus: models.SourceStatusActive}
	check := func(page int, total int64, want ...uuid.UUID) {
		t.Helper()
		filter.Page = page
		got, err := svc.List(t.Context(), 7, EntryAccess{DepartmentIDs: []int64{15}}, filter)
		if err != nil {
			t.Fatal(err)
		}
		if got.Data == nil || got.Total != total || got.TotalPages != totalPages(total, 2) || got.Page != page || len(got.Data) != len(want) {
			t.Fatalf("page %d got %d rows total=%d pages=%d, want %d rows total=%d", page, len(got.Data), got.Total, got.TotalPages, len(want), total)
		}
		for i, id := range want {
			if got.Data[i].ID != id {
				t.Fatalf("page %d position %d = %s, want %s", page, i, got.Data[i].ID, id)
			}
		}
	}
	department := models.Responsibility{
		ID: uuid.New(), TenantID: 7, CatalogEntryID: restricted, Role: models.ResponsibilityRoleAccountableDepartment,
		SubjectType: models.ResponsibilitySubjectDepartment, SubjectID: 15, Status: models.ResponsibilityStatusActive,
		ObservedSnapshot: map[string]any{"name": "Sales"}, VerifiedAt: time.Now().UTC(),
	}
	if err := db.Create(&department).Error; err != nil {
		t.Fatal(err)
	}
	check(1, 4, restricted, second)
	check(2, 4, first, third)
	if err := db.Model(&department).Update("status", models.ResponsibilityStatusNeedsTransfer).Error; err != nil {
		t.Fatal(err)
	}
	check(1, 3, second, first)
	check(2, 3, third)
	check(3, 3)
	check(math.MaxInt, 3)
	filter.SourceIdentity = "fingerprint-" + third.String()
	check(1, 1, third)
	filter.SourceIdentity = ""
	if err := db.Model(&models.Entry{}).Where("id IN ?", []uuid.UUID{first, second, third}).Update("visibility", models.VisibilityInventory).Error; err != nil {
		t.Fatal(err)
	}
	check(1, 0)
}
