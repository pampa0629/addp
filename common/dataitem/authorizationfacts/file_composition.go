package authorizationfacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/addp/common/engine/plugin"
)

// FileCompositionRef describes an exact constituent of one logical DataItem.
// The target is a catalog leaf, not a prefix grant or an independent ACL key.
type FileCompositionRef struct {
	Target   plugin.EngineCatalogPath `json:"target"`
	Role     string                   `json:"role"`
	Required bool                     `json:"required"`
	Primary  bool                     `json:"primary"`
}

// FileCompositionBoundary carries complete, Meta-confirmed file composition.
// It has no content versions, byte counts, credentials or permission decisions.
type FileCompositionBoundary struct {
	Format         string               `json:"format"`
	SourceLayout   string               `json:"source_layout,omitempty"` // TIFF layout as observed by Meta, independent of its physical file count.
	ExternalPlugin *ExternalTablePlugin `json:"external_plugin,omitempty"`
	Refs           []FileCompositionRef `json:"refs"`
}

// ExternalTablePlugin binds a Runtime-backed single-file table format to the
// exact published reader that Meta used to identify and inspect the source.
// It is part of the immutable file boundary so a later release cannot silently
// inherit an older content grant.
type ExternalTablePlugin struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

func (p *ExternalTablePlugin) Validate() error {
	if p == nil || len(p.ID) == 0 || len(p.ID) > 255 || len(p.Version) == 0 || len(p.Version) > 255 || strings.TrimSpace(p.Version) != p.Version {
		return errFileComposition
	}
	for _, char := range p.ID {
		if !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '.' || char == '-') {
			return errFileComposition
		}
	}
	return nil
}

// Layout returns TIFF's committed Meta layout; Validate checks its component set.
// glTF and ENVI keep their multi identities; existing file models stay single.
func (b *FileCompositionBoundary) Layout() string {
	if b != nil && b.Format == "tiff" {
		return b.SourceLayout
	}
	if b != nil && (b.Format == "gltf" || b.Format == "envi" || b.Format == "udb") {
		return "multi"
	}
	return "single"
}

// ImageFormat identifies image facts independently of layout or spatial profile.
func (b *FileCompositionBoundary) ImageFormat() bool {
	return b != nil && (b.Format == "jpeg" || b.Format == "tiff")
}

// KMLContainer reports whether the boundary is a KML or KMZ container.
func (b *FileCompositionBoundary) KMLContainer() bool {
	return b != nil && (b.Format == "kml" || b.Format == "kmz")
}

// RequiresExactFileRead requires a grant on the individual DataItem, never an ancestor.
func (b *FileCompositionBoundary) RequiresExactFileRead() bool {
	return b.KMLContainer() || (b != nil && (b.Format == "netcdf" || b.Format == "gim" || b.Format == "html"))
}

// ExactReadEngine returns the only engine allowed for this exact-only leaf.
// File and object paths with identical display names cannot be interchanged.
func (b *FileCompositionBoundary) ExactReadEngine(term string) string {
	if b.RequiresExactFileRead() {
		if term == plugin.EngineCatalogTermFile {
			return "nfs"
		}
		if b.Format == "gim" && term == plugin.EngineCatalogTermObject {
			return "minio"
		}
	}
	return ""
}

// IsNetCDFFileExtension matches a canonical NetCDF filename suffix.
func IsNetCDFFileExtension(extension string) bool {
	switch strings.ToLower(extension) {
	case ".nc", ".cdf", ".nc4":
		return true
	default:
		return false
	}
}

// FTPReadable applies to validated file compositions, never a filename alone.
func (b *FileCompositionBoundary) FTPReadable() bool {
	return b != nil && b.Format != "gim" && (b.SingleTableFile() || b.ImageFormat() || b.Format == "geojson" || b.DataType() == "model_3d")
}

// SingleTableFile identifies the self-contained table formats admitted for HDFS and FTP.
func (b *FileCompositionBoundary) SingleTableFile() bool {
	return b != nil && (b.ExternalTableFile() || b.Format == "csv" || b.Format == "json" || b.Format == "parquet")
}

// ExternalTableFile identifies a single-file table whose reader is supplied by
// an approved external Runtime format plugin.
func (b *FileCompositionBoundary) ExternalTableFile() bool {
	return b != nil && b.ExternalPlugin != nil && b.ExternalPlugin.Validate() == nil
}

// PrimaryRole accompanies the same fixed model identity in owner projections.
func (b *FileCompositionBoundary) PrimaryRole() string {
	if b.SingleTableFile() || b != nil && (b.Format == "smwu" || b.Format == "udb" || b.Format == "html") {
		return "main"
	}
	if b != nil && b.Format == "geojson" {
		return "data"
	}
	if b != nil && b.Format == "gim" {
		return "model"
	}
	if b.RequiresExactFileRead() || (b != nil && (b.Format == "geopackage" || b.Format == "grib")) {
		return "container"
	}
	if b.ImageFormat() {
		return "image"
	}
	if b != nil && b.Format == "envi" {
		return "raster"
	}
	if b != nil && b.Format == "gltf" {
		return "manifest"
	}
	return "model"
}

// DataType is the admitted format identity, not a permission decision. Keeping
// it here prevents model and media consumers from maintaining rival lists.
func (b *FileCompositionBoundary) DataType() string {
	if b == nil {
		return ""
	}
	if b.ExternalTableFile() {
		return "table"
	}
	switch b.Format {
	case "geojson", "csv", "json", "parquet":
		return "table"
	case "smwu", "html":
		return "document"
	case "geopackage", "grib", "udb", "kml", "kmz", "netcdf":
		return "container"
	case "envi", "jpeg", "tiff":
		return "media"
	case "gim", "ifc", "3ds", "dae", "obj", "stl", "glb", "gltf", "fbx":
		return "model_3d"
	}
	return ""
}

const MaxFileCompositionRefs = 200

var errFileComposition = errors.New("invalid exact file composition boundary")

// NewFileCompositionBoundary canonicalizes facts supplied by the owner. It
// neither discovers dependencies nor proves that their discovery is complete.
func NewFileCompositionBoundary(format string, refs []FileCompositionRef) (*FileCompositionBoundary, error) {
	return NewScannedFileCompositionBoundary(format, "", refs)
}

func NewScannedFileCompositionBoundary(format, layout string, refs []FileCompositionRef) (*FileCompositionBoundary, error) {
	return newScannedFileCompositionBoundary(format, layout, nil, refs)
}

// NewExternalTableFileCompositionBoundary creates a single-file table
// boundary whose physical suffix is owned by an external Runtime manifest.
func NewExternalTableFileCompositionBoundary(format string, externalPlugin *ExternalTablePlugin, refs []FileCompositionRef) (*FileCompositionBoundary, error) {
	return newScannedFileCompositionBoundary(format, "", externalPlugin, refs)
}

func newScannedFileCompositionBoundary(format, layout string, externalPlugin *ExternalTablePlugin, refs []FileCompositionRef) (*FileCompositionBoundary, error) {
	if externalPlugin != nil && externalPlugin.Validate() != nil {
		return nil, errFileComposition
	}
	sourceLayout := ""
	if format == "tiff" {
		sourceLayout = layout
	}
	if len(refs) == 0 || len(refs) > MaxFileCompositionRefs {
		return nil, errFileComposition
	}
	result := (&FileCompositionBoundary{Format: format, SourceLayout: sourceLayout, ExternalPlugin: externalPlugin, Refs: refs}).Clone()
	sort.Slice(result.Refs, func(i, j int) bool { return fileRefKey(result.Refs[i]) < fileRefKey(result.Refs[j]) })
	unique := result.Refs[:0]
	for _, ref := range result.Refs {
		if len(unique) > 0 && reflect.DeepEqual(unique[len(unique)-1].Target, ref.Target) {
			if !reflect.DeepEqual(unique[len(unique)-1], ref) {
				return nil, errFileComposition
			}
			continue
		}
		unique = append(unique, ref)
	}
	result.Refs = unique
	if err := result.Validate(result.Refs[0].Target.EngineID); err != nil {
		return nil, err
	}
	return result, nil
}

// Validate requires the wire set to be sorted, unique and already canonical.
// All references are exact leaves beneath the primary's typed parent; that
// parent itself never becomes an authorized input.
func (b *FileCompositionBoundary) Validate(engineID uint) error {
	if b == nil || engineID == 0 || uint64(engineID) > math.MaxInt64 || !fileCompositionToken(b.Format) ||
		len(b.Refs) == 0 || len(b.Refs) > MaxFileCompositionRefs {
		return errFileComposition
	}
	if (b.Format == "tiff" && b.SourceLayout != "single" && b.SourceLayout != "multi") || (b.Format != "tiff" && b.SourceLayout != "") {
		return errFileComposition
	}
	if b.Format == "tiff" && (b.SourceLayout == "single") != (len(b.Refs) == 1) {
		return errFileComposition
	}
	if b.Format == "gim" && b.ExternalPlugin != nil {
		return errFileComposition
	}
	if b.ExternalTableFile() && b.DataType() != "table" {
		return errFileComposition
	}
	if b.ExternalPlugin != nil && b.ExternalPlugin.Validate() != nil {
		return errFileComposition
	}
	if (b.SingleTableFile() || b.Format == "jpeg" || b.Format == "geojson" || b.Format == "geopackage" || b.Format == "grib" || b.RequiresExactFileRead()) && (len(b.Refs) != 1 || !b.Refs[0].Primary || !b.Refs[0].Required || b.Refs[0].Role != b.PrimaryRole()) {
		return errFileComposition
	}
	primaryIndex := -1
	previous := ""
	gltfRoles := map[string]bool{}
	for i, ref := range b.Refs {
		if ref.Target.EngineID != engineID || !fileCompositionToken(ref.Role) || validateFileCompositionTarget(ref.Target) != nil {
			return errFileComposition
		}
		if b.Format == "gltf" && (!ref.Required || (ref.Primary && ref.Role != b.PrimaryRole()) ||
			(!ref.Primary && !gltfResourceRole(ref.Role)) || gltfRoles[ref.Role]) {
			return errFileComposition
		}
		gltfRoles[ref.Role] = true
		key := fileRefKey(ref)
		if i > 0 && previous >= key {
			return errFileComposition
		}
		previous = key
		if ref.Primary {
			if primaryIndex >= 0 || !ref.Required {
				return errFileComposition
			}
			primaryIndex = i
		}
	}
	if primaryIndex < 0 {
		return errFileComposition
	}
	encoded, err := json.Marshal(b)
	if err != nil || len(encoded) > 64<<10 {
		return errFileComposition
	}
	primary := b.Refs[primaryIndex].Target
	parent := primary.Segments[:len(primary.Segments)-1]
	leaf := primary.Segments[len(primary.Segments)-1]
	if (b.SingleTableFile() || b.KMLContainer() || b.Format == "gim" || b.Format == "html") && ((leaf.Term != plugin.EngineCatalogTermFile && b.Format != "gim") || (!b.ExternalTableFile() && !strings.EqualFold(path.Ext(leaf.Name), "."+b.Format))) {
		return errFileComposition
	}
	if b.Format == "netcdf" && (leaf.Term != plugin.EngineCatalogTermFile || !IsNetCDFFileExtension(path.Ext(leaf.Name))) {
		return errFileComposition
	}
	for _, ref := range b.Refs {
		target := ref.Target
		if len(target.Segments) <= len(parent) || target.Segments[len(target.Segments)-1].Term != leaf.Term ||
			!reflect.DeepEqual(target.Segments[:len(parent)], parent) {
			return errFileComposition
		}
		if b.Format == "tiff" {
			if len(target.Segments) != len(primary.Segments) || (ref.Primary && ref.Role != "image") {
				return errFileComposition
			}
			if !ref.Primary {
				switch ref.Role {
				case "world_file", "crs", "header", "auxiliary_metadata", "overview", "mask":
				default:
					return errFileComposition
				}
			}
		}
		if b.Format == "smwu" {
			if len(b.Refs) != 1 || ref.Role != b.PrimaryRole() || !strings.EqualFold(path.Ext(ref.Target.StringPath()), ".smwu") {
				return errFileComposition
			}
		}
		if b.Format == "udb" {
			primaryName, memberName := primary.StringPath(), target.StringPath()
			primaryExt, memberExt := path.Ext(primaryName), path.Ext(memberName)
			if len(b.Refs) != 2 || !ref.Required || !strings.EqualFold(primaryExt, ".udb") ||
				(ref.Primary && ref.Role != b.PrimaryRole()) ||
				(!ref.Primary && (ref.Role != "attributes" || !strings.EqualFold(memberExt, ".udd") ||
					strings.TrimSuffix(primaryName, primaryExt) != strings.TrimSuffix(memberName, memberExt))) {
				return errFileComposition
			}
		}
		if b.Format == "envi" {
			if len(b.Refs) != 2 || !ref.Required || len(target.Segments) != len(primary.Segments) ||
				(ref.Primary && (ref.Role != "raster" || strings.EqualFold(path.Ext(target.StringPath()), ".hdr"))) ||
				(!ref.Primary && (ref.Role != "header" || !strings.EqualFold(path.Ext(target.StringPath()), ".hdr"))) {
				return errFileComposition
			}
		}
	}
	return nil
}

func gltfResourceRole(role string) bool {
	for _, base := range []string{"buffer", "image"} {
		if role == base {
			return true
		}
		if strings.HasPrefix(role, base+"_") {
			suffix := strings.TrimPrefix(role, base+"_")
			n, err := strconv.Atoi(suffix)
			return err == nil && n > 0 && strconv.Itoa(n) == suffix
		}
	}
	return false
}

func (b *FileCompositionBoundary) Clone() *FileCompositionBoundary {
	if b == nil {
		return nil
	}
	clone := &FileCompositionBoundary{Format: b.Format, SourceLayout: b.SourceLayout, Refs: make([]FileCompositionRef, len(b.Refs))}
	if b.ExternalPlugin != nil {
		plugin := *b.ExternalPlugin
		clone.ExternalPlugin = &plugin
	}
	for i, ref := range b.Refs {
		clone.Refs[i] = ref
		clone.Refs[i].Target.Segments = append([]plugin.EngineCatalogSegment(nil), ref.Target.Segments...)
	}
	return clone
}

func (b *FileCompositionBoundary) PrimaryTarget() (plugin.EngineCatalogPath, error) {
	if b == nil || len(b.Refs) == 0 || b.Validate(b.Refs[0].Target.EngineID) != nil {
		return plugin.EngineCatalogPath{}, errFileComposition
	}
	for _, ref := range b.Clone().Refs {
		if ref.Primary {
			return ref.Target, nil
		}
	}
	return plugin.EngineCatalogPath{}, errFileComposition
}

func (b *FileCompositionBoundary) Targets() ([]plugin.EngineCatalogPath, error) {
	if b == nil || len(b.Refs) == 0 || b.Validate(b.Refs[0].Target.EngineID) != nil {
		return nil, errFileComposition
	}
	result := make([]plugin.EngineCatalogPath, len(b.Refs))
	for i, ref := range b.Clone().Refs {
		result[i] = ref.Target
	}
	return result, nil
}

func fileRefKey(ref FileCompositionRef) string {
	encoded, _ := json.Marshal(ref.Target)
	return string(encoded)
}

func fileCompositionToken(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '_') {
			return false
		}
	}
	return true
}

// IsExactWorkflowFile requires one literal file with the same shape as its
// authorization boundary. Spark treats glob characters as a file selection.
func IsExactWorkflowFile(target plugin.EngineCatalogPath) bool {
	return target.EngineID != 0 && validateFileCompositionTarget(target) == nil &&
		target.Segments[len(target.Segments)-1].Term == plugin.EngineCatalogTermFile &&
		!strings.ContainsAny(target.StringPath(), "*?[]{}\\")
}

func validateFileCompositionTarget(target plugin.EngineCatalogPath) error {
	if target.Version != plugin.EngineCatalogPathVersion || len(target.Segments) < 2 || len(target.Segments) > 64 {
		return errFileComposition
	}
	for _, part := range target.Segments[1:] {
		if part.Name == "" || part.Name == "." || part.Name == ".." || !utf8.ValidString(part.Name) ||
			len(part.Name) > 4096 || strings.ContainsAny(part.Name, "/\\") || strings.ContainsFunc(part.Name, unicode.IsControl) {
			return errFileComposition
		}
	}
	leaf := target.Segments[len(target.Segments)-1]
	var expected plugin.EngineCatalogPath
	switch leaf.Term {
	case plugin.EngineCatalogTermFile:
		expected = plugin.FileItemPath(target.EngineID, strings.Repeat("segment/", len(target.Segments)-2)+"leaf")
	case plugin.EngineCatalogTermObject:
		if len(target.Segments) < 3 {
			return errFileComposition
		}
		expected = plugin.ObjectItemPath(target.EngineID, "bucket", strings.Repeat("segment/", len(target.Segments)-3)+"leaf")
	default:
		return errFileComposition
	}
	// Reuse the model's typed shape. Names above are already validated as
	// exact segments and do not need external path spelling normalization.
	for i := 1; i < len(expected.Segments); i++ {
		expected.Segments[i].Name = target.Segments[i].Name
	}
	if !reflect.DeepEqual(target, expected) || len(target.StringPath()) > 4096 {
		return errFileComposition
	}
	return nil
}

// UnmarshalJSON preserves explicit false and rejects omitted or null flags.
func (r *FileCompositionRef) UnmarshalJSON(encoded []byte) error {
	strict := json.NewDecoder(bytes.NewReader(encoded))
	strict.UseNumber()
	if _, err := authorizationJSONValue(strict, 0, 8); err != nil {
		return errFileComposition
	}
	if _, err := strict.Token(); err != io.EOF {
		return errFileComposition
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(encoded, &fields) != nil || len(fields) != 4 {
		return errFileComposition
	}
	for _, key := range []string{"target", "role", "required", "primary"} {
		value, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return errFileComposition
		}
	}
	type wire FileCompositionRef
	var result wire
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result) != nil {
		return errFileComposition
	}
	*r = FileCompositionRef(result)
	return nil
}

func (b *FileCompositionBoundary) UnmarshalJSON(encoded []byte) error {
	if len(encoded) > 64<<10 {
		return errFileComposition
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	keys, err := authorizationJSONValue(decoder, 0, 8)
	allowed := len(keys) == 2 || (len(keys) == 3 && (keys["source_layout"] || keys["external_plugin"])) || (len(keys) == 4 && keys["source_layout"] && keys["external_plugin"])
	if err != nil || !allowed || !keys["format"] || !keys["refs"] {
		return errFileComposition
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errFileComposition
	}
	type wire FileCompositionBoundary
	var result wire
	decoder = json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result) != nil || keys["source_layout"] != (result.Format == "tiff") || len(result.Refs) == 0 ||
		(*FileCompositionBoundary)(&result).Validate(result.Refs[0].Target.EngineID) != nil {
		return errFileComposition
	}
	*b = FileCompositionBoundary(result)
	return nil
}

// MarshalJSON expresses exact native or file boundaries without a zero-value
// native path beside file refs. Native canonical bytes remain unchanged.
func (b AuthorizationBoundary) MarshalJSON() ([]byte, error) {
	if b.MetadataTarget != nil {
		if b.MetadataTarget.Validate() != nil || b.Layout != b.MetadataTarget.Layout || b.Scope != nil || b.FileComposition != nil || !reflect.DeepEqual(b.NativeTarget, plugin.EngineCatalogPath{}) {
			return nil, errFileComposition
		}
		return json.Marshal(struct {
			Layout         string            `json:"layout"`
			MetadataTarget *MetadataBoundary `json:"metadata_target"`
		}{b.Layout, b.MetadataTarget})
	}
	if b.Scope != nil {
		if b.FileComposition != nil || !reflect.DeepEqual(b.NativeTarget, plugin.EngineCatalogPath{}) || b.Layout != "whole" || b.Scope.Validate(b.Scope.Root.EngineID) != nil {
			return nil, errFileComposition
		}
		return json.Marshal(struct {
			Layout string         `json:"layout"`
			Scope  *ScopeBoundary `json:"scope"`
		}{b.Layout, b.Scope})
	}
	if b.FileComposition != nil {
		if !reflect.DeepEqual(b.NativeTarget, plugin.EngineCatalogPath{}) {
			return nil, errFileComposition
		}
		return json.Marshal(struct {
			Layout          string                   `json:"layout"`
			FileComposition *FileCompositionBoundary `json:"file_composition"`
		}{b.Layout, b.FileComposition})
	}
	return json.Marshal(struct {
		Layout       string                   `json:"layout"`
		NativeTarget plugin.EngineCatalogPath `json:"native_target"`
	}{b.Layout, b.NativeTarget})
}

func (b *AuthorizationBoundary) UnmarshalJSON(encoded []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	keys, err := authorizationJSONValue(decoder, 0, 8)
	if err != nil || !keys["layout"] || len(keys) != 2 || (!keys["native_target"] && !keys["file_composition"] && !keys["scope"] && !keys["metadata_target"]) {
		return errFileComposition
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errFileComposition
	}
	type wire AuthorizationBoundary
	var result wire
	decoder = json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result) != nil ||
		(keys["file_composition"] && result.FileComposition == nil) || (keys["scope"] && result.Scope == nil) {
		return errFileComposition
	}
	if keys["metadata_target"] {
		if result.MetadataTarget == nil || result.MetadataTarget.Validate() != nil || result.Layout != result.MetadataTarget.Layout {
			return errFileComposition
		}
	} else if keys["scope"] {
		if result.Layout != "whole" || result.Scope.Validate(result.Scope.Root.EngineID) != nil {
			return errFileComposition
		}
	} else if keys["native_target"] {
		if _, _, err := nativeSingleIdentity(result.NativeTarget); err != nil || result.Layout != "single" {
			return errFileComposition
		}
	} else if result.Layout != result.FileComposition.Layout() {
		return errFileComposition
	}
	*b = AuthorizationBoundary(result)
	return nil
}
