package scanruntime

import (
	"strings"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metapath"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanresource"
)

func (s *FilesystemCatalogRuntime) ensureFilesystemScanRoot(tenantID uint, resource *commonModels.Engine, enginePlugin plugin.EnginePlugin, scanPath string) (*models.MetaNode, *models.MetaNode, error) {
	return s.ensureFilesystemScanRootWithCatalogPath(tenantID, resource, enginePlugin, scanPath, plugin.EngineCatalogPath{})
}

// parentCatalogPath returns the directory identity for an exact leaf. Keeping
// the provider path on the parent avoids replacing catalog facts with the flat
// filesystem projection during a precise content refresh.
func parentCatalogPath(path plugin.EngineCatalogPath) plugin.EngineCatalogPath {
	if path.Version != plugin.EngineCatalogPathVersion || len(path.Segments) <= 1 {
		return plugin.EngineCatalogPath{}
	}
	parent := path
	parent.Segments = append([]plugin.EngineCatalogSegment(nil), path.Segments[:len(path.Segments)-1]...)
	return parent
}

func (s *FilesystemCatalogRuntime) ensureFilesystemScanRootWithCatalogPath(tenantID uint, resource *commonModels.Engine, enginePlugin plugin.EnginePlugin, scanPath string, catalogPath plugin.EngineCatalogPath) (*models.MetaNode, *models.MetaNode, error) {
	rootNode, err := metaRepo.EnsureEngineCatalogRootNodeWithNativeName(s.repo, tenantID, resource, enginePlugin, "/")
	if err != nil {
		return nil, nil, err
	}
	scanPath = metapath.SanitizeFSPath(scanPath)
	if scanPath == "" && len(catalogPath.Segments) <= 1 {
		return rootNode, rootNode, nil
	}
	if catalogPath.Version == plugin.EngineCatalogPathVersion && len(catalogPath.Segments) > 1 {
		current := rootNode
		for i, segment := range catalogPath.Segments[1:] {
			if segment.Name == "" {
				continue
			}
			prefix := catalogPathPrefix(catalogPath, i+2)
			fullName := prefix.StoragePath()
			name := segment.Name
			if segment.Term == "ref" {
				name = segment.GitRefNodeName()
			}
			nodeType := segment.Term
			if nodeType == plugin.EngineCatalogTermDirectory {
				nodeType = "dir"
			}
			node, err := s.repo.UpsertNode(tenantID, resource.ID, current, nodeType, name, &fullName, scanresource.FileDirectoryNodeAttributesWithCatalogPath(prefix.StringPath(), prefix))
			if err != nil {
				return rootNode, nil, err
			}
			current = node
		}
		return rootNode, current, nil
	}
	current := rootNode
	parts := strings.Split(scanPath, "/")
	for i, part := range parts {
		if part == "" || part == "." {
			continue
		}
		fullName := strings.Join(parts[:i+1], "/")
		node, err := s.repo.UpsertNode(
			tenantID,
			resource.ID,
			current,
			"dir",
			part,
			&fullName,
			scanresource.FileDirectoryNodeAttributes(fullName),
		)
		if err != nil {
			return rootNode, nil, err
		}
		current = node
	}
	return rootNode, current, nil
}

func catalogPathPrefix(path plugin.EngineCatalogPath, length int) plugin.EngineCatalogPath {
	if length < 1 || length > len(path.Segments) {
		length = len(path.Segments)
	}
	copyPath := path
	copyPath.Segments = append([]plugin.EngineCatalogSegment(nil), path.Segments[:length]...)
	return copyPath
}
