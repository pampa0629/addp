package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// Only existing scalar filters are suitable for mutually exclusive partitions.
// In particular, updated_at is sortable but not filterable and ID isn't indexed
// as a filter. Never change index settings to make a scan succeed.
var auditFacets = []string{"tenant_id", "source_engine_id", "entry_type", "visibility", "governance_status", "source_status", "entry_status", "primary_domain_id", "accountable_department_id"}

type auditPartition struct {
	filter string
	count  int
}

func (i *MeilisearchCatalogIndex) auditPartitions(ctx context.Context, tenantID int64, total, window int, seen map[uuid.UUID][sha256.Size]byte) error {
	stack := []auditPartition{{count: total}}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		cursor := auditCursor{filter: current.filter}
		if current.count <= window {
			if _, _, err := readAuditPages(ctx, i, tenantID, cursor, current.count, seen); err != nil {
				return err
			}
			continue
		}
		page, count, err := i.searchAudit(ctx, tenantID, cursor, auditFacets)
		if err != nil {
			return err
		}
		if count != current.count {
			return fmt.Errorf("Catalog partition count changed (expected %d, got %d)", current.count, count)
		}
		condition, left := splitAuditFacets(page.Facets, count)
		if left == 0 {
			return fmt.Errorf("incomplete Catalog index scan (initial %d, indistinguishable %d, window %d)", total, count, window)
		}
		// The complement includes absent fields and values omitted by the
		// provider's maxValuesPerFacet. Never assume the facet list is complete.
		stack = append(stack,
			auditPartition{current.filter + " AND NOT (" + condition + ")", count - left},
			auditPartition{current.filter + " AND (" + condition + ")", left})
	}
	// A write in an already scanned partition may leave every later page
	// consistent. Check the unpartitioned tenant count once more.
	_, latest, err := i.searchAudit(ctx, tenantID, auditCursor{}, []string{"tenant_id"})
	if err != nil {
		return err
	}
	if len(seen) != total || latest != total {
		return fmt.Errorf("Catalog partition coverage mismatch: %d read, %d expected, %d current", len(seen), total, latest)
	}
	return nil
}

// Choose the closest balanced split among deterministic prefixes. Only use
// fixed field names and quote every value returned by the provider.
func splitAuditFacets(facets map[string]map[string]int, total int) (string, int) {
	var fieldName string
	var values []string
	best := 0
	for _, field := range auditFacets[1:] {
		counts := facets[field]
		keys := make([]string, 0, len(counts))
		for value := range counts {
			keys = append(keys, value)
		}
		slices.Sort(keys)
		n := 0
		for pos, key := range keys {
			n += counts[key]
			if n >= total {
				break
			}
			keys[pos] = strconv.Quote(key)
			if min(n, total-n) > min(best, total-best) {
				fieldName, values = field, keys[:pos+1]
				best = n
			}
		}
	}
	if best == 0 {
		return "", 0
	}
	return fieldName + " IN [" + strings.Join(values, ",") + "]", best
}
