package authorizationfacts

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/addp/common/engine/plugin"
)

const MaxIdentityQueryFingerprints = 20000
const MaxIdentityQueryBytes = 2 << 20

// ErrIdentityQueryCapacity distinguishes an otherwise bounded query whose
// complete identity predicate cannot fit from malformed client input.
var ErrIdentityQueryCapacity = errors.New("DataItem identity query exceeds fingerprint capacity")

// IdentityQuery is a value-only owner query. It carries no permission or ACL.
type IdentityQuery struct {
	EngineID          uint                      `json:"engine_id"`
	Parent            *plugin.EngineCatalogPath `json:"parent,omitempty"`
	Search            string                    `json:"search,omitempty"`
	FingerprintFilter string                    `json:"fingerprint_filter,omitempty" enums:"include,exclude"`
	Fingerprints      []string                  `json:"fingerprints,omitempty"`
	Page              int                       `json:"page"`
	PageSize          int                       `json:"page_size"`
}

func (q IdentityQuery) Validate() error {
	if q.EngineID == 0 || uint64(q.EngineID) > 1<<32-1 || q.Page < 1 || q.Page > 1<<31-1 || q.PageSize < 1 || q.PageSize > 100 ||
		len(q.Search) > 512 || !utf8.ValidString(q.Search) || strings.ContainsRune(q.Search, 0) ||
		(q.FingerprintFilter != "" && q.FingerprintFilter != "include" && q.FingerprintFilter != "exclude") ||
		(q.FingerprintFilter == "" && len(q.Fingerprints) != 0) {
		return errors.New("invalid DataItem identity query")
	}
	if q.Parent != nil && (!ValidNodeIdentityTarget(*q.Parent) || q.Parent.EngineID != q.EngineID) {
		return errors.New("invalid DataItem identity parent")
	}
	if len(q.Fingerprints) > MaxIdentityQueryFingerprints {
		return ErrIdentityQueryCapacity
	}
	seen := make(map[string]bool, len(q.Fingerprints))
	for _, value := range q.Fingerprints {
		if !ValidItemFingerprint(value) || seen[value] {
			return errors.New("invalid DataItem identity filter")
		}
		seen[value] = true
	}
	return nil
}

type DataItemIdentity struct {
	ItemFingerprint string         `json:"item_fingerprint"`
	EngineID        uint           `json:"engine_id"`
	Name            string         `json:"name"`
	FullName        string         `json:"full_name"`
	ItemType        string         `json:"item_type"`
	Ancestors       []IdentityNode `json:"ancestors" gorm:"-"`
}

// IdentityNode is navigation only; it is never an authorization target.
// The owner returns the complete root-to-parent chain in its item snapshot.
type IdentityNode struct {
	ID       uint   `json:"id,string"`
	Name     string `json:"name"`
	NodeType string `json:"node_type"`
}

func ValidateIdentityAncestors(nodes []IdentityNode) error {
	if len(nodes) == 0 || len(nodes) > 128 {
		return errors.New("invalid DataItem ancestors")
	}
	seen := make(map[uint]bool, len(nodes))
	for _, node := range nodes {
		if node.ID == 0 || seen[node.ID] || node.NodeType == "" || !utf8.ValidString(node.Name) || strings.ContainsRune(node.Name, 0) {
			return errors.New("invalid DataItem ancestor")
		}
		seen[node.ID] = true
	}
	return nil
}

type IdentityPage struct {
	Data       []DataItemIdentity `json:"data"`
	Total      int64              `json:"total"`
	Page       int                `json:"page"`
	PageSize   int                `json:"page_size"`
	TotalPages int64              `json:"total_pages"`
}

func (p IdentityPage) Validate(q IdentityQuery) error {
	if q.Validate() != nil || p.Data == nil || p.Total < 0 || p.Page != q.Page || p.PageSize != q.PageSize ||
		p.TotalPages != p.Total/int64(q.PageSize)+boolInt(p.Total%int64(q.PageSize) != 0) {
		return errors.New("invalid DataItem identity page")
	}
	want := p.Total - int64(q.Page-1)*int64(q.PageSize)
	if want < 0 {
		want = 0
	}
	if want > int64(q.PageSize) {
		want = int64(q.PageSize)
	}
	if int64(len(p.Data)) != want {
		return errors.New("incomplete DataItem identity page")
	}
	set := make(map[string]bool, len(q.Fingerprints))
	for _, key := range q.Fingerprints {
		set[key] = true
	}
	previous := ""
	for _, item := range p.Data {
		if !ValidItemFingerprint(item.ItemFingerprint) || item.ItemFingerprint <= previous || item.EngineID != q.EngineID ||
			item.Name == "" || item.FullName == "" || item.ItemType == "" || ValidateIdentityAncestors(item.Ancestors) != nil ||
			(q.Parent != nil && !identityDirectChild(item, *q.Parent)) ||
			(q.FingerprintFilter == "include" && !set[item.ItemFingerprint]) || (q.FingerprintFilter == "exclude" && set[item.ItemFingerprint]) {
			return errors.New("invalid DataItem identity")
		}
		previous = item.ItemFingerprint
	}
	return nil
}

func boolInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// Whole containers carry their own scope node as the last ancestor. Ordinary
// items carry only their parent; neither form permits arbitrary descendants.
func identityDirectChild(item DataItemIdentity, parent plugin.EngineCatalogPath) bool {
	nodes, parts := item.Ancestors, parent.Segments
	if len(nodes) < len(parts) {
		return false
	}
	for i, part := range parts {
		want := string(part.Term)
		if want == "directory" {
			want = "dir"
		}
		name := part.Name
		if part.Term == "ref" {
			// Meta may compact the node key. The full file identity never uses the compact key.
			name = part.GitRefNodeName()
			if len(nodes) != len(parts) || item.ItemType != "file" || item.FullName != parent.StoragePath()+"/"+item.Name {
				return false
			}
		}
		if nodes[i].NodeType != want || (i > 0 && nodes[i].Name != name) {
			return false
		}
	}
	if len(nodes) == len(parts) {
		return true
	}
	return ((parts[0].Term == "root" && nodes[len(nodes)-1].NodeType == "dir") || (parts[0].Term == "service" && (nodes[len(nodes)-1].NodeType == "prefix" || nodes[len(nodes)-1].NodeType == "bucket"))) && len(nodes) == len(parts)+1 &&
		nodes[len(parts)].Name == item.Name && item.FullName == strings.TrimPrefix(parent.StringPath()+"/"+item.Name, "/")
}
