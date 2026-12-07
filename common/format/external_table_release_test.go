package format

import (
	"strings"
	"testing"
)

const wellLogManifest = `{"protocol":"addp.format.table/v1","descriptor":{"id":"geology.well-log-las","version":"1.0.0","format":"well_log_las","data_type":"table","layouts":["single"],"identification":{"extensions":[".las"]}}}`

func TestExternalTableManifest(t *testing.T) {
	m, err := ParseExternalTableRelease(strings.NewReader(wellLogManifest))
	if err != nil {
		t.Fatal(err)
	}
	if m.Descriptor.Format != "well_log_las" || m.Descriptor.Version != "1.0.0" || m.Descriptor.Identification.Extensions[0] != ".las" {
		t.Fatalf("unexpected release: %+v", m)
	}
	if _, ok := GetFormatDescriptor(m.Descriptor.Format); ok {
		t.Fatal("parsing an unapproved release modified the registry")
	}
}

func TestExternalTableManifestRejectsInvalidDeclaration(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"missing protocol", `"protocol":"addp.format.table/v1",`, ""},
		{"unknown protocol", "table/v1", "table/v2"},
		{"missing identity", "geology.well-log-las", ""},
		{"missing version", "1.0.0", ""},
		{"invalid identity", "well_log_las", "../las"},
		{"unknown format", "well_log_las", "unknown"},
		{"unsupported type", `"table"`, `"point_cloud"`},
		{"unsupported layout", `["single"]`, `["single","multi"]`},
		{"empty candidates", `[".las"]`, `[]`},
		{"duplicate candidate", `[".las"]`, `[".las",".las"]`},
		{"invalid extension", ".las", "../las"},
		{"priority override", `"layouts"`, `"priority":100,"layouts"`},
		{"unsupported recognition", `"extensions"`, `"file_names":["license"],"extensions"`},
		{"endpoint", `"protocol"`, `"endpoint":"https://example.invalid","protocol"`},
		{"trailing object", "}}}", "}}}{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := strings.Replace(wellLogManifest, tc.from, tc.to, 1)
			if _, err := ParseExternalTableRelease(strings.NewReader(wire)); err == nil {
				t.Fatal("invalid declaration accepted")
			}
		})
	}
}
