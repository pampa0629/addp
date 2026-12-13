package plugin

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// DirectoryMarkerProvider verifies just one reserved directory. A failed
// observation must not be interpreted as a missing marker.
type DirectoryMarkerProvider interface {
	HasDirectoryMarker(context.Context, ConnectionInfo, EngineCatalogPath) (bool, error)
}

const (
	DeltaLogDirectory     = "_delta_log"
	HudiMetadataDirectory = ".hoodie"
)

func IsLakeDirectoryMarker(name string) bool {
	return name == DeltaLogDirectory || name == HudiMetadataDirectory
}

func ValidateDirectoryMarker(target EngineCatalogPath, object bool) error {
	if target.Version != EngineCatalogPathVersion || target.EngineID == 0 || len(target.Segments) < 2 || !IsLakeDirectoryMarker(target.Segments[len(target.Segments)-1].Name) {
		return fmt.Errorf("expected a reserved directory marker")
	}
	for _, segment := range target.Segments[1:] {
		if segment.Name == "" || segment.Name == "." || segment.Name == ".." || strings.ContainsAny(segment.Name, "/\x00") {
			return fmt.Errorf("invalid directory marker path")
		}
	}
	var expected EngineCatalogPath
	if object {
		bucket, key, err := SplitObjectRefPath(target.StringPath())
		if err != nil {
			return err
		}
		expected = ObjectDirectoryPath(target.EngineID, bucket, key)
	} else {
		expected = FileDirectoryPath(target.EngineID, target.StringPath())
	}
	if !slices.Equal(expected.Segments, target.Segments) {
		return fmt.Errorf("invalid directory marker kind")
	}
	return nil
}
