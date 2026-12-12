package service

import (
	"bytes"
	"encoding/json"

	"github.com/addp/common/dataitem/authorizationfacts"
	commonjson "github.com/addp/common/jsonmap"
	"github.com/addp/meta/internal/models"
)

// This admission only describes the primary object. Physical path, layout
// and complete references are checked before proving the read boundary.
func singleNativeObjectFormat(attrs models.JSONMap) bool {
	format := commonjson.String(attrs, "item", "format")
	switch format {
	case "csv", "json", "parquet", "text", "png":
		return true
	}
	if commonjson.String(attrs, "storage", "engine_type") != "rustfs" {
		return false
	}
	kind := commonjson.String(attrs, "item", "data_type")
	switch format {
	case "tsv", "feather", "orc":
		return kind == "table"
	case "excel", "geopackage", "netcdf":
		return kind == "container"
	case "pdf", "docx", "pptx":
		return kind == "document"
	case "glb":
		return kind == "model_3d"
	}
	return false
}

func projectSingleObjectAuthorizationFacts(lookup metadataNodeLookup, item models.MetaItem, facts *authorizationfacts.AuthorizationFacts) error {
	if commonjson.String(item.Attributes, "item", "layout") != "single" || commonjson.String(item.Attributes, "storage", "physical_path") != item.FullName {
		return nil
	}
	target, err := metadataItemTarget(lookup, item)
	if err != nil {
		if err == errMetadataItemIdentity {
			return nil
		}
		return err
	}
	if raw, exists := commonjson.Section(item.Attributes, "item")["refs"]; exists {
		encoded, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		var refs []fileAuthorizationRef
		decoder := json.NewDecoder(bytes.NewReader(encoded))
		decoder.DisallowUnknownFields()
		primaryRole := "main"
		if commonjson.String(item.Attributes, "item", "format") == "geopackage" {
			primaryRole = (&authorizationfacts.FileCompositionBoundary{Format: "geopackage"}).PrimaryRole()
		}
		if decoder.Decode(&refs) != nil || len(refs) != 1 || refs[0].Path != item.FullName || refs[0].Role != primaryRole || !refs[0].Primary || refs[0].Required == nil || !*refs[0].Required {
			return nil
		}
	}
	facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "single", NativeTarget: target}
	hash, err := facts.ComputeBoundaryHash()
	if err != nil {
		return err
	}
	facts.NativeObjectFormat = commonjson.String(item.Attributes, "item", "format")
	facts.BoundaryHash = &hash
	facts.BasisState = authorizationfacts.AuthorizationBasisComplete
	return facts.Validate()
}
