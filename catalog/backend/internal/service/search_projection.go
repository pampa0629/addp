package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/addp/catalog/internal/models"
	"github.com/addp/common/infra/database"
	platformsearch "github.com/addp/common/infra/search"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const projectionLeaseTimeout = 5 * time.Minute

type CatalogSearchDocument struct {
	ID                      string   `json:"id"`
	TenantID                int64    `json:"tenant_id"`
	EntryStatus             string   `json:"entry_status"`
	EntryType               string   `json:"entry_type"`
	BusinessName            string   `json:"business_name"`
	BusinessDescription     string   `json:"business_description"`
	SourceName              string   `json:"source_name"`
	SourceIdentity          string   `json:"source_identity"`
	SourceStatus            string   `json:"source_status"`
	SourceEngineID          int64    `json:"source_engine_id,omitempty"`
	GovernanceStatus        string   `json:"governance_status"`
	Visibility              string   `json:"visibility"`
	PrimaryDomainID         string   `json:"primary_domain_id,omitempty"`
	DomainNames             []string `json:"domain_names"`
	GlossaryNames           []string `json:"glossary_names"`
	ResponsibilityNames     []string `json:"responsibility_names"`
	AccountableDepartmentID string   `json:"accountable_department_id,omitempty"`
	ComponentNames          []string `json:"component_names"`
	UpdatedAt               string   `json:"updated_at"`
}

type CatalogSearchProjection interface {
	Upsert(context.Context, CatalogSearchDocument) error
	Delete(context.Context, string) error
}

// Fetch only identities. A single request covers the default Meilisearch
// result window, and larger indexes still use the provider cursor.
const catalogSearchBatchSize = 2000

type CatalogSearchResolver interface {
	// Return ranked candidate identities. Only the database can determine
	// visible totals and the requested page.
	SearchCatalogEntries(context.Context, int64, EntryAccess, EntryListFilter) ([]uuid.UUID, error)
}

type CatalogSearchIndex interface {
	auditReader
	CatalogSearchProjection
	CatalogSearchResolver
	Health(context.Context) error
}

func OpenCatalogSearchIndex(name string) (CatalogSearchIndex, error) {
	conn, err := platformsearch.FromEnvironment("catalog")
	if err != nil {
		return nil, err
	}
	if conn.Provider == platformsearch.Elasticsearch {
		if conn.User == "" || conn.Secret == "" {
			return nil, fmt.Errorf("Catalog Elasticsearch runtime credentials required")
		}
		return NewElasticsearchCatalogIndex(conn.Endpoint, conn.User, conn.Secret, name)
	}
	if conn.Secret == "" {
		return nil, fmt.Errorf("Catalog Meilisearch runtime key required")
	}
	return NewMeilisearchCatalogIndex(conn.Endpoint, conn.Secret, name)
}

var catalogSearchTextFields = []string{
	"business_name", "business_description", "source_name", "source_identity", "domain_names",
	"glossary_names", "responsibility_names", "component_names",
}

var catalogGovernanceSearchStatuses = []string{"curated", "certified", "deprecated"}

type catalogSearchFacet struct {
	field string
	value any
}

func catalogSearchFacets(filter EntryListFilter) []catalogSearchFacet {
	facets := make([]catalogSearchFacet, 0, 7)
	for _, facet := range []catalogSearchFacet{
		{"entry_type", filter.EntryType}, {"source_status", filter.SourceStatus},
		{"governance_status", filter.GovernanceStatus}, {"visibility", filter.Visibility},
	} {
		if facet.value != "" {
			facets = append(facets, facet)
		}
	}
	if filter.PrimaryDomainID > 0 {
		facets = append(facets, catalogSearchFacet{"primary_domain_id", strconv.FormatInt(filter.PrimaryDomainID, 10)})
	}
	if filter.DepartmentID > 0 {
		facets = append(facets, catalogSearchFacet{"accountable_department_id", strconv.FormatInt(filter.DepartmentID, 10)})
	}
	if filter.SourceEngineID > 0 {
		facets = append(facets, catalogSearchFacet{"source_engine_id", filter.SourceEngineID})
	}
	return facets
}

type ProjectionWorker struct {
	db       *gorm.DB
	index    CatalogSearchProjection
	interval time.Duration
}

func isCatalogSearchProjection(projection string) bool {
	return projection == "search" || projection == "catalog_entries"
}

func NewProjectionWorker(db *gorm.DB, index CatalogSearchProjection, interval time.Duration) *ProjectionWorker {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	return &ProjectionWorker{db: db, index: index, interval: interval}
}

func (w *ProjectionWorker) Start(ctx context.Context) {
	if w == nil || w.db == nil || w.index == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		for {
			if err := w.drain(ctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("Catalog search projection failed: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// Drain successful claims without a polling delay. Pause on an empty queue
// or an error so a failing index cannot cause a tight retry loop.
func (w *ProjectionWorker) drain(ctx context.Context) error {
	for ctx.Err() == nil {
		processed, err := w.processNext(ctx)
		if err != nil || !processed {
			return err
		}
	}
	return ctx.Err()
}

func (w *ProjectionWorker) ProcessNext(ctx context.Context) error {
	_, err := w.processNext(ctx)
	return err
}

func (w *ProjectionWorker) processNext(ctx context.Context) (bool, error) {
	if w == nil || w.db == nil || w.index == nil {
		return false, errors.New("Catalog projection worker is unavailable")
	}
	task, err := w.claimNext(ctx)
	if err != nil || task == nil {
		return false, err
	}
	document, deleteDocument, builtVersion, err := task.buildSearchDocument(w.db.WithContext(ctx))
	if err == nil {
		if deleteDocument {
			err = w.index.Delete(ctx, task.CatalogEntryID.String())
		} else {
			err = w.index.Upsert(ctx, *document)
		}
	}
	if err != nil {
		if releaseErr := w.releaseFailed(ctx, task.ProjectionTask); releaseErr != nil {
			return true, fmt.Errorf("project Catalog entry: %v; release task: %w", err, releaseErr)
		}
		return true, fmt.Errorf("project Catalog entry %s: %w", task.CatalogEntryID, err)
	}
	return true, w.completeTask(ctx, *task, builtVersion, deleteDocument)
}

type projectionClaim struct {
	models.ProjectionTask
	pendingIDs          []int64
	responsibilityNames []string // nil when the entry had no responsibilities
}

func claimedProjection(db *gorm.DB, task models.ProjectionTask) *gorm.DB {
	// A reclaimed task retains its ID but has a different lease timestamp.
	return db.Model(&models.ProjectionTask{}).Where("id = ? AND status = ? AND updated_at = ?", task.ID, "processing", task.UpdatedAt)
}

func (w *ProjectionWorker) completeTask(ctx context.Context, task projectionClaim, builtVersion int64, deleteDocument bool) error {
	return w.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var entry models.Entry
		err := tx.Select("id", "version", "entry_status").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", task.TenantID, task.CatalogEntryID).First(&entry).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("lock Catalog entry after projection: %w", err)
		}
		completed := claimedProjection(tx, task.ProjectionTask).Delete(&models.ProjectionTask{})
		if completed.Error != nil {
			return fmt.Errorf("complete Catalog projection task: %w", completed.Error)
		}
		merged := entry.EntryStatus == models.EntryStatusMerged
		if err == nil && (completed.RowsAffected == 0 || entry.Version != builtVersion || deleteDocument != merged) {
			// The external write may have landed after a newer worker's write.
			// Leave any replacement claim intact and schedule a fresh projection.
			return enqueueProjection(tx, task.TenantID, task.CatalogEntryID)
		}
		// A rename changes search terms without changing the business version.
		// Check under the entry lock so a late write cannot undo a newer one.
		if err == nil && task.responsibilityNames != nil {
			rows, err := readSearchResponsibilities(tx.Where("tenant_id = ? AND catalog_entry_id = ?", task.TenantID, task.CatalogEntryID))
			if err != nil {
				return err
			}
			names, _ := searchResponsibilityFields(rows)
			if !slices.Equal(names, task.responsibilityNames) {
				return enqueueProjection(tx, task.TenantID, task.CatalogEntryID)
			}
		}
		if completed.RowsAffected != 0 && len(task.pendingIDs) != 0 {
			if err := tx.Where("id IN ? AND status = ?", task.pendingIDs, "pending").Delete(&models.ProjectionTask{}).Error; err != nil {
				return fmt.Errorf("coalesce Catalog projection tasks: %w", err)
			}
		}
		return nil
	})
}

func (w *ProjectionWorker) claimNext(ctx context.Context) (*projectionClaim, error) {
	var claimed *projectionClaim
	err := w.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		if err := tx.Model(&models.ProjectionTask{}).Where(
			"status = ? AND updated_at < ?", "processing", now.Add(-projectionLeaseTimeout),
		).Updates(map[string]interface{}{"status": "pending", "available_at": now, "updated_at": now}).Error; err != nil {
			return fmt.Errorf("recover stale Catalog projection tasks: %w", err)
		}
		var task models.ProjectionTask
		query := tx.Where("status = ? AND available_at <= ?", "pending", now)
		found, err := database.LockFirstQueued(query, database.QueueOrder[int64, int64]{Key: "id"}, &task)
		if err != nil {
			return fmt.Errorf("claim Catalog projection task: %w", err)
		}
		if !found {
			return nil
		}
		// Keep the lease comparable after database timestamp rounding.
		lease := now.Truncate(time.Millisecond)
		if err := tx.Model(&task).Updates(map[string]interface{}{"status": "processing", "updated_at": lease}).Error; err != nil {
			return fmt.Errorf("mark Catalog projection task processing: %w", err)
		}
		task.Status = "processing"
		task.UpdatedAt = lease
		claimed = &projectionClaim{ProjectionTask: task}
		// Only fold work already visible before the document is built. Related
		// facts can queue another refresh without changing the entry version.
		if isCatalogSearchProjection(task.Projection) {
			if err := tx.Model(&models.ProjectionTask{}).Where(
				"tenant_id = ? AND catalog_entry_id = ? AND status = ? AND projection IN ? AND available_at <= ?",
				task.TenantID, task.CatalogEntryID, "pending", []string{"search", "catalog_entries"}, now,
			).Order("id").Limit(256).Pluck("id", &claimed.pendingIDs).Error; err != nil {
				return fmt.Errorf("list pending Catalog projections: %w", err)
			}
		}
		return nil
	})
	return claimed, err
}

func (w *ProjectionWorker) releaseFailed(ctx context.Context, task models.ProjectionTask) error {
	attempt := task.AttemptCount + 1
	delay := time.Duration(1<<min(attempt, 8)) * time.Second
	return claimedProjection(w.db.WithContext(ctx), task).Updates(map[string]interface{}{
		"status": "pending", "attempt_count": attempt, "available_at": time.Now().UTC().Add(delay),
	}).Error
}

func (task *projectionClaim) buildSearchDocument(db *gorm.DB) (*CatalogSearchDocument, bool, int64, error) {
	tenantID, entryID := task.TenantID, task.CatalogEntryID
	var entry models.Entry
	if err := db.Where("tenant_id = ? AND id = ?", tenantID, entryID).First(&entry).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, true, 0, nil
		}
		return nil, false, 0, fmt.Errorf("read Catalog entry for projection: %w", err)
	}
	if entry.EntryStatus == models.EntryStatusMerged {
		return nil, true, entry.Version, nil
	}
	facts, err := readSearchFacts(db, tenantID, []uuid.UUID{entryID})
	if err != nil {
		return nil, false, entry.Version, err
	}
	data := facts[entryID]
	document := data.document(entry)
	if len(data.responsibilities) > 0 {
		task.responsibilityNames = document.ResponsibilityNames
	}
	return document, false, entry.Version, nil
}

type searchFacts struct {
	source           models.SourceBinding
	links            []models.SemanticAssociation
	responsibilities []models.Responsibility
	components       []models.Component
}

// The worker and the read-only audit use the same inputs and document builder.
// Read each relation once per batch, even for entries with many components.
func readSearchFacts(db *gorm.DB, tenantID int64, ids []uuid.UUID) (map[uuid.UUID]*searchFacts, error) {
	facts := make(map[uuid.UUID]*searchFacts, len(ids))
	scope := func() *gorm.DB {
		return db.Where("tenant_id = ? AND catalog_entry_id IN ?", tenantID, ids)
	}
	var sources []models.SourceBinding
	if err := scope().Select("catalog_entry_id", "source_module", "source_identity", "source_status", "observed_snapshot").
		Where("is_current = ?", true).Find(&sources).Error; err != nil {
		return nil, fmt.Errorf("read Catalog sources for projection: %w", err)
	}
	for _, source := range sources {
		if facts[source.CatalogEntryID] != nil {
			return nil, errors.New("multiple current Catalog sources for projection")
		}
		facts[source.CatalogEntryID] = &searchFacts{source: source}
	}
	if len(facts) != len(ids) {
		return nil, fmt.Errorf("read Catalog source for projection: %w", gorm.ErrRecordNotFound)
	}
	var links []models.SemanticAssociation
	if err := scope().Select("catalog_entry_id", "semantic_type", "semantic_id", "relation_role", "observed_snapshot").
		Find(&links).Error; err != nil {
		return nil, fmt.Errorf("read Catalog semantics for projection: %w", err)
	}
	for _, link := range links {
		f := facts[link.CatalogEntryID]
		f.links = append(f.links, link)
	}
	rows, err := readSearchResponsibilities(scope())
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		f := facts[row.CatalogEntryID]
		f.responsibilities = append(f.responsibilities, row)
	}
	var components []models.Component
	if err := scope().Select("catalog_entry_id", "display_name").Where("component_status = ?", models.SourceStatusActive).Find(&components).Error; err != nil {
		return nil, fmt.Errorf("read Catalog components for projection: %w", err)
	}
	for _, component := range components {
		f := facts[component.CatalogEntryID]
		f.components = append(f.components, component)
	}
	return facts, nil
}

func (f *searchFacts) document(entry models.Entry) *CatalogSearchDocument {
	source := f.source
	document := &CatalogSearchDocument{
		ID: entry.ID.String(), TenantID: entry.TenantID, EntryStatus: entry.EntryStatus, EntryType: entry.EntryType,
		BusinessName: textValue(entry.BusinessName), BusinessDescription: textValue(entry.BusinessDescription),
		SourceIdentity: source.SourceIdentity, SourceStatus: source.SourceStatus,
		GovernanceStatus: entry.GovernanceStatus, Visibility: entry.Visibility,
		DomainNames: []string{}, GlossaryNames: []string{}, ComponentNames: []string{},
		UpdatedAt: entry.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	document.SourceName, _ = source.ObservedSnapshot["name"].(string)
	document.SourceEngineID, _ = numericInt64(source.ObservedSnapshot["engine_id"])

	for _, link := range f.links {
		name, _ := link.ObservedSnapshot["name"].(string)
		if link.SemanticType == models.SemanticTypeDomain {
			document.DomainNames = appendNonEmpty(document.DomainNames, name)
			if link.RelationRole == models.SemanticRolePrimary {
				document.PrimaryDomainID = fmt.Sprintf("%d", link.SemanticID)
			}
		} else if link.SemanticType == models.SemanticTypeGlossary {
			document.GlossaryNames = appendNonEmpty(document.GlossaryNames, name)
		}
	}
	if document.PrimaryDomainID == "" && (source.SourceModule == models.SourceModuleModel || source.SourceModule == models.SourceModuleStandard) {
		if domainID, ok := source.ObservedSnapshot["domain_id"].(string); ok {
			document.PrimaryDomainID = domainID
		}
	}
	document.ResponsibilityNames, document.AccountableDepartmentID = searchResponsibilityFields(f.responsibilities)
	for _, component := range f.components {
		document.ComponentNames = appendNonEmpty(document.ComponentNames, component.DisplayName)
	}
	sort.Strings(document.DomainNames)
	sort.Strings(document.GlossaryNames)
	sort.Strings(document.ComponentNames)
	return document
}

func readSearchResponsibilities(scope *gorm.DB) ([]models.Responsibility, error) {
	var rows []models.Responsibility
	if err := scope.Select("catalog_entry_id", "role", "status", "subject_id", "observed_snapshot").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read Catalog responsibilities for projection: %w", err)
	}
	return rows, nil
}

func searchResponsibilityFields(rows []models.Responsibility) ([]string, string) {
	names := make([]string, 0, len(rows))
	var departmentID string
	for _, row := range rows {
		name, _ := row.ObservedSnapshot["name"].(string)
		names = appendNonEmpty(names, name)
		if row.Role == models.ResponsibilityRoleAccountableDepartment && row.Status == models.ResponsibilityStatusActive {
			departmentID = strconv.FormatInt(row.SubjectID, 10)
		}
	}
	sort.Strings(names)
	return names, departmentID
}

func textValue(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func appendNonEmpty(values []string, value string) []string {
	if value = strings.TrimSpace(value); value != "" {
		return append(values, value)
	}
	return values
}
