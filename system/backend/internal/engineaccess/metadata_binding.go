package engineaccess

import (
	"context"
	"reflect"
	"time"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/resourcetree"
)

// Same trusted Meta facts and current source rule store as content checks.
// The metadata-only representation can never enter resolveReadBindings.
func (s *Service) resolveMetadataBindings(ctx context.Context, tenant int64, paths []plugin.EngineCatalogPath) ([]authorizationfacts.Binding, error) {
	return s.resolveMetadataBindingsWithIndexVersion(ctx, tenant, paths, nil, nil, nil, nil)
}

func (s *Service) resolveMetadataBindingsWithIndexVersion(ctx context.Context, tenant int64, paths []plugin.EngineCatalogPath, operationIDs []string, formats, wholeReadHashes map[string]string, singleReads map[string]authorizationfacts.Binding) ([]authorizationfacts.Binding, error) {
	if s == nil || s.authorizationFacts == nil || tenant <= 0 {
		return nil, ErrAuthorizationFactsUnavailable
	}
	result := make([]authorizationfacts.Binding, len(paths))
	fingerprints := make([]string, 0, len(paths))
	keys := make([]string, len(paths))
	for i, target := range paths {
		fingerprint, err := authorizationfacts.PrimaryCandidateFingerprint(target)
		if err != nil {
			continue
		}
		keys[i] = fingerprint
		fingerprints = append(fingerprints, fingerprint)
	}
	started := time.Now()
	factsByKey, err := s.readAuthorizationFacts(ctx, uint(tenant), fingerprints)
	if timing := managerSearchTiming(ctx); timing != nil {
		timing.metaFacts = time.Since(started)
	}
	if timing := metadataTiming(ctx); timing != nil {
		timing.facts += time.Since(started)
	}
	if err != nil {
		return nil, err
	}
	type bindingCatalog struct {
		engineType string
		model      plugin.EngineCatalogModelSpec
	}
	catalogModels := map[uint]bindingCatalog{}
	for index, target := range paths {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		facts := factsByKey[keys[index]]
		if facts == nil {
			continue
		}
		binding, err := facts.ProveMetadataTarget(target)
		if err != nil {
			continue
		}
		// The registered model is a technical fact shared only within this
		// request. Every target still proves its own exact typed identity;
		// current source rules are observed separately after these bindings.
		catalog, ok := catalogModels[target.EngineID]
		if !ok {
			engine, err := s.repository.metadataBindingEngine(ctx, tenant, int64(target.EngineID))
			if err != nil {
				return nil, err
			}
			model, err := dbbridge.EngineCatalogModel(engine.EngineType)
			if err != nil {
				continue
			}
			catalog = bindingCatalog{engineType: engine.EngineType, model: model}
			catalogModels[target.EngineID] = catalog
		}
		if !metadataTargetMatchesCatalog(catalog.engineType, catalog.model, target) {
			continue
		}
		if operationIDs != nil {
			operationIDs[index] = facts.AfterDeleteOperationID
		}
		if formats != nil && facts.NativeObjectFormat != "" {
			formats[binding.ItemFingerprint] = facts.NativeObjectFormat
		}
		if wholeReadHashes != nil && facts.WholeTableRead != nil {
			wholeReadHashes[binding.ItemFingerprint] = facts.WholeTableRead.BoundaryHash
		}
		if read := facts.SingleRead(); read != nil {
			if wholeReadHashes != nil {
				wholeReadHashes[binding.ItemFingerprint] = read.BoundaryHash
			}
			if singleReads != nil {
				singleReads[binding.ItemFingerprint] = *read
			}
		}
		result[index] = binding
	}
	return result, nil
}

// ProveMetadataTarget has already matched the complete Meta boundary. A Git
// namespace and a directory can both repeat, and names alone lose ref kind.
func metadataTargetMatchesCatalog(engineType string, model plugin.EngineCatalogModelSpec, target plugin.EngineCatalogPath) bool {
	if engineType == "git" {
		if model.PathVersion != target.Version || model.RootTerm != plugin.EngineCatalogTermService || plugin.EngineCatalogLeafTerm(model) != plugin.EngineCatalogTermFile || !authorizationfacts.IsGitFileTarget(target) {
			return false
		}
		parent := target
		parent.Segments = parent.Segments[:len(parent.Segments)-1]
		return authorizationfacts.NodeIdentityMatchesEngine(engineType, parent)
	}
	names := make([]string, 0, len(target.Segments)-1)
	for _, segment := range target.Segments[1:] {
		names = append(names, segment.Name)
	}
	canonical, err := resourcetree.EngineCatalogPathFromLocator(model, &resourcetree.ResourceLocator{EngineID: target.EngineID, Type: resourcetree.ResourceType(target.Segments[len(target.Segments)-1].Kind), Path: names})
	return err == nil && reflect.DeepEqual(canonical, target)
}
