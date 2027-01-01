package engineaccess

import (
	"reflect"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
)

// GitFileTarget binds authorization and provider I/O to the same scanned ref.
// A flattened filename alone cannot distinguish a branch from a tag.
func GitFileTarget(loc *resourcetree.ResourceLocator, item *models.MetaItem, tenant uint) (*plugin.EngineCatalogPath, bool) {
	if tenant == 0 || loc == nil || loc.Type != resourcetree.TypeFile || loc.NodeID != nil ||
		item == nil || item.ID == 0 || item.TenantID != tenant || item.EngineID != loc.EngineID ||
		item.ItemType != "file" || loc.ItemID != nil && *loc.ItemID != item.ID ||
		item.Fingerprint != models.GenerateItemFingerprint(item.EngineID, item.FullName) {
		return nil, false
	}
	path, ok := resourcetree.CatalogPathFromAttributes(item.Attributes)
	if !ok || !authorizationfacts.IsGitFileTarget(*path) || path.EngineID != item.EngineID ||
		path.StoragePath() != item.FullName || loc.PathString() != path.StringPath() || path.Segments[len(path.Segments)-1].Name != item.Name ||
		loc.CatalogPath != nil && !reflect.DeepEqual(path, loc.CatalogPath) {
		return nil, false
	}
	return path, true
}
