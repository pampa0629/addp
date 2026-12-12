package scanruntime

import (
	"context"
	"fmt"

	"github.com/addp/common/engine/plugin"
	commoni18n "github.com/addp/common/middleware/i18n"
	metai18n "github.com/addp/meta/i18n"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanresource"
)

// A live Meta item may have Grants. Never infer their presence or remove
// the item on behalf of System. Surface the conflict through the scan result.
func lakeConflict(ctx context.Context, repo *metaRepo.ScanRepository, tenantID, engineID uint, root string) error {
	found, err := repo.HasItemsWithin(ctx, tenantID, engineID, root, false)
	if err != nil {
		return err
	}
	if found {
		return fmt.Errorf("%s: %w", root, commoni18n.NewMessageError(metai18n.MsgLakeConflict))
	}
	return nil
}

// Branches prove ownership even when empty. Recursive transports may also
// return only leaves; in that case the marker is a directory segment.
func objectLakeRoots(entries []plugin.EngineCatalogEntry) (map[string]bool, map[string]bool) {
	roots := map[string]bool{}
	blocked := map[string]bool{}
	for _, entry := range entries {
		p := entry.Path
		for i := 2; i < len(p.Segments); i++ {
			if i == len(p.Segments)-1 && entry.Role == plugin.EngineCatalogRoleLeaf {
				break
			}
			if !plugin.IsLakeDirectoryMarker(p.Segments[i].Name) {
				continue
			}
			p.Segments = p.Segments[:i]
			root := p.StringPath()
			if !roots[root] {
				roots[root] = true
				for ancestor := scanresource.ParentDirectory(root); ancestor != ""; ancestor = scanresource.ParentDirectory(ancestor) {
					blocked[ancestor] = true
				}
			}
			break
		}
	}
	return roots, blocked
}

func outsideLakeRoots(entries []plugin.EngineCatalogEntry, roots map[string]bool) []plugin.EngineCatalogEntry {
	leaves := entries[:0]
	for _, entry := range entries {
		if entry.Role != plugin.EngineCatalogRoleLeaf {
			continue
		}
		if len(roots) > 0 {
			dir := scanresource.ParentDirectory(entry.Path.StringPath())
			for dir != "" && !roots[dir] {
				dir = scanresource.ParentDirectory(dir)
			}
			if dir != "" {
				continue
			}
		}
		leaves = append(leaves, entry)
	}
	return leaves
}
