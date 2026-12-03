package scanresource

import (
	"context"
	"io"

	"github.com/addp/common/engine/plugin"
	commonmodels "github.com/addp/common/models"
)

// BoundRefreshReader preserves optional range reads and catalog facts while constraining
// source IO to the frozen maximum. It does not invent an Allow or a new Provider.
func BoundRefreshReader(ctx context.Context, resource *commonmodels.Engine, base plugin.ContentReadableProvider) plugin.ContentReadableProvider {
	if base == nil || (MetadataRefreshScope(ctx) == nil && !hasCommittedContentTargets(ctx)) {
		return base
	}
	reader := &refreshContentReader{ContentReadableProvider: base, scope: ctx, resource: resource}
	facts, hasFacts := base.(plugin.EngineCatalogFactsProvider)
	if ranges, ok := base.(plugin.RangeReadableProvider); ok {
		ranged := &refreshRangeReader{refreshContentReader: reader, ranges: ranges}
		if hasFacts {
			return struct {
				*refreshRangeReader
				refreshFacts
			}{ranged, refreshFacts{reader, facts}}
		}
		return ranged
	}
	if hasFacts {
		return struct {
			*refreshContentReader
			refreshFacts
		}{reader, refreshFacts{reader, facts}}
	}
	return reader
}

type refreshContentReader struct {
	plugin.ContentReadableProvider
	scope    context.Context
	resource *commonmodels.Engine
}

func (r *refreshContentReader) check(path plugin.EngineCatalogPath) error {
	if err := r.scope.Err(); err != nil {
		return err
	}
	if err := CheckRefreshContent(r.scope, path); err != nil {
		return err
	}
	return CheckCollectionRead(r.scope, r.resource)
}

func (r *refreshContentReader) OpenContent(ctx context.Context, conn plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.ReadOptions) (io.ReadCloser, error) {
	if err := r.check(path); err != nil {
		return nil, err
	}
	return r.ContentReadableProvider.OpenContent(ctx, conn, path, opts)
}

type refreshRangeReader struct {
	*refreshContentReader
	ranges plugin.RangeReadableProvider
}

func (r *refreshRangeReader) OpenRange(ctx context.Context, conn plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.ReadOptions) (io.ReadCloser, error) {
	if err := r.check(path); err != nil {
		return nil, err
	}
	return r.ranges.OpenRange(ctx, conn, path, opts)
}

type refreshFacts struct {
	reader *refreshContentReader
	facts  plugin.EngineCatalogFactsProvider
}

func (f refreshFacts) DescribeEngineCatalogFacts(ctx context.Context, conn plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	if err := f.reader.check(path); err != nil {
		return nil, err
	}
	return f.facts.DescribeEngineCatalogFacts(ctx, conn, path, opts)
}
