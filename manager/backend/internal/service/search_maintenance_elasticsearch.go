package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/addp/manager/internal/repository"
)

type elasticSearchMaintenance struct{ elasticProofIndex }

// The maintenance row stores one bounded page. Even worst-case JSON escaping of
// 16 Elasticsearch IDs (512 bytes each) fits the shared MySQL TEXT column.
const maintenancePageSize = 16

type maintenanceMember struct {
	ID                         string
	Ordinal, Tenant, Seq, Term int64
}

type maintenancePage struct {
	IndexUUID string
	After     string
	Finished  int64
	Members   []maintenanceMember
}

// A deployment may reuse an index name. Bind evidence to the physical index
// and require the mapping owned by Manager, without creating a missing index.
func (e elasticSearchMaintenance) physicalIndex(ctx context.Context) (string, error) {
	var result map[string]struct {
		Settings struct{ Index struct{ UUID string } }
		Mappings struct {
			Meta struct{ Owner, Schema string } `json:"_meta"`
		}
	}
	err := e.client.Request(ctx, "GET", e.path()+"?filter_path=*.settings.index.uuid,*.mappings._meta", nil, &result)
	if err != nil {
		return "", err
	}
	idx := result[e.index]
	if len(result) != 1 || idx.Settings.Index.UUID == "" || idx.Mappings.Meta.Owner != "manager" || idx.Mappings.Meta.Schema != "content-v1" {
		return "", repository.ErrContentIndexIsolated
	}
	return idx.Settings.Index.UUID, nil
}

func (e elasticSearchMaintenance) advance(ctx context.Context, repo *repository.ContentIndexDeliveryRepository, op *repository.SearchMaintenance) error {
	uuid, err := e.physicalIndex(ctx)
	if err != nil {
		return err
	}
	var page maintenancePage
	if op.Phase == "prepare" {
		page.IndexUUID = uuid
	} else {
		if err := json.Unmarshal([]byte(op.ProviderState), &page); err != nil {
			return err
		}
		if page.IndexUUID != uuid {
			return repository.ErrContentIndexIsolated
		}
	}
	store := func(phase string, count int64) error {
		raw, err := json.Marshal(page)
		if err != nil {
			return err
		}
		return repo.AdvanceSearchMaintenance(ctx, op, map[string]any{"phase": phase, "document_count": count, "ProviderState": string(raw), "step": op.Step + 1})
	}
	switch op.Phase {
	case "prepare", "next":
		members, total, err := e.nextMembers(ctx, page.After)
		if err != nil {
			return err
		}
		count := op.DocumentCount
		if op.Phase == "prepare" {
			count = total
		}
		remaining := count - page.Finished
		expectedTotal := count
		if op.Action == "clear" {
			expectedTotal = remaining
		}
		wanted := remaining
		if wanted > maintenancePageSize {
			wanted = maintenancePageSize
		}
		if remaining < 0 || total != expectedTotal || int64(len(members)) != wanted {
			return repository.ErrContentIndexIsolated
		}
		if len(members) == 0 {
			return store("done", count)
		}
		assigned := make(map[string]int64, len(members))
		for _, m := range members {
			assigned[m.ID] = m.Ordinal
		}
		if err := repo.CheckSearchOrdinals(ctx, assigned); err != nil {
			return err
		}
		page.Members = members
		return store("ready", count)
	case "ready":
		if err := store("dispatching", op.DocumentCount); err != nil {
			return err
		}
		// Exactly one process sends this frozen page. An uncertain response is
		// reconciled by reading its per-document markers on the next invocation.
		return e.apply(ctx, op, page)
	case "dispatching":
		if err := e.confirm(ctx, op, page); err != nil {
			return err
		}
		page.After = page.Members[len(page.Members)-1].ID
		page.Finished += int64(len(page.Members))
		page.Members = nil
		return store("next", op.DocumentCount)
	default:
		return fmt.Errorf("unknown Manager Elasticsearch maintenance phase %q", op.Phase)
	}
}

func (e elasticSearchMaintenance) nextMembers(ctx context.Context, after string) ([]maintenanceMember, int64, error) {
	// Receipt headers and tombstones have no domain identity. Include broken
	// partial identities in the scan so they cannot silently escape verification.
	var fields []map[string]any
	for _, field := range []string{"id", "document_id", "tenant_id"} {
		fields = append(fields, map[string]any{"exists": map[string]string{"field": field}})
	}
	body := map[string]any{"query": map[string]any{"bool": map[string]any{"should": fields}}, "size": maintenancePageSize, "sort": []string{"document_id"}, "seq_no_primary_term": true, "track_total_hits": true, "_source": []string{"id", "document_id", "tenant_id", "search_ordinal"}}
	if after != "" {
		body["search_after"] = []string{after}
	}
	var result struct {
		TimedOut *bool                 `json:"timed_out"`
		Shards   struct{ Failed *int } `json:"_shards"`
		Hits     struct {
			Total struct {
				Value    int64
				Relation string
			}
			Hits []struct {
				ID     string `json:"_id"`
				Index  string `json:"_index"`
				Seq    *int64 `json:"_seq_no"`
				Term   int64  `json:"_primary_term"`
				Sort   []string
				Source struct {
					ID         string
					DocumentID string `json:"document_id"`
					Tenant     int64  `json:"tenant_id"`
					Ordinal    int64  `json:"search_ordinal"`
				} `json:"_source"`
			}
		}
	}
	err := e.client.Request(ctx, "POST", e.path()+"/_search?allow_partial_search_results=false", body, &result)
	if err != nil {
		return nil, 0, err
	}
	if result.TimedOut == nil || *result.TimedOut || result.Shards.Failed == nil || *result.Shards.Failed != 0 || result.Hits.Total.Relation != "eq" {
		return nil, 0, repository.ErrContentIndexIsolated
	}
	members := make([]maintenanceMember, 0, len(result.Hits.Hits))
	for _, h := range result.Hits.Hits {
		if h.Index != e.index || h.ID <= after || h.ID != h.Source.ID || h.ID != h.Source.DocumentID || strings.HasPrefix(h.ID, elasticReceiptPrefix) || len(h.Sort) != 1 || h.Sort[0] != h.ID || h.Source.Tenant <= 0 || h.Source.Ordinal <= 0 || h.Seq == nil || *h.Seq < 0 || h.Term <= 0 {
			return nil, 0, repository.ErrContentIndexIsolated
		}
		members = append(members, maintenanceMember{h.ID, h.Source.Ordinal, h.Source.Tenant, *h.Seq, h.Term})
		after = h.ID
	}
	return members, result.Hits.Total.Value, nil
}

func maintenanceDigest(op *repository.SearchMaintenance, page maintenancePage) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(page.IndexUUID+"/"+op.Action+"/"+op.ID)))
}
func (e elasticSearchMaintenance) apply(ctx context.Context, op *repository.SearchMaintenance, page maintenancePage) error {
	digest := maintenanceDigest(op, page)
	var bulk bytes.Buffer
	enc := json.NewEncoder(&bulk)
	for _, m := range page.Members {
		if err := enc.Encode(map[string]any{"update": map[string]any{"_id": m.ID, "if_seq_no": m.Seq, "if_primary_term": m.Term}}); err != nil {
			return err
		}
		source := "ctx._source.addp_maintenance = params.digest"
		if op.Action == "clear" {
			source = "def tenant = ctx._source.tenant_id; ctx._source.clear(); ctx._source.addp_delivery = ['tenant':tenant, 'digest':params.digest]; " + source
		}
		if err := enc.Encode(map[string]any{"script": map[string]any{"source": source, "params": map[string]string{"digest": digest}}}); err != nil {
			return err
		}
	}
	var result struct{ Errors *bool }
	if err := e.client.RequestNDJSON(ctx, "POST", e.path()+"/_bulk?refresh=wait_for", &bulk, &result); err != nil {
		return err
	}
	if result.Errors == nil || *result.Errors {
		return repository.ErrContentIndexIsolated
	}
	return nil
}

func (e elasticSearchMaintenance) confirm(ctx context.Context, op *repository.SearchMaintenance, page maintenancePage) error {
	if len(page.Members) == 0 {
		return repository.ErrContentIndexIsolated
	}
	digest := maintenanceDigest(op, page)
	ids := make([]string, 0, len(page.Members))
	for _, m := range page.Members {
		ids = append(ids, m.ID)
	}
	var result struct {
		Docs []struct {
			Found  bool
			ID     string `json:"_id"`
			Index  string `json:"_index"`
			Source struct {
				ID         string
				DocumentID string `json:"document_id"`
				Ordinal    int64  `json:"search_ordinal"`
				Tenant     int64  `json:"tenant_id"`
				Mark       string `json:"addp_maintenance"`
				Delivery   struct {
					Tenant int64
					Digest string
				} `json:"addp_delivery"`
			} `json:"_source"`
		}
	}
	// Read the refreshed view. A realtime GET alone would not prove that search
	// no longer serves the pre-clear contents after a lost bulk response.
	if err := e.client.Request(ctx, "POST", e.path()+"/_mget?realtime=false&_source_includes=id,document_id,search_ordinal,tenant_id,addp_maintenance,addp_delivery", map[string]any{"ids": ids}, &result); err != nil {
		return err
	}
	if len(result.Docs) != len(ids) {
		return repository.ErrContentIndexIsolated
	}
	for n, doc := range result.Docs {
		m := page.Members[n]
		s := doc.Source
		if !doc.Found || doc.Index != e.index || doc.ID != m.ID || s.Mark != digest {
			return repository.ErrContentIndexIsolated
		}
		if op.Action == "clear" {
			if s.ID != "" || s.DocumentID != "" || s.Ordinal != 0 || s.Tenant != 0 || s.Delivery.Tenant != m.Tenant || s.Delivery.Digest != digest {
				return repository.ErrContentIndexIsolated
			}
		} else if s.ID != m.ID || s.DocumentID != m.ID || s.Ordinal != m.Ordinal || s.Tenant != m.Tenant {
			return repository.ErrContentIndexIsolated
		}
	}
	return nil
}
