package scanruntime

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"sync"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanresource"
)

// One file scan owns one snapshot. Discovery resolves each moving ref once,
// before content workers start. Only the provider sees the pinned commit.
// Meta identity and all scope checks continue to use the original typed ref.
type gitSnapshot struct {
	plugin.EngineCatalogProvider
	runtime *FilesystemCatalogRuntime
	tenant  uint
	depth   string
	force   bool
	objects map[string]string // typed path -> commit, tree or blob object ID
	reused  map[string]bool
	changes models.GitFileChanges
}

func gitRefIndex(p plugin.EngineCatalogPath) int {
	return slices.IndexFunc(p.Segments, func(s plugin.EngineCatalogSegment) bool { return s.Term == "ref" })
}

func validGitObject(id string) bool {
	return (plugin.EngineCatalogSegment{Term: "ref", Kind: "commit", Name: id}).ValidGitRef()
}

func (g *gitSnapshot) pinned(p plugin.EngineCatalogPath) (plugin.EngineCatalogPath, error) {
	i := gitRefIndex(p)
	if i < 0 || !p.Segments[i].ValidGitRef() {
		return plugin.EngineCatalogPath{}, fmt.Errorf("invalid Git scan reference")
	}
	revision := g.objects[catalogPathKey(catalogPathPrefix(p, i+1))]
	if !validGitObject(revision) {
		return plugin.EngineCatalogPath{}, fmt.Errorf("Git scan reference has no resolved commit")
	}
	p.Segments = slices.Clone(p.Segments)
	p.Segments[i] = plugin.EngineCatalogSegment{Term: "ref", Kind: "commit", Name: revision}
	return p, nil
}

func (g *gitSnapshot) ListChildren(ctx context.Context, conn plugin.ConnectionInfo, parent plugin.EngineCatalogPath, opts plugin.ListOptions) ([]plugin.EngineCatalogEntry, error) {
	key := catalogPathKey(parent)
	target := parent
	i := gitRefIndex(parent)
	if i >= 0 {
		ref := catalogPathPrefix(parent, i+1)
		refKey := catalogPathKey(ref)
		if ref.Segments[i].Kind == "commit" {
			g.objects[refKey] = ref.Segments[i].Name
		} else if g.objects[refKey] == "" {
			// A direct directory or ref request did not traverse the repository.
			repo := catalogPathPrefix(parent, i)
			if err := scanresource.CheckRefreshEnumeration(ctx, repo, false); err != nil {
				return nil, err
			}
			if _, err := g.ListChildren(ctx, conn, repo, plugin.ListOptions{}); err != nil {
				return nil, err
			}
		}
		var err error
		target, err = g.pinned(parent)
		if err != nil {
			return nil, err
		}
		// A direct directory has no parent tree entry. The commit also identifies
		// its contents, with a conservative miss if an unrelated path changes.
		if g.objects[key] == "" {
			g.objects[key] = g.objects[refKey]
		}
		if !g.force {
			matched, err := g.unchanged(ctx, parent)
			if err != nil {
				return nil, err
			}
			if matched {
				g.reused[key] = true
				return nil, nil
			}
		}
	}
	entries, err := g.EngineCatalogProvider.ListChildren(ctx, conn, target, opts)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(entries))
	for idx := range entries {
		e := &entries[idx]
		if len(e.Path.Segments) != len(parent.Segments)+1 || !catalogPathIsPrefix(target, e.Path) || e.Path.Segments[len(parent.Segments)].Name != e.Name {
			return nil, fmt.Errorf("invalid Git scan child")
		}
		if i >= 0 {
			e.Path.Segments[i] = parent.Segments[i]
		}
		if e.Term == "ref" || i >= 0 {
			childKey := catalogPathKey(e.Path)
			if seen[childKey] {
				return nil, fmt.Errorf("duplicate Git scan child")
			}
			seen[childKey] = true
			if e.Storage == nil || !validGitObject(e.Storage.ETag) {
				return nil, fmt.Errorf("Git scan entry missing object identity")
			}
			if e.Term == "ref" && g.objects[childKey] != "" && g.objects[childKey] != e.Storage.ETag {
				return nil, fmt.Errorf("Git reference moved during enumeration")
			}
			g.objects[childKey] = e.Storage.ETag
		}
	}
	return entries, nil
}

type gitSnapshotReader struct {
	plugin.ContentReadableProvider
	snapshot *gitSnapshot
}

func (r gitSnapshotReader) OpenContent(ctx context.Context, conn plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.ReadOptions) (io.ReadCloser, error) {
	pinned, err := r.snapshot.pinned(path)
	if err != nil {
		return nil, err
	}
	return r.ContentReadableProvider.OpenContent(ctx, conn, pinned, opts)
}

func (r gitSnapshotReader) DescribeEngineCatalogFacts(ctx context.Context, conn plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	pinned, err := r.snapshot.pinned(path)
	if err != nil {
		return nil, err
	}
	provider, ok := r.ContentReadableProvider.(plugin.EngineCatalogFactsProvider)
	if !ok {
		return nil, fmt.Errorf("Git scan requires catalog facts")
	}
	facts, err := provider.DescribeEngineCatalogFacts(ctx, conn, pinned, opts)
	if err != nil {
		return nil, err
	}
	if facts == nil || catalogPathKey(facts.Path) != catalogPathKey(pinned) {
		return nil, fmt.Errorf("unexpected Git catalog facts")
	}
	facts.Path = path
	return facts, nil
}

// The Git provider downloads a whole blob even for short reads. Keep one
// immutable copy per active file, never across workers, files or scans.
type gitFileReader struct {
	gitSnapshotReader
	key  string
	mu   sync.Mutex
	body *bytes.Reader
}

func (r *gitFileReader) OpenContent(ctx context.Context, conn plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.ReadOptions) (io.ReadCloser, error) {
	if opts.Offset < 0 || opts.Length < 0 || catalogPathKey(path) != r.key {
		return nil, fmt.Errorf("invalid Git file read")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.body == nil {
		stream, err := r.gitSnapshotReader.OpenContent(ctx, conn, path, plugin.ReadOptions{})
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		_, readErr := io.Copy(&buf, stream)
		closeErr := stream.Close()
		if readErr != nil {
			return nil, readErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		r.body = bytes.NewReader(buf.Bytes())
	}
	start := min(opts.Offset, r.body.Size())
	length := r.body.Size() - start
	if opts.Length > 0 {
		length = min(length, opts.Length)
	}
	return io.NopCloser(io.NewSectionReader(r.body, start, length)), nil
}
