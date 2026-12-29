package format

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/addp/common/datatype"
)

// ExternalTableProtocol covers content probing, schema inspection and windowed
// or continuous reads over one Arrow IPC stream.
const ExternalTableProtocol = "addp.format.table/v1"

type ExternalTableRelease struct {
	Protocol   string           `json:"protocol"`
	Descriptor FormatDescriptor `json:"descriptor"`
}

var formatIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
var pluginIDPattern = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*$`)
var formatExtensionPattern = regexp.MustCompile(`^\.[a-z0-9]+(\.[a-z0-9]+)*$`)

// IsValidExternalFormatID validates a custom format identity without
// requiring it to be registered in the current process. It is used when Meta
// preserves the identity of a format implemented by an approved external
// table plugin.
func IsValidExternalFormatID(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	return value != string(FormatUnknown) && formatIDPattern.MatchString(value)
}

// ParseExternalTableRelease reads an external release declaration without
// changing process-wide format detection or making a release executable.
func ParseExternalTableRelease(input io.Reader) (ExternalTableRelease, error) {
	var m ExternalTableRelease
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&m); err != nil {
		return ExternalTableRelease{}, fmt.Errorf("decode format plugin manifest: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return ExternalTableRelease{}, fmt.Errorf("unexpected trailing data in format plugin manifest")
	}
	if m.Protocol != ExternalTableProtocol {
		return ExternalTableRelease{}, fmt.Errorf("unsupported format plugin protocol")
	}
	d := m.Descriptor
	if !pluginIDPattern.MatchString(d.ID) || d.Version == "" || strings.TrimSpace(d.Version) != d.Version || !formatIDPattern.MatchString(string(d.Format)) || d.Format == FormatUnknown {
		return ExternalTableRelease{}, fmt.Errorf("invalid plugin identity, release version or format identifier")
	}
	if d.DataType != datatype.Table || len(d.Layouts) != 1 || d.Layouts[0] != string(LayoutSingle) {
		return ExternalTableRelease{}, fmt.Errorf("external table protocol requires a single-file table")
	}
	i := d.Identification
	if d.Priority != 0 || len(i.Extensions) == 0 || len(i.FileNames)+len(i.RelativePaths)+len(i.MimeTypes)+len(i.ContentSignatures) != 0 {
		return ExternalTableRelease{}, fmt.Errorf("external table protocol requires extension candidates and a content probe")
	}
	seen := make(map[string]bool, len(i.Extensions))
	for _, ext := range i.Extensions {
		if seen[ext] || !formatExtensionPattern.MatchString(ext) {
			return ExternalTableRelease{}, fmt.Errorf("invalid or duplicate candidate extension")
		}
		seen[ext] = true
	}
	return m, nil
}
