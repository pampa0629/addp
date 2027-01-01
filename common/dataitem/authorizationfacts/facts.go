package authorizationfacts

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/google/uuid"
)

const AuthorizationFactsSchemaV1 = "meta.data_item_authorization_facts/v1"

// Includes the complete bounded composition plus its identity/hash envelope.
const MaxAuthorizationFactsBytes = 128 << 10

type AuthorizationBasisState string

const (
	AuthorizationBasisComplete     AuthorizationBasisState = "complete"
	AuthorizationBasisIncomplete   AuthorizationBasisState = "incomplete"
	AuthorizationBasisNeedsRefresh AuthorizationBasisState = "needs_refresh"
	AuthorizationBasisUnsupported  AuthorizationBasisState = "unsupported"
)

// AuthorizationBoundary is one exact DataItem representation. NativeTarget,
// FileComposition, Scope and MetadataTarget are mutually exclusive; none is a permission decision.
type AuthorizationBoundary struct {
	MetadataTarget  *MetadataBoundary        `json:"metadata_target,omitempty"`
	Layout          string                   `json:"layout" enums:"single,multi,whole"`
	NativeTarget    plugin.EngineCatalogPath `json:"native_target"`
	FileComposition *FileCompositionBoundary `json:"file_composition,omitempty"`
	Scope           *ScopeBoundary           `json:"scope,omitempty"`
}

// AuthorizationFacts contains only Meta's current resource facts, never an Allow.
type AuthorizationFacts struct {
	// Document is current Meta evidence, separate from stable Grant identity.
	Document        *DocumentIdentity       `json:"document,omitempty"`
	SchemaVersion   string                  `json:"schema_version"`
	ItemFingerprint string                  `json:"item_fingerprint"`
	EngineID        uint                    `json:"engine_id,string" swaggertype:"string"`
	ItemType        string                  `json:"item_type"`
	FullName        string                  `json:"full_name"`
	Boundary        *AuthorizationBoundary  `json:"boundary"`
	BasisState      AuthorizationBasisState `json:"basis_state" enums:"complete,incomplete,needs_refresh,unsupported"`
	BoundaryHash    *string                 `json:"boundary_hash"`
	TopicRead       *Binding                `json:"topic_read,omitempty"`
	KeyspaceRead    *Binding                `json:"keyspace_read,omitempty"`
	IndexRead       *Binding                `json:"index_read,omitempty"`
	SingleFileRead  *Binding                `json:"single_file_read,omitempty"`
	WholeTableRead  *Binding                `json:"whole_table_read,omitempty"`
	ObservedAt      time.Time               `json:"observed_at"`

	// TableUUID identifies the native Iceberg table across snapshot commits.
	TableUUID string `json:"table_uuid,omitempty" format:"uuid"`
	// IcebergFieldDigest is a deep scan observation, never part of the approved boundary.
	IcebergFieldDigest string `json:"iceberg_field_digest,omitempty"`
	// NativeObjectFormat is the current scanned format of an exact native object.
	// It is descriptive evidence, separate from the stable physical identity.
	NativeObjectFormat     string `json:"native_object_format,omitempty"`
	AfterDeleteOperationID string `json:"after_delete_operation_id,omitempty" format:"uuid"`
}

type DocumentIdentity struct {
	ItemID int64  `json:"item_id,string" swaggertype:"string"`
	Format string `json:"format"`
}

func ValidItemFingerprint(value string) bool {
	if len(value) != sha256.Size*2 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (f AuthorizationFacts) validateIdentity() error {
	if f.SchemaVersion != AuthorizationFactsSchemaV1 || f.EngineID == 0 || uint64(f.EngineID) > math.MaxInt64 ||
		!ValidItemFingerprint(f.ItemFingerprint) || f.FullName == "" || len(f.FullName) > 4096 || !utf8.ValidString(f.FullName) ||
		strings.ContainsRune(f.FullName, 0) || f.ItemType == "" || len(f.ItemType) > 64 ||
		f.ItemFingerprint != models.GenerateItemFingerprint(f.EngineID, f.FullName) {
		return errors.New("invalid data item authorization identity")
	}
	return nil
}

func (f AuthorizationFacts) Validate() error {
	if err := f.validateIdentity(); err != nil {
		return err
	}
	if d := f.Document; d != nil && (d.ItemID <= 0 || (d.Format != "pdf" && d.Format != "text" && d.Format != "markdown") ||
		(f.ItemType != "object" && f.ItemType != "file") || f.BasisState != AuthorizationBasisComplete || f.Boundary == nil || f.Boundary.Layout != "single" ||
		f.Boundary.NativeTarget.EngineID != f.EngineID || (f.NativeObjectFormat != "" && d.Format != f.NativeObjectFormat)) {
		return errors.New("invalid single document identity")
	}
	if f.ObservedAt.IsZero() {
		return errors.New("authorization facts observation is required")
	}
	if f.IcebergFieldDigest != "" && (f.TableUUID == "" || !ValidItemFingerprint(f.IcebergFieldDigest)) {
		return errors.New("invalid Iceberg field digest")
	}
	if f.NativeObjectFormat != "" && (f.ItemType != plugin.EngineCatalogTermObject ||
		f.Boundary == nil || f.Boundary.Layout != "single" || f.Boundary.NativeTarget.EngineID != f.EngineID ||
		!fileCompositionToken(f.NativeObjectFormat)) {
		return errors.New("invalid native object format observation")
	}
	switch f.BasisState {
	case AuthorizationBasisComplete:
		hash, err := f.ComputeBoundaryHash()
		if err != nil {
			return err
		}
		if f.BoundaryHash == nil || *f.BoundaryHash != hash {
			return errors.New("authorization boundary hash mismatch")
		}
		if b := f.TopicRead; b != nil {
			m := f.Boundary.MetadataTarget
			if m == nil || m.Layout != "single" || m.DataType != "unknown" || !plugin.IsExactTopicPath(m.Target) ||
				!reflect.DeepEqual(b.NativeTarget, m.Target) || b.ItemFingerprint != f.ItemFingerprint || b.Validate() != nil {
				return errors.New("topic read boundary does not match metadata item")
			}
		}
		if b := f.KeyspaceRead; b != nil {
			m := f.Boundary.MetadataTarget
			if m == nil || m.Layout != "single" || m.DataType != "key_value" || !plugin.IsExactKeyspacePath(m.Target) ||
				!reflect.DeepEqual(b.NativeTarget, m.Target) || b.ItemFingerprint != f.ItemFingerprint || b.Validate() != nil {
				return errors.New("keyspace read boundary does not match metadata item")
			}
		}
		if b := f.IndexRead; b != nil {
			m := f.Boundary.MetadataTarget
			if m == nil || m.Layout != "single" || m.DataType != "table" || !plugin.IsExactIndexPath(m.Target) ||
				!reflect.DeepEqual(b.NativeTarget, m.Target) || b.ItemFingerprint != f.ItemFingerprint || b.Validate() != nil {
				return errors.New("index read boundary does not match metadata item")
			}
		}
		if b := f.SingleFileRead; b != nil {
			m := f.Boundary.MetadataTarget
			p, err := b.PrimaryTarget()
			if err != nil || m == nil || m.Layout != "single" || m.DataType != "table" || !b.FileComposition.SingleTableFile() ||
				b.FileComposition.Format != m.Format || b.ItemFingerprint != f.ItemFingerprint || !reflect.DeepEqual(p, m.Target) {
				return errors.New("single file read boundary does not match metadata item")
			}
		}
		if b := f.WholeTableRead; b != nil {
			m := f.Boundary.MetadataTarget
			if m == nil || m.Layout != "whole" || m.DataType != "table" || m.Format != "parquet" ||
				b.Scope == nil || b.Scope.Format != m.Format || !reflect.DeepEqual(b.Scope.Root, m.Target) ||
				b.ItemFingerprint != f.ItemFingerprint || b.Validate() != nil {
				return errors.New("whole table read boundary does not match metadata item")
			}
		}
	case AuthorizationBasisIncomplete, AuthorizationBasisNeedsRefresh, AuthorizationBasisUnsupported:
		if f.Boundary != nil || f.BoundaryHash != nil || f.TopicRead != nil || f.KeyspaceRead != nil || f.IndexRead != nil || f.SingleFileRead != nil || f.WholeTableRead != nil || f.TableUUID != "" {
			return errors.New("unresolved authorization facts must not declare a boundary")
		}
	default:
		return errors.New("unknown authorization basis state")
	}
	return nil
}

// UnmarshalJSON enforces this small wire schema on every consumer.
func (f *AuthorizationFacts) UnmarshalJSON(encoded []byte) error {
	if len(encoded) > MaxAuthorizationFactsBytes || !utf8.Valid(encoded) {
		return errors.New("invalid authorization facts JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	keys, err := authorizationJSONValue(decoder, 0, 8)
	if err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("trailing authorization facts JSON")
	}
	for _, key := range []string{"schema_version", "item_fingerprint", "engine_id", "item_type", "full_name", "boundary", "basis_state", "boundary_hash", "observed_at"} {
		if !keys[key] {
			return errors.New("authorization facts field is missing")
		}
	}
	type wire AuthorizationFacts
	var result wire
	decoder = json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return errors.New("invalid authorization facts JSON")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil || string(fields["engine_id"]) != strconv.Quote(strconv.FormatUint(uint64(result.EngineID), 10)) {
		return errors.New("noncanonical authorization engine ID")
	}
	if err := AuthorizationFacts(result).Validate(); err != nil {
		return err
	}
	*f = AuthorizationFacts(result)
	return nil
}

func authorizationJSONValue(decoder *json.Decoder, depth, maxDepth int) (map[string]bool, error) {
	invalid := errors.New("invalid or duplicate authorization facts JSON field")
	if depth > maxDepth {
		return nil, invalid
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, invalid
	}
	delim, compound := token.(json.Delim)
	if !compound {
		return nil, nil
	}
	keys := map[string]bool{}
	if delim != '{' && delim != '[' {
		return nil, invalid
	}
	for decoder.More() {
		if delim == '{' {
			key, err := decoder.Token()
			name, ok := key.(string)
			if err != nil || !ok || name == "" || keys[name] {
				return nil, invalid
			}
			for _, ch := range name {
				if ch != '_' && (ch < 'a' || ch > 'z') {
					return nil, invalid
				}
			}
			keys[name] = true
		}
		if _, err := authorizationJSONValue(decoder, depth+1, maxDepth); err != nil {
			return nil, err
		}
	}
	end, err := decoder.Token()
	if err != nil || (delim == '{' && end != json.Delim('}')) || (delim == '[' && end != json.Delim(']')) {
		return nil, invalid
	}
	return keys, nil
}

// ComputeBoundaryHash excludes observation time, scan depth and all content facts.
func (f AuthorizationFacts) ComputeBoundaryHash() (string, error) {
	if err := f.validateIdentity(); err != nil {
		return "", err
	}
	if f.Boundary == nil {
		return "", errors.New("unsupported authorization boundary")
	}
	if IsIcebergTarget(f.Boundary.NativeTarget) {
		id, err := uuid.Parse(f.TableUUID)
		if err != nil || id == uuid.Nil || id.String() != f.TableUUID {
			return "", errors.New("invalid Iceberg table UUID")
		}
	} else if f.TableUUID != "" {
		return "", errors.New("table UUID requires an Iceberg boundary")
	}
	if f.Boundary.MetadataTarget != nil {
		m := f.Boundary.MetadataTarget
		kind, name, err := MetadataTargetIdentity(m.Target)
		if m.Validate() != nil || err != nil || f.Boundary.Layout != m.Layout || f.EngineID != m.Target.EngineID || f.ItemType != kind || f.FullName != name || f.Boundary.Scope != nil || f.Boundary.FileComposition != nil || !reflect.DeepEqual(f.Boundary.NativeTarget, plugin.EngineCatalogPath{}) {
			return "", errors.New("metadata boundary does not match item")
		}
	} else if f.Boundary.Scope != nil {
		scope := f.Boundary.Scope
		kind, fullName, err := MetadataTargetIdentity(scope.Root)
		if f.Boundary.Layout != "whole" || f.Boundary.FileComposition != nil || !reflect.DeepEqual(f.Boundary.NativeTarget, plugin.EngineCatalogPath{}) || scope.Validate(f.EngineID) != nil || err != nil || f.ItemType != kind || f.FullName != fullName {
			return "", errors.New("whole boundary does not match data item")
		}
	} else if f.Boundary.FileComposition != nil {
		if f.Boundary.Layout != f.Boundary.FileComposition.Layout() || !reflect.DeepEqual(f.Boundary.NativeTarget, plugin.EngineCatalogPath{}) || f.Boundary.FileComposition.Validate(f.EngineID) != nil {
			return "", errFileComposition
		}
		primary, err := f.Boundary.FileComposition.PrimaryTarget()
		if err != nil || f.ItemType != primary.Segments[len(primary.Segments)-1].Term || f.FullName != primary.StringPath() {
			return "", errors.New("file composition does not match data item")
		}
	} else {
		p := f.Boundary.NativeTarget
		itemType, fullName, err := nativeSingleIdentity(p)
		if err != nil || f.Boundary.Layout != "single" || p.EngineID != f.EngineID || f.ItemType != itemType || f.FullName != fullName {
			return "", errors.New("native boundary does not match data item")
		}
	}
	return f.hashBoundary()
}

func (f AuthorizationFacts) hashBoundary() (string, error) {
	canonical := struct {
		SchemaVersion   string                 `json:"schema_version"`
		ItemFingerprint string                 `json:"item_fingerprint"`
		EngineID        uint                   `json:"engine_id,string"`
		ItemType        string                 `json:"item_type"`
		FullName        string                 `json:"full_name"`
		Boundary        *AuthorizationBoundary `json:"boundary"`
		TableUUID       string                 `json:"table_uuid,omitempty"`
	}{f.SchemaVersion, f.ItemFingerprint, f.EngineID, f.ItemType, f.FullName, f.Boundary, f.TableUUID}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// IsIcebergTarget identifies the native namespace grammar. Shape, table UUID
// and the complete path are verified when resolving the boundary.
func IsIcebergTarget(path plugin.EngineCatalogPath) bool {
	return len(path.Segments) >= 3 && path.Segments[0].Term == "server" && path.Segments[0].Kind == "server" && path.Segments[1].Term == "namespace"
}

// nativeSingleIdentity validates exact typed coordinates. A dotted full name is
// an identity input, never a substitute for comparing the complete native path.
func nativeSingleIdentity(p plugin.EngineCatalogPath) (string, string, error) {
	invalid := errors.New("unsupported native authorization target")
	if isGitFileTarget(p) {
		return plugin.EngineCatalogTermFile, p.StoragePath(), nil
	}
	if plugin.IsExactTopicPath(p) {
		return "topic", p.Segments[1].Name, nil
	}
	if plugin.IsExactKeyspacePath(p) {
		return plugin.EngineCatalogTermKeyspace, p.Segments[1].Name, nil
	}
	if plugin.IsExactIndexPath(p) {
		return "index", p.Segments[1].Name, nil
	}
	if IsIcebergTarget(p) {
		if len(p.Segments) > 64 || p.Segments[0] != (plugin.EngineCatalogSegment{Term: "server", Kind: "server"}) {
			return "", "", invalid
		}
		for i, seg := range p.Segments[1:] {
			if seg.Term != seg.Kind || seg.Name == "" || !utf8.ValidString(seg.Name) || strings.ContainsRune(seg.Name, 0) || (i < len(p.Segments)-2 && seg.Term != "namespace") {
				return "", "", invalid
			}
		}
		identity, err := resourcetree.DataItemIdentityFromCatalogPath(plugin.IcebergCatalogModel(), p)
		if err != nil || len(identity.FullName) > 4096 {
			return "", "", invalid
		}
		return identity.ItemType, identity.FullName, nil
	}
	if p.EngineID != 0 && len(p.Segments) >= 3 && p.Segments[len(p.Segments)-1].Term == plugin.EngineCatalogTermObject {
		if validateFileCompositionTarget(p) != nil {
			return "", "", invalid
		}
		return plugin.EngineCatalogTermObject, p.StringPath(), nil
	}
	if p.EngineID == 0 || len(p.Segments) != 3 || p.Segments[1].Name == "" || p.Segments[2].Name == "" {
		return "", "", invalid
	}
	namespace, leaf := p.Segments[1], p.Segments[2]
	var expected plugin.EngineCatalogPath
	switch {
	case leaf.Term == plugin.EngineCatalogTermTable && (namespace.Term == plugin.EngineCatalogTermSchema || namespace.Term == plugin.EngineCatalogTermDatabase):
		expected = plugin.TabularItemPath(p.EngineID, namespace.Term, namespace.Name, leaf.Name)
	case leaf.Term == plugin.EngineCatalogTermCollection && namespace.Term == plugin.EngineCatalogTermDatabase:
		expected = plugin.EngineCatalogBranchLeafPath(plugin.DynamicSchemaCatalogModel(), p.EngineID, namespace.Term, namespace.Name, leaf.Term, plugin.EngineCatalogKindCollection, leaf.Name)
	default:
		return "", "", invalid
	}
	if !reflect.DeepEqual(p, expected) {
		return "", "", invalid
	}
	for _, segment := range p.Segments {
		if !utf8.ValidString(segment.Name) || strings.ContainsRune(segment.Name, 0) {
			return "", "", invalid
		}
	}
	return leaf.Term, namespace.Name + "." + leaf.Name, nil
}

// isGitFileTarget recognizes the provider-owned Git catalog grammar without
// importing the engine plugin. The authorization package only needs the
// immutable shape and must remain independent from transport code.
func isGitFileTarget(p plugin.EngineCatalogPath) bool {
	if p.Version != plugin.EngineCatalogPathVersion || p.EngineID == 0 || len(p.Segments) < 5 {
		return false
	}
	root := p.Segments[0]
	if root.Term != "service" || root.Kind != "service" || root.Name != "" {
		return false
	}
	index := 1
	for index < len(p.Segments) && p.Segments[index].Term == "namespace" {
		segment := p.Segments[index]
		if segment.Kind != "namespace" || !validNativeSegmentName(segment.Name) {
			return false
		}
		index++
	}
	if index == 1 || index+2 >= len(p.Segments) {
		return false
	}
	repository := p.Segments[index]
	if repository.Term != "repository" || repository.Kind != "repository" || !validNativeSegmentName(repository.Name) {
		return false
	}
	index++
	ref := p.Segments[index]
	if !ref.ValidGitRef() {
		return false
	}
	index++
	for index < len(p.Segments)-1 {
		segment := p.Segments[index]
		if segment.Term != "directory" || segment.Kind != "directory" || !validNativeSegmentName(segment.Name) {
			return false
		}
		index++
	}
	file := p.Segments[len(p.Segments)-1]
	return file.Term == plugin.EngineCatalogTermFile && file.Kind == plugin.EngineCatalogTermFile && validNativeSegmentName(file.Name)
}

// IsGitFileTarget exposes the immutable Git file grammar to authorization
// consumers that persist native-target bindings without importing the Git
// transport plugin.
func IsGitFileTarget(p plugin.EngineCatalogPath) bool {
	return isGitFileTarget(p)
}

func validNativeSegmentName(name string) bool {
	return name != "" && name != "." && name != ".." && utf8.ValidString(name) && !strings.ContainsRune(name, 0) && !strings.ContainsAny(name, "/\\")
}

// SingleRead returns the additional content proof for a metadata-bound item.
// Callers must validate the complete owner observation first.
func (f AuthorizationFacts) SingleRead() *Binding {
	if f.TopicRead != nil {
		return f.TopicRead
	}
	if f.KeyspaceRead != nil {
		return f.KeyspaceRead
	}
	if f.IndexRead != nil {
		return f.IndexRead
	}
	return f.SingleFileRead
}
