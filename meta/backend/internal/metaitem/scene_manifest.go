package metaitem

import (
	"context"
	"fmt"
	"io"

	"github.com/addp/common/contentio"
	"github.com/addp/common/dataitem"
	"github.com/addp/common/engine/plugin"
)

// The scene plugin can only open manifests already identified in this
// inventory. In particular S3M's List must not enumerate the source again.
type sceneManifestReader struct {
	contentio.Reader
	refs    []contentio.Ref
	readErr error
}

func (r *sceneManifestReader) List(context.Context, contentio.Ref) ([]contentio.Ref, error) {
	return r.refs, nil
}

func (r *sceneManifestReader) Open(ctx context.Context, ref contentio.Ref) (io.ReadCloser, error) {
	for _, candidate := range r.refs {
		if candidate.Path == ref.Path {
			rc, err := r.Reader.Open(ctx, ref)
			if err != nil {
				r.readErr = err
				return nil, err
			}
			return &sceneManifestStream{rc, r}, nil
		}
	}
	r.readErr = fmt.Errorf("scene manifest outside inventory")
	return nil, r.readErr
}

type sceneManifestStream struct {
	io.ReadCloser
	owner *sceneManifestReader
}

func (r *sceneManifestStream) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		r.owner.readErr = err
	}
	return n, err
}

func sceneSource(input DirectoryResolveInput, item dataitem.ResolvedItem) (plugin.ContentReadableProvider, []contentio.Ref) {
	source := input.ContentReader
	if source == nil && !input.Options.IncompleteSubtree {
		source = input.StructureReader
	}
	var refs []contentio.Ref
	for _, ref := range item.RefList {
		if ref.Role == "manifest" {
			refs = append(refs, contentio.NewRef(ref.Path, contentio.RoleMain))
		}
	}
	return source, refs
}
