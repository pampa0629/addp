package execution

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/models"
	"github.com/google/uuid"
)

const AudienceKnowledge = "knowledge"
const TaskTypeKnowledgeBatchIndex = "knowledge_batch_index"

type KnowledgeDocument struct {
	EngineID     uint   `json:"engine_id"`
	ItemID       int64  `json:"item_id"`
	RelativePath string `json:"relative_path"`
	SourceDigest string `json:"source_digest"`
	Format       string `json:"format"`
	ItemType     string `json:"item_type"`
	StorageRef   string `json:"storage_ref"`
	Fingerprint  string `json:"fingerprint"`
}
type KnowledgeBatch struct {
	Version   int                 `json:"version"`
	BatchID   string              `json:"batch_id"`
	LibraryID int64               `json:"library_id"`
	Entries   []KnowledgeDocument `json:"entries"`
}

var errKnowledgeBatch = errors.New("invalid frozen Knowledge batch")

func knowledgePath(s string) bool {
	if s == "" || len(s) > 4096 || strings.TrimSpace(s) != s || strings.Contains(s, "\\") || strings.IndexFunc(s, func(c rune) bool { return !unicode.IsPrint(c) }) >= 0 {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func (d KnowledgeDocument) Target() (plugin.EngineCatalogPath, error) {
	if d.EngineID == 0 || d.EngineID > math.MaxInt64 || d.ItemID <= 0 || !knowledgePath(d.RelativePath) || !knowledgePath(d.StorageRef) ||
		!authorizationfacts.ValidItemFingerprint(d.SourceDigest) || d.Fingerprint != models.GenerateItemFingerprint(d.EngineID, d.StorageRef) ||
		(d.Format != "pdf" && d.Format != "text" && d.Format != "markdown") {
		return plugin.EngineCatalogPath{}, errKnowledgeBatch
	}
	switch d.ItemType {
	case "object":
		bucket, key, ok := strings.Cut(d.StorageRef, "/")
		if ok {
			return plugin.ObjectItemPath(d.EngineID, bucket, key), nil
		}
	case "file":
		return plugin.FileItemPath(d.EngineID, d.StorageRef), nil
	}
	return plugin.EngineCatalogPath{}, errKnowledgeBatch
}

// ParseKnowledgeBatch rejects ambiguous fields and numbers before binding the
// complete, ordered owner configuration. No path can be added at consumption.
func ParseKnowledgeBatch(raw json.RawMessage) (*KnowledgeBatch, string, error) {
	fields, digest, err := executionConfigObject(raw)
	var b KnowledgeBatch
	if err != nil || len(fields) != 4 || fields["batch_id"] == nil || fields["version"] == nil || fields["library_id"] == nil || fields["entries"] == nil || json.Unmarshal(raw, &b) != nil || b.Version != 1 || b.LibraryID <= 0 || len(b.Entries) < 1 || len(b.Entries) > 100 {
		return nil, "", errKnowledgeBatch
	}
	id, err := uuid.Parse(b.BatchID)
	if err != nil || id == uuid.Nil || id.String() != b.BatchID {
		return nil, "", errKnowledgeBatch
	}
	normalized, _ := json.Marshal(b)
	_, expected, err := executionConfigObject(normalized)
	if err != nil || expected != digest {
		return nil, "", errKnowledgeBatch
	}
	items := map[int64]bool{}
	fingerprints := map[string]bool{}
	var previous []string
	for _, doc := range b.Entries {
		parts := strings.Split(doc.RelativePath, "/")
		if _, err := doc.Target(); err != nil || items[doc.ItemID] || fingerprints[doc.Fingerprint] || slices.Compare(previous, parts) >= 0 {
			return nil, "", errKnowledgeBatch
		}
		items[doc.ItemID] = true
		fingerprints[doc.Fingerprint] = true
		previous = parts
	}
	return &b, digest, nil
}
