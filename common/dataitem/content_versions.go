package dataitem

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/addp/common/format"
	commonjson "github.com/addp/common/jsonmap"
)

// ContentVersion is a scanned storage fact, independent of authorization.
type ContentVersion struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

// ComponentContentVersionsFromAttributes returns versions for the exact persisted
// file composition of the requested format. Authorization is checked separately.
func ComponentContentVersionsFromAttributes(attrs map[string]interface{}, expected string) ([]ContentVersion, error) {
	descriptor := DescriptorFromAttributes(attrs)
	if descriptor.Format != expected || descriptor.PhysicalPath == "" ||
		(expected != "tiff" && expected != "udb") ||
		(descriptor.Layout != format.LayoutSingle && descriptor.Layout != format.LayoutMulti) ||
		(expected == "udb" && (descriptor.Layout != format.LayoutMulti || len(descriptor.Refs) != 2)) {
		return nil, fmt.Errorf("incomplete %s file composition", expected)
	}
	paths := map[string]bool{descriptor.PhysicalPath: true}
	for _, ref := range descriptor.Refs {
		paths[ref.Path] = true
	}
	raw, err := json.Marshal(commonjson.Section(attrs, "storage")["content_versions"])
	if err != nil {
		return nil, err
	}
	var versions []ContentVersion
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&versions) != nil || len(versions) != len(paths) {
		return nil, fmt.Errorf("%s content versions do not cover the scanned composition", expected)
	}
	previous := ""
	for _, version := range versions {
		digest, err := hex.DecodeString(version.SHA256)
		if !paths[version.Path] || version.Path <= previous || version.SizeBytes < 0 ||
			err != nil || len(digest) != sha256.Size || version.SHA256 != strings.ToLower(version.SHA256) {
			return nil, fmt.Errorf("invalid %s component content version", expected)
		}
		previous = version.Path
	}
	return versions, nil
}
