package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/addp/common/infra/search/elasticsearch"
	"github.com/addp/manager/internal/repository"
	"github.com/google/uuid"
)

// The outlet freezes this scope before dispatch. No source content is kept in the receipt.
type elasticDelivery struct {
	ID       string   `json:"operation"`
	Tenant   int64    `json:"tenant"`
	Epoch    string   `json:"epoch"`
	Index    string   `json:"index"`
	Kind     string   `json:"kind"`
	Selector string   `json:"selector,omitempty"`
	Members  []string `json:"members"`
}

const elasticReceiptPrefix = "addp:delivery:"
const elasticReceiptRouting = "addp-manager-deliveries"

func (d elasticDelivery) digest() (string, error) {
	id, err := uuid.Parse(d.ID)
	if err != nil || id == uuid.Nil || id.String() != d.ID || d.Tenant <= 0 || d.Epoch == "" || d.Index == "" || !slices.IsSorted(d.Members) {
		return "", repository.ErrContentIndexIsolated
	}
	switch d.Kind {
	case repository.IndexDeliveryPurge, repository.IndexDeliveryWrite, repository.IndexDeliveryDelete:
	default:
		return "", repository.ErrContentIndexIsolated
	}
	for n, id := range d.Members {
		if id == "" || strings.HasPrefix(id, elasticReceiptPrefix) || n > 0 && d.Members[n-1] == id {
			return "", repository.ErrContentIndexIsolated
		}
	}
	if len(d.Members) == 0 {
		d.Members = nil
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

type elasticMemberState struct {
	ID     string `json:"_id"`
	Index  string `json:"_index"`
	Found  *bool  `json:"found"`
	Seq    *int64 `json:"_seq_no"`
	Term   *int64 `json:"_primary_term"`
	Source struct {
		Tenant int64 `json:"tenant_id"`
		Marker struct {
			Tenant int64 `json:"tenant"`
		} `json:"addp_delivery"`
	} `json:"_source"`
}

type elasticProofIndex struct {
	client *elasticsearch.Client
	index  string
}

func (e elasticProofIndex) path() string { return "/" + url.PathEscape(e.index) }
func (e elasticProofIndex) receiptPath(d elasticDelivery, method string) string {
	return e.path() + "/" + method + "/" + url.PathEscape(elasticReceiptPrefix+d.ID) + "?routing=" + elasticReceiptRouting
}

type elasticSubmissionReceipt struct {
	Digest  string    `json:"digest"`
	Created time.Time `json:"created"`
	Members []string  `json:"members,omitempty"`
}

func (e elasticProofIndex) submit(ctx context.Context, d elasticDelivery, payload map[string]map[string]any) error {
	digest, err := d.digest()
	if err != nil || e.index != d.Index || len(payload) != len(d.Members) {
		return repository.ErrContentIndexIsolated
	}
	for _, id := range d.Members {
		doc, ok := payload[id]
		if !ok || d.Kind == repository.IndexDeliveryWrite && len(doc) == 0 || d.Kind == repository.IndexDeliveryDelete && len(doc) != 0 {
			return repository.ErrContentIndexIsolated
		}
		if len(doc) == 0 {
			continue
		}
		// An ordinal patch identifies an existing live document. All other
		// projections carry their own complete routing identity.
		if doc["id"] != id {
			return repository.ErrContentIndexIsolated
		}
		if _, patch := doc["search_ordinal"]; patch && len(doc) == 2 && d.Kind == repository.IndexDeliveryWrite {
			continue
		}
		raw, err := json.Marshal(doc["tenant_id"])
		var tenant int64
		if err != nil || json.Unmarshal(raw, &tenant) != nil || tenant != d.Tenant || doc["document_id"] != id {
			return repository.ErrContentIndexIsolated
		}
	}
	// A duplicate submission must not sample a new sequence number and overwrite a later operation.
	receipt := elasticSubmissionReceipt{Digest: digest, Created: time.Now().UTC()}
	if d.Kind == repository.IndexDeliveryDelete {
		receipt.Members = d.Members
	}
	header := map[string]any{"addp_receipt": receipt}
	if err := e.client.Request(ctx, http.MethodPut, e.receiptPath(d, "_create"), header, nil); err != nil {
		return err
	}
	for batch := range slices.Chunk(d.Members, 100) {
		if err := e.submitBatch(ctx, d, digest, batch, payload); err != nil {
			return err
		}
	}
	return nil
}

func (e elasticProofIndex) submitBatch(ctx context.Context, d elasticDelivery, digest string, ids []string, payload map[string]map[string]any) error {
	var baseline struct{ Docs []elasticMemberState }
	if err := e.client.Request(ctx, http.MethodPost, e.path()+"/_mget?_source_includes=tenant_id,addp_delivery.tenant", map[string]any{"ids": ids}, &baseline); err != nil {
		return err
	}
	if len(baseline.Docs) != len(ids) {
		return repository.ErrContentIndexIsolated
	}
	var bulk bytes.Buffer
	enc := json.NewEncoder(&bulk)
	for n, doc := range baseline.Docs {
		id := ids[n]
		if doc.Index != e.index || doc.ID != id || doc.Found == nil {
			return repository.ErrContentIndexIsolated
		}
		if d.Kind == repository.IndexDeliveryWrite && payload[id]["tenant_id"] == nil && (!*doc.Found || doc.Source.Tenant != d.Tenant) {
			return repository.ErrContentIndexIsolated
		}
		actual := make(map[string]any, len(payload[id])+1)
		for field, value := range payload[id] {
			actual[field] = value
		}
		actual["addp_delivery"] = map[string]any{"tenant": d.Tenant, "digest": digest}
		var body any = actual
		action := "create"
		meta := map[string]any{"_id": id}
		if *doc.Found {
			if doc.Seq == nil || doc.Term == nil || doc.Source.Tenant != d.Tenant && (doc.Source.Tenant != 0 || doc.Source.Marker.Tenant != d.Tenant) {
				return repository.ErrContentIndexIsolated
			}
			meta["if_seq_no"], meta["if_primary_term"] = *doc.Seq, *doc.Term
			action = "index"
			if d.Kind == repository.IndexDeliveryWrite {
				action = "update"
				body = map[string]any{"script": map[string]any{"source": "ctx._source.putAll(params.fields)", "params": map[string]any{"fields": actual}}}
			}
		}
		if err := enc.Encode(map[string]any{action: meta}); err != nil {
			return err
		}
		if err := enc.Encode(body); err != nil {
			return err
		}
	}
	var response struct {
		Errors *bool
		Items  []map[string]struct {
			ID     string `json:"_id"`
			Index  string `json:"_index"`
			Status int    `json:"status"`
		}
	}
	if err := e.client.RequestNDJSON(ctx, http.MethodPost, e.path()+"/_bulk?refresh=wait_for", &bulk, &response); err != nil {
		return err
	}
	if response.Errors == nil || *response.Errors || len(response.Items) != len(ids) {
		return repository.ErrContentIndexIsolated
	}
	for n, item := range response.Items {
		if len(item) != 1 {
			return repository.ErrContentIndexIsolated
		}
		for _, result := range item {
			if result.ID != ids[n] || result.Index != e.index || result.Status < 200 || result.Status >= 300 {
				return repository.ErrContentIndexIsolated
			}
		}
	}
	return nil
}

// recover reads only. A receipt header identifies the submission; each searchable
// document must independently prove the effect of that exact submission.
func (e elasticProofIndex) recover(ctx context.Context, d elasticDelivery) (int64, time.Time, error) {
	failed := func() (int64, time.Time, error) { return 0, time.Time{}, repository.ErrContentIndexIsolated }
	digest, err := d.digest()
	if err != nil || d.Index != e.index {
		return failed()
	}
	var header struct {
		Found  bool
		ID     string `json:"_id"`
		Index  string `json:"_index"`
		Seq    *int64 `json:"_seq_no"`
		Source struct {
			Receipt elasticSubmissionReceipt `json:"addp_receipt"`
		} `json:"_source"`
	}
	if err := e.client.Request(ctx, http.MethodGet, e.receiptPath(d, "_doc"), nil, &header); err != nil {
		var remote *elasticsearch.ResponseError
		if errors.As(err, &remote) && remote.Status == 404 {
			return failed()
		}
		return 0, time.Time{}, err
	}
	receipt := header.Source.Receipt
	if d.Kind == repository.IndexDeliveryDelete && d.Members == nil {
		d.Members = receipt.Members
		digest, err = d.digest()
		if err != nil {
			return failed()
		}
	}
	if !header.Found || header.ID != elasticReceiptPrefix+d.ID || header.Index != e.index || header.Seq == nil || receipt.Digest != digest || receipt.Created.IsZero() {
		return failed()
	}
	for ids := range slices.Chunk(d.Members, 100) {
		var res struct {
			TimedOut *bool                 `json:"timed_out"`
			Shards   struct{ Failed *int } `json:"_shards"`
			Hits     struct {
				Hits []struct {
					ID     string `json:"_id"`
					Index  string `json:"_index"`
					Source struct {
						Marker struct {
							Digest string
							Tenant int64
						} `json:"addp_delivery"`
					} `json:"_source"`
				}
			}
		}
		q := map[string]any{"size": len(ids), "_source": []string{"addp_delivery"}, "query": map[string]any{"ids": map[string]any{"values": ids}}}
		if err := e.client.Request(ctx, http.MethodPost, e.path()+"/_search?allow_partial_search_results=false", q, &res); err != nil {
			return 0, time.Time{}, err
		}
		if res.TimedOut == nil || *res.TimedOut || res.Shards.Failed == nil || *res.Shards.Failed != 0 || len(res.Hits.Hits) != len(ids) {
			return failed()
		}
		found := make([]string, 0, len(ids))
		for _, hit := range res.Hits.Hits {
			if hit.Index != e.index || hit.Source.Marker.Digest != digest || hit.Source.Marker.Tenant != d.Tenant {
				return failed()
			}
			found = append(found, hit.ID)
		}
		slices.Sort(found)
		if !slices.Equal(found, ids) {
			return failed()
		}
	}
	return *header.Seq, receipt.Created, nil
}
