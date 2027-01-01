// Package git implements a read-only versioned-file engine backed by GitHub,
// GitLab, and compatible HTTP APIs.
package git

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/addp/common/engine/plugin"
)

type Plugin struct {
	httpClient *http.Client
	scan       *repositorySnapshot
}

// ForScan returns an isolated provider for one catalog traversal. Only the
// fully filtered repository inventory is shared. All remote reads still use
// the caller's credential, including reads of pinned commits.
func (p *Plugin) ForScan() *Plugin {
	return &Plugin{httpClient: p.httpClient, scan: &repositorySnapshot{}}
}

type repositorySnapshot struct {
	once     sync.Once
	engineID uint
	config   gitConfig
	repos    []repository
	err      error
}

func (p *Plugin) repositories(ctx context.Context, api *apiClient, engineID uint) ([]repository, error) {
	s := p.scan
	if s == nil {
		return api.listRepositories(ctx)
	}
	s.once.Do(func() {
		s.engineID, s.config = engineID, api.config
		s.repos, s.err = api.listRepositories(ctx)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := api.config
	if s.engineID != engineID || s.config.provider != c.provider || s.config.baseURL.String() != c.baseURL.String() ||
		s.config.token != c.token || s.config.accountScope != c.accountScope || !maps.Equal(s.config.repositoryAllowlist, c.repositoryAllowlist) {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("Git scan connection changed"))
	}
	return s.repos, s.err
}

func init() { plugin.Register(&Plugin{}) }

func NewWithHTTPClient(client *http.Client) *Plugin {
	return &Plugin{httpClient: client}
}

func (*Plugin) Type() string         { return Type }
func (*Plugin) DisplayName() string  { return "GitHub / GitLab" }
func (*Plugin) EngineOrigin() string { return "general" }
func (*Plugin) DefaultPort() int     { return 443 }

func (*Plugin) ConnectionSpec() plugin.ConnectionSpec {
	spec := plugin.NewConnectionSpec(
		plugin.ConnectionFieldSpec{Key: "provider", LabelKey: "storageEngine.gitProvider", Input: plugin.ConnectionFieldSelect, Required: true, Identity: true, Options: []plugin.ConnectionFieldOption{
			{Value: ProviderGitHub, LabelKey: "storageEngine.gitProviderGithub"},
			{Value: ProviderGitLab, LabelKey: "storageEngine.gitProviderGitlab"},
		}},
		plugin.ConnectionFieldSpec{Key: "base_url", LabelKey: "storageEngine.endpoint", Input: plugin.ConnectionFieldText, Identity: true, Placeholder: "https://git.example.com"},
		plugin.ConnectionFieldSpec{Key: "token", LabelKey: "storageEngine.token", Input: plugin.ConnectionFieldPassword, Required: true, Sensitive: true},
		plugin.ConnectionFieldSpec{Key: "account_scope", LabelKey: "storageEngine.gitAccountScope", Input: plugin.ConnectionFieldText, Identity: true},
		plugin.ConnectionFieldSpec{Key: "repository_allowlist", LabelKey: "storageEngine.gitRepositoryAllowlist", Input: plugin.ConnectionFieldTextarea, Rows: 3, HintKey: "storageEngine.gitRepositoryAllowlistHint"},
	)
	spec.DefaultPort = 443
	return spec
}

func (p *Plugin) RequiredFields() []string  { return p.ConnectionSpec().RequiredFields() }
func (p *Plugin) SensitiveFields() []string { return p.ConnectionSpec().SensitiveFields() }
func (p *Plugin) ConnectionIdentityFields() []string {
	return p.ConnectionSpec().IdentityFields()
}

func (*Plugin) Capabilities() plugin.EngineCapabilities {
	model := CatalogModel()
	return plugin.EngineCapabilities{
		SchemaVersion: plugin.CapabilitiesSchemaVersion,
		EngineType:    Type,
		EngineFamily:  "file",
		Storage: &plugin.StorageCapabilities{
			CatalogModel: &model,
			Catalog: &plugin.EngineCatalogCapability{
				Supported:       true,
				RealTime:        true,
				SupportsSearch:  false,
				SupportsFilter:  false,
				SystemFiltering: false,
				NodeKinds:       []string{KindNamespace, KindRepository, KindBranch, KindTag, KindCommit, KindDirectory, KindFile},
			},
			Facts: &plugin.EngineCatalogFactsCapability{
				Supported:   true,
				NativeFacts: true,
			},
			Store: &plugin.StoreCapability{
				StreamRead: true,
			},
			Semantics:    []string{TermService, TermNamespace, TermRepository, TermRef, TermDirectory, TermFile, "stream_read", "immutable_revision"},
			NotSupported: []string{"stream_write", "range_read", "range_write", "delete", "change_stream_read", "code_search"},
		},
	}
}

func (p *Plugin) StoreSemantics() plugin.StoreSemantics {
	caps := p.Capabilities()
	return plugin.StoreSemantics{Semantics: caps.Storage.Semantics, NotSupported: caps.Storage.NotSupported}
}

func (*Plugin) EngineCatalogModel() plugin.EngineCatalogModelSpec { return CatalogModel() }

func (p *Plugin) ValidateConnectionInfo(info plugin.ConnectionInfo) error {
	_, err := parseConfig(info)
	return err
}

func (p *Plugin) ProbeConnection(ctx context.Context, info plugin.ConnectionInfo) (plugin.ConnectionProbeResult, error) {
	api, err := newAPI(info, p.httpClient)
	if err != nil {
		return plugin.ConnectionProbeResult{}, err
	}
	return api.probe(ctx)
}

func (p *Plugin) TestConnection(ctx context.Context, info plugin.ConnectionInfo) error {
	_, err := p.ProbeConnection(ctx, info)
	return err
}

func (p *Plugin) ListChildren(ctx context.Context, info plugin.ConnectionInfo, parent plugin.EngineCatalogPath, opts plugin.ListOptions) ([]plugin.EngineCatalogEntry, error) {
	if err := validatePath(parent); err != nil {
		return nil, err
	}
	api, err := newAPI(info, p.httpClient)
	if err != nil {
		return nil, err
	}
	entries, err := p.listChildren(ctx, api, parent, opts.Recursive)
	if err != nil {
		return nil, err
	}
	return applyCatalogWindow(entries, opts.Offset, opts.Limit), nil
}

func (p *Plugin) listChildren(ctx context.Context, api *apiClient, parent plugin.EngineCatalogPath, recursive bool) ([]plugin.EngineCatalogEntry, error) {
	initial, err := p.listChildrenOnce(ctx, api, parent)
	if err != nil || !recursive {
		return initial, err
	}
	result := append([]plugin.EngineCatalogEntry(nil), initial...)
	queue := append([]plugin.EngineCatalogEntry(nil), initial...)
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.Role != plugin.EngineCatalogRoleBranch || current.Kind == KindFile {
			continue
		}
		children, err := p.listChildrenOnce(ctx, api, current.Path)
		if err != nil {
			return nil, err
		}
		if len(result)+len(children) > maxCollectionSize {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnavailable, fmt.Errorf("git recursive catalog exceeds budget"))
		}
		result = append(result, children...)
		queue = append(queue, children...)
	}
	return result, nil
}

func (p *Plugin) listChildrenOnce(ctx context.Context, api *apiClient, parent plugin.EngineCatalogPath) ([]plugin.EngineCatalogEntry, error) {
	if isRoot(parent) {
		repositories, err := p.repositories(ctx, api, parent.EngineID)
		if err != nil {
			return nil, err
		}
		return namespaceChildren(parent, repositories), nil
	}
	kind := pathKind(parent)
	switch kind {
	case KindNamespace:
		repositories, err := p.repositories(ctx, api, parent.EngineID)
		if err != nil {
			return nil, err
		}
		return namespaceChildren(parent, repositories), nil
	case KindRepository:
		repo, err := p.resolveRepository(ctx, api, parent)
		if err != nil {
			return nil, err
		}
		refs, err := api.listRefs(ctx, repo)
		if err != nil {
			return nil, err
		}
		entries := make([]plugin.EngineCatalogEntry, 0, len(refs))
		for _, item := range refs {
			refPath := appendSegment(parent, TermRef, item.Kind, item.Name)
			entries = append(entries, plugin.EngineCatalogEntry{Name: item.Name, Path: refPath, Term: TermRef, Kind: item.Kind, Role: plugin.EngineCatalogRoleBranch, Storage: &plugin.EngineCatalogStorageFacts{Path: refPath.StringPath(), ETag: item.SHA}})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
		return entries, nil
	case KindBranch, KindTag, KindCommit, KindDirectory:
		repo, err := p.resolveRepository(ctx, api, parent)
		if err != nil {
			return nil, err
		}
		refKind, refName, ok := refDetails(parent)
		if !ok {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git ref is missing"))
		}
		revision, err := p.resolveRevision(ctx, api, repo, refKind, refName)
		if err != nil {
			return nil, err
		}
		relative := fileRelativePath(parent)
		items, err := api.listChildren(ctx, repo, revision, relative)
		if err != nil {
			return nil, err
		}
		entries := make([]plugin.EngineCatalogEntry, 0, len(items))
		for _, item := range items {
			entryPath := parent
			role, term, entryKind := plugin.EngineCatalogRoleLeaf, TermFile, KindFile
			if item.Type == "dir" {
				role, term, entryKind = plugin.EngineCatalogRoleBranch, TermDirectory, KindDirectory
			}
			size := item.Size
			storage := &plugin.EngineCatalogStorageFacts{Name: item.Name, Path: item.Path, ETag: item.SHA, ContentType: contentType(item.Name), SizeBytes: &size}
			entries = append(entries, plugin.EngineCatalogEntry{Name: item.Name, Path: appendSegment(entryPath, term, entryKind, item.Name), Term: term, Kind: entryKind, Role: role, Storage: storage})
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].Role != entries[j].Role {
				return entries[i].Role == plugin.EngineCatalogRoleBranch
			}
			return entries[i].Name < entries[j].Name
		})
		return entries, nil
	default:
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git file has no children"))
	}
}

func namespaceChildren(parent plugin.EngineCatalogPath, repositories []repository) []plugin.EngineCatalogEntry {
	parentNamespace := namespaceFromPath(parent)
	seen := make(map[string]struct{})
	entries := make([]plugin.EngineCatalogEntry, 0)
	for _, repo := range repositories {
		if len(repo.Namespace) < len(parentNamespace) || !hasPrefix(repo.Namespace, parentNamespace) {
			continue
		}
		if len(repo.Namespace) > len(parentNamespace) {
			name := repo.Namespace[len(parentNamespace)]
			key := strings.Join(append(append([]string(nil), parentNamespace...), name), "/")
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			pathValue := appendSegment(parent, TermNamespace, KindNamespace, name)
			entries = append(entries, plugin.EngineCatalogEntry{Name: name, Path: pathValue, Term: TermNamespace, Kind: KindNamespace, Role: plugin.EngineCatalogRoleBranch, Storage: &plugin.EngineCatalogStorageFacts{Path: pathValue.StringPath()}})
			continue
		}
		if len(repo.Namespace) == len(parentNamespace) {
			pathValue := appendSegment(parent, TermRepository, KindRepository, repo.Name)
			key := pathValue.StringPath()
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			entries = append(entries, repositoryEntry(pathValue, repo))
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries
}

func repositoryEntry(pathValue plugin.EngineCatalogPath, repo repository) plugin.EngineCatalogEntry {
	return plugin.EngineCatalogEntry{Name: repo.Name, Path: pathValue, Term: TermRepository, Kind: KindRepository, Role: plugin.EngineCatalogRoleBranch, Storage: &plugin.EngineCatalogStorageFacts{Name: repo.FullPath, Path: pathValue.StringPath(), ETag: repo.ID}}
}

func namespaceFromPath(pathValue plugin.EngineCatalogPath) []string {
	result := make([]string, 0)
	for _, segment := range pathValue.Segments {
		if segment.Term == TermNamespace {
			result = append(result, segment.Name)
		}
	}
	return result
}

func hasPrefix(value, prefix []string) bool {
	if len(value) < len(prefix) {
		return false
	}
	for index := range prefix {
		if value[index] != prefix[index] {
			return false
		}
	}
	return true
}

func (p *Plugin) resolveRepository(ctx context.Context, api *apiClient, target plugin.EngineCatalogPath) (repository, error) {
	namespace, name := namespaceAndRepository(target)
	if len(namespace) == 0 || name == "" {
		return repository{}, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git repository path is invalid"))
	}
	repositories, err := p.repositories(ctx, api, target.EngineID)
	if err != nil {
		return repository{}, err
	}
	fullPath := strings.Join(append(append([]string(nil), namespace...), name), "/")
	for _, repo := range repositories {
		if repo.FullPath == fullPath || strings.EqualFold(repo.FullPath, fullPath) {
			return repo, nil
		}
	}
	return repository{}, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorNotFound, fmt.Errorf("git repository is unavailable"))
}

// resolveRevision turns a moving branch or tag into its current commit SHA
// before any tree or blob request is made. Commit paths already carry the
// immutable revision and are passed through unchanged.
func (p *Plugin) resolveRevision(ctx context.Context, api *apiClient, repo repository, refKind, refName string) (string, error) {
	if refKind == KindCommit {
		return refName, nil
	}
	refs, err := api.listRefs(ctx, repo)
	if err != nil {
		return "", err
	}
	for _, item := range refs {
		if item.Kind == refKind && item.Name == refName {
			return item.SHA, nil
		}
	}
	return "", plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorNotFound, fmt.Errorf("git ref is unavailable"))
}

func (p *Plugin) ResolvePath(ctx context.Context, info plugin.ConnectionInfo, target plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
	if err := validatePath(target); err != nil {
		return nil, err
	}
	if isRoot(target) {
		entry := plugin.EngineCatalogRootEntry(CatalogModel(), target.EngineID, "Git service")
		return &entry, nil
	}
	api, err := newAPI(info, p.httpClient)
	if err != nil {
		return nil, err
	}
	switch pathKind(target) {
	case KindNamespace:
		repositories, err := p.repositories(ctx, api, target.EngineID)
		if err != nil {
			return nil, err
		}
		wanted := namespaceFromPath(target)
		found := false
		for _, repo := range repositories {
			if hasPrefix(repo.Namespace, wanted) && len(repo.Namespace) >= len(wanted) {
				found = true
				break
			}
		}
		if !found {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorNotFound, fmt.Errorf("git namespace is unavailable"))
		}
		return &plugin.EngineCatalogEntry{Name: target.Segments[len(target.Segments)-1].Name, Path: target, Term: TermNamespace, Kind: KindNamespace, Role: plugin.EngineCatalogRoleBranch}, nil
	case KindRepository:
		repo, err := p.resolveRepository(ctx, api, target)
		if err != nil {
			return nil, err
		}
		entry := repositoryEntry(target, repo)
		return &entry, nil
	case KindBranch, KindTag, KindCommit, KindDirectory:
		repo, err := p.resolveRepository(ctx, api, target)
		if err != nil {
			return nil, err
		}
		refKind, refName, ok := refDetails(target)
		if !ok {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git ref is missing"))
		}
		revision, err := p.resolveRevision(ctx, api, repo, refKind, refName)
		if err != nil {
			return nil, err
		}
		if pathKind(target) == KindBranch || pathKind(target) == KindTag || pathKind(target) == KindCommit {
			if _, err := api.listChildren(ctx, repo, revision, ""); err != nil {
				return nil, err
			}
		}
		if pathKind(target) == KindDirectory {
			if _, err := api.listChildren(ctx, repo, revision, fileRelativePath(target)); err != nil {
				return nil, err
			}
		}
		return &plugin.EngineCatalogEntry{Name: target.Segments[len(target.Segments)-1].Name, Path: target, Term: target.Segments[len(target.Segments)-1].Term, Kind: target.Segments[len(target.Segments)-1].Kind, Role: plugin.EngineCatalogRoleBranch, Storage: &plugin.EngineCatalogStorageFacts{Path: target.StringPath()}}, nil
	case KindFile:
		repo, err := p.resolveRepository(ctx, api, target)
		if err != nil {
			return nil, err
		}
		refKind, refName, ok := refDetails(target)
		if !ok {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git ref is missing"))
		}
		revision, err := p.resolveRevision(ctx, api, repo, refKind, refName)
		if err != nil {
			return nil, err
		}
		item, err := api.getFile(ctx, repo, revision, fileRelativePath(target))
		if err != nil {
			return nil, err
		}
		size := item.Size
		entry := plugin.EngineCatalogEntry{Name: item.Name, Path: target, Term: TermFile, Kind: KindFile, Role: plugin.EngineCatalogRoleLeaf, Storage: &plugin.EngineCatalogStorageFacts{Name: item.Name, Path: item.Path, ETag: item.SHA, ContentType: contentType(item.Name), SizeBytes: &size}}
		return &entry, nil
	default:
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git path kind is unsupported"))
	}
}

func (p *Plugin) DescribeEngineCatalogFacts(ctx context.Context, info plugin.ConnectionInfo, target plugin.EngineCatalogPath, _ plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	if err := validatePath(target); err != nil {
		return nil, err
	}
	if !isFile(target) {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git facts require a file"))
	}
	api, err := newAPI(info, p.httpClient)
	if err != nil {
		return nil, err
	}
	repo, err := p.resolveRepository(ctx, api, target)
	if err != nil {
		return nil, err
	}
	refKind, refName, ok := refDetails(target)
	if !ok {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git ref is missing"))
	}
	revision, err := p.resolveRevision(ctx, api, repo, refKind, refName)
	if err != nil {
		return nil, err
	}
	item, err := api.getFile(ctx, repo, revision, fileRelativePath(target))
	if err != nil {
		return nil, err
	}
	size := item.Size
	return &plugin.EngineCatalogFacts{Path: target, Kind: KindFile, Storage: &plugin.EngineCatalogStorageFacts{Name: item.Name, Path: item.Path, ETag: item.SHA, ContentType: contentType(item.Name), Extension: strings.TrimPrefix(strings.ToLower(pathExt(item.Name)), "."), SizeBytes: &size}}, nil
}

func (p *Plugin) OpenContent(ctx context.Context, info plugin.ConnectionInfo, target plugin.EngineCatalogPath, options plugin.ReadOptions) (io.ReadCloser, error) {
	if err := validatePath(target); err != nil {
		return nil, err
	}
	if !isFile(target) {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git content requires a file"))
	}
	api, err := newAPI(info, p.httpClient)
	if err != nil {
		return nil, err
	}
	repo, err := p.resolveRepository(ctx, api, target)
	if err != nil {
		return nil, err
	}
	refKind, refName, ok := refDetails(target)
	if !ok {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git ref is missing"))
	}
	revision, err := p.resolveRevision(ctx, api, repo, refKind, refName)
	if err != nil {
		return nil, err
	}
	item, err := api.getFile(ctx, repo, revision, fileRelativePath(target))
	if err != nil {
		return nil, err
	}
	content, err := decodeContent(item)
	if err != nil {
		return nil, err
	}
	content, err = applyReadOptions(content, options)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(content)), nil
}

func (p *Plugin) ListContentRevisions(ctx context.Context, info plugin.ConnectionInfo, target plugin.EngineCatalogPath, options plugin.ContentRevisionListOptions) ([]plugin.ContentRevision, error) {
	if err := validatePath(target); err != nil {
		return nil, err
	}
	if !isFile(target) {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git history requires a file"))
	}
	api, err := newAPI(info, p.httpClient)
	if err != nil {
		return nil, err
	}
	repo, err := p.resolveRepository(ctx, api, target)
	if err != nil {
		return nil, err
	}
	refKind, refName, ok := refDetails(target)
	if !ok {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git ref is missing"))
	}
	revision := options.Ref
	if revision == "" {
		revision, err = p.resolveRevision(ctx, api, repo, refKind, refName)
		if err != nil {
			return nil, err
		}
	}
	return api.listRevisions(ctx, repo, revision, fileRelativePath(target), options)
}

func applyCatalogWindow(entries []plugin.EngineCatalogEntry, offset, limit int) []plugin.EngineCatalogEntry {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(entries) {
		return []plugin.EngineCatalogEntry{}
	}
	entries = entries[offset:]
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entries
}

func pathExt(name string) string {
	index := strings.LastIndexByte(name, '.')
	if index < 0 {
		return ""
	}
	return name[index:]
}

var (
	_ plugin.EnginePlugin               = (*Plugin)(nil)
	_ plugin.ConnectionProbeProvider    = (*Plugin)(nil)
	_ plugin.EngineCatalogModelProvider = (*Plugin)(nil)
	_ plugin.EngineCatalogProvider      = (*Plugin)(nil)
	_ plugin.EngineCatalogFactsProvider = (*Plugin)(nil)
	_ plugin.ContentReadableProvider    = (*Plugin)(nil)
	_ plugin.ContentRevisionProvider    = (*Plugin)(nil)
)
