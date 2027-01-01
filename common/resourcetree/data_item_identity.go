package resourcetree

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/models"
)

// DataItemIdentity is the stable identity projection derived from a validated
// Engine Catalog leaf. It intentionally contains no Meta row ID.
type DataItemIdentity struct {
	EngineID    uint
	ItemType    string
	FullName    string
	Fingerprint string
}

// DataItemIdentityFromCatalogPath converts one provider-owned catalog leaf to
// the same engine_id + full_name fingerprint used by Meta DataItems.
func DataItemIdentityFromCatalogPath(model plugin.EngineCatalogModelSpec, path plugin.EngineCatalogPath) (DataItemIdentity, error) {
	if path.Version != plugin.EngineCatalogPathVersion || path.EngineID == 0 {
		return DataItemIdentity{}, fmt.Errorf("data item identity requires a versioned catalog path and engine")
	}
	if len(path.Segments) < 2 || !plugin.IsEngineCatalogRootSegment(path.Segments[0]) || path.Segments[0].Term != model.RootTerm {
		return DataItemIdentity{}, fmt.Errorf("data item identity requires the model structural root")
	}
	leafLevel, ok := catalogLeafLevel(model)
	if !ok {
		return DataItemIdentity{}, fmt.Errorf("catalog model does not declare a leaf")
	}
	last := path.Segments[len(path.Segments)-1]
	if !segmentMatchesCatalogLevel(last, leafLevel) || last.Name == "" {
		return DataItemIdentity{}, fmt.Errorf("catalog path does not identify the model leaf")
	}
	fullName, err := CatalogFullName(model, path)
	if err != nil {
		return DataItemIdentity{}, err
	}
	itemType := strings.TrimSpace(last.Kind)
	if itemType == "" {
		itemType = leafLevel.Term
	}
	return DataItemIdentity{
		EngineID: path.EngineID, ItemType: itemType, FullName: fullName,
		Fingerprint: models.GenerateItemFingerprint(path.EngineID, fullName),
	}, nil
}

func catalogLeafLevel(model plugin.EngineCatalogModelSpec) (plugin.EngineCatalogLevelSpec, bool) {
	for _, level := range model.Levels {
		if level.Role == plugin.EngineCatalogRoleLeaf {
			return level, true
		}
	}
	return plugin.EngineCatalogLevelSpec{}, false
}

func segmentMatchesCatalogLevel(segment plugin.EngineCatalogSegment, level plugin.EngineCatalogLevelSpec) bool {
	if segment.Term != level.Term {
		return false
	}
	if len(level.Kinds) == 0 {
		return segment.Kind == level.Term
	}
	for _, kind := range level.Kinds {
		if segment.Kind == kind {
			return true
		}
	}
	return false
}

// CatalogFullName formats the typed business segments for Meta identity lookups.
// The structural root and a connection's warehouse are never business segments.
func CatalogFullName(model plugin.EngineCatalogModelSpec, path plugin.EngineCatalogPath) (string, error) {
	if len(path.Segments) == 0 || !plugin.IsEngineCatalogRootSegment(path.Segments[0]) || path.Segments[0].Term != model.RootTerm || path.Version != model.PathVersion || path.EngineID == 0 {
		return "", fmt.Errorf("invalid catalog path for full name")
	}
	if len(path.Segments) == 1 {
		return "", nil
	}
	if CatalogPathHasProviderSpecificSegments(path) {
		return path.StoragePath(), nil
	}
	names := make([]string, 0, len(path.Segments)-1)
	for _, segment := range path.Segments[1:] {
		names = append(names, segment.Name)
	}
	return formatBusinessNames(model, names)
}

func formatBusinessNames(model plugin.EngineCatalogModelSpec, names []string) (string, error) {
	separator := "."
	if model.RootTerm == plugin.EngineCatalogTermRoot || model.RootTerm == plugin.EngineCatalogTermService {
		separator = "/"
	}
	if model.RepeatedNamespaces() {
		separator = "/"
		escaped := make([]string, len(names))
		for i, name := range names {
			escaped[i] = url.PathEscape(name)
		}
		names = escaped
	}
	for _, name := range names {
		if name == "" {
			return "", fmt.Errorf("catalog contains an empty business segment")
		}
	}
	return strings.Join(names, separator), nil
}

// FullNameForEngine resolves a locator against the registered engine's catalog model.
func (r *ResourceLocator) FullNameForEngine(engineType string) (string, error) {
	p, err := plugin.Get(engineType)
	if err != nil {
		return "", err
	}
	provider, ok := p.(plugin.EngineCatalogModelProvider)
	if !ok {
		return "", fmt.Errorf("engine %s has no catalog model", engineType)
	}
	if engineType == "git" && r.CatalogPath != nil {
		path, err := EngineCatalogPathFromLocator(provider.EngineCatalogModel(), r)
		if err != nil {
			return "", err
		}
		return CatalogFullName(provider.EngineCatalogModel(), path)
	}
	// This is a lookup candidate. Native path admission and item identity checks
	// remain at the consumer, including config checks on unsupported leaf kinds.
	return formatBusinessNames(provider.EngineCatalogModel(), r.Path)
}
