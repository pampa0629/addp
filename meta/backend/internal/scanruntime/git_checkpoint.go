package scanruntime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/addp/common/engine/plugin"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/common/resourcetree"
	"github.com/addp/meta/internal/metaattr"
	"github.com/addp/meta/internal/models"
)

// The remote object ID proves the source tree is unchanged. Check the
// corresponding local membership too: a partial scan, a precise refresh or
// a soft deletion may have changed Meta since the last complete scan.
func gitListingDigest(children map[string]string) string {
	data, _ := json.Marshal(children)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (g *gitSnapshot) checkpoint(node *models.MetaNode, d *fileDirectoryPlan) {
	i := gitRefIndex(d.catalogPath)
	if i < 0 {
		return
	}
	children := make(map[string]string, len(d.files)+len(d.subdirs))
	for _, f := range d.files {
		children["file:"+f.Name] = g.objects[catalogPathKey(f.EngineCatalogPath)]
	}
	for _, dir := range d.subdirs {
		children["dir:"+dir.Name] = g.objects[catalogPathKey(dir.EngineCatalogPath)]
	}
	metaattr.SetStorage(node.Attributes, "git_commit", g.objects[catalogPathKey(catalogPathPrefix(d.catalogPath, i+1))])
	metaattr.SetStorage(node.Attributes, "etag", g.objects[d.key])
	metaattr.SetStorage(node.Attributes, "git_listing", gitListingDigest(children))
}

func (g *gitSnapshot) storedNode(ctx context.Context, path plugin.EngineCatalogPath) (*models.MetaNode, error) {
	var node models.MetaNode
	result := g.runtime.db.WithContext(ctx).Where("tenant_id=? AND engine_id=? AND full_name=?", g.tenant, path.EngineID, path.StoragePath()).Limit(1).Find(&node)
	if result.Error != nil || result.RowsAffected != 1 {
		return nil, result.Error
	}
	stored, ok := resourcetree.CatalogPathFromAttributes(node.Attributes)
	if !ok || catalogPathKey(*stored) != catalogPathKey(path) {
		return nil, nil
	}
	return &node, nil
}

func (g *gitSnapshot) unchanged(ctx context.Context, path plugin.EngineCatalogPath) (bool, error) {
	node, err := g.storedNode(ctx, path)
	if err != nil || node == nil {
		return false, err
	}
	if commonJSON.String(node.Attributes, "storage", "etag") != g.objects[catalogPathKey(path)] {
		return false, nil
	}
	// Count only after every descendant and the parent digest have matched.
	var count int64
	match, err := g.verify(ctx, path, node, &count)
	if match {
		g.changes.Unchanged += count
		// Preserve only what finalization needs. A reused checkpoint must
		// never republish the attributes from the discovery snapshot.
		g.reused[catalogPathKey(path)] = &models.MetaNode{ID: node.ID, ScannedDepth: node.ScannedDepth}
	}
	return match, err
}

func (g *gitSnapshot) verify(ctx context.Context, path plugin.EngineCatalogPath, node *models.MetaNode, count *int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	stored, ok := resourcetree.CatalogPathFromAttributes(node.Attributes)
	if !ok || catalogPathKey(*stored) != catalogPathKey(path) || node.ScanStatus != "completed" || node.FullName != path.StoragePath() || node.EngineID != path.EngineID || node.TenantID != g.tenant {
		return false, nil
	}
	files, err := g.runtime.repo.GetItemsByNodeAndType(g.tenant, path.EngineID, node.ID, "file")
	if err != nil {
		return false, err
	}
	dirs, err := g.runtime.repo.GetChildNodes(node.ID)
	if err != nil {
		return false, err
	}
	children := make(map[string]string, len(files)+len(dirs))
	for _, f := range files {
		p, ok := resourcetree.CatalogPathFromAttributes(f.Attributes)
		if !ok || !catalogPathIsPrefix(path, *p) || len(p.Segments) != len(path.Segments)+1 || p.StoragePath() != f.FullName || p.Segments[len(path.Segments)].Name != f.Name {
			return false, nil
		}
		if g.depth == "deep" && f.ScannedDepth != models.ScannedDepthDeep {
			return false, nil
		}
		children["file:"+f.Name] = commonJSON.String(f.Attributes, "storage", "git_blob")
	}
	for _, dir := range dirs {
		p, ok := resourcetree.CatalogPathFromAttributes(dir.Attributes)
		if !ok || !catalogPathIsPrefix(path, *p) || len(p.Segments) != len(path.Segments)+1 || p.Segments[len(path.Segments)].Name != dir.Name {
			return false, nil
		}
		if match, err := g.verify(ctx, *p, dir, count); err != nil || !match {
			return false, err
		}
		children["dir:"+dir.Name] = commonJSON.String(dir.Attributes, "storage", "etag")
	}
	*count += int64(len(files))
	return len(children) == len(files)+len(dirs) && commonJSON.String(node.Attributes, "storage", "git_listing") == gitListingDigest(children), nil
}

// Depth upgrades and forced reads are work, but need not be content changes.
// A legacy or individually refreshed item may have a hash without a blob ID.
func gitFileChange(previous, current *models.MetaItem, blob string) models.GitFileChanges {
	if previous == nil {
		return models.GitFileChanges{Added: 1}
	}
	before, after := commonJSON.String(previous.Attributes, "storage", "git_blob"), blob
	if before == "" {
		before = commonJSON.String(previous.Attributes, "storage", "content_hash")
		if current == nil || before == "" {
			return models.GitFileChanges{Uncompared: 1}
		}
		after = commonJSON.String(current.Attributes, "storage", "content_hash")
		if after == "" {
			return models.GitFileChanges{Uncompared: 1}
		}
	}
	if before == after {
		return models.GitFileChanges{Unchanged: 1}
	}
	return models.GitFileChanges{Modified: 1}
}
