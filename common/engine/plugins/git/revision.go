package git

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"

	"github.com/addp/common/engine/plugin"
)

// ReadRevisionFile reads a regular blob, never a link followed by a contents
// endpoint. The caller proves membership in the selected file's history.
func (p *Plugin) ReadRevisionFile(ctx context.Context, info plugin.ConnectionInfo, target plugin.EngineCatalogPath, sha string, maxBytes int64) ([]byte, error) {
	commit := plugin.EngineCatalogSegment{Term: TermRef, Kind: KindCommit, Name: sha}
	if validatePath(target) != nil || !isFile(target) || !commit.ValidGitRef() || maxBytes <= 0 {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("invalid Git revision target"))
	}
	api, err := newAPI(info, p.httpClient)
	if err != nil {
		return nil, err
	}
	repo, err := p.resolveRepository(ctx, api, target)
	if err != nil {
		return nil, err
	}
	oid, err := api.revisionBlob(ctx, repo, sha, fileRelativePath(target), maxBytes)
	if err != nil {
		return nil, err
	}
	var blob gitBlobResponse
	if api.config.provider == ProviderGitHub {
		blob, err = api.getGitHubBlob(ctx, repo, oid)
	} else {
		response, e := api.request(ctx, http.MethodGet, "/projects/"+url.PathEscape(repo.ID)+"/repository/blobs/"+oid, nil, nil)
		if e != nil {
			return nil, e
		}
		err = decodeJSON(response, &blob)
	}
	if err != nil {
		return nil, err
	}
	if blob.Size < 0 || blob.Size > maxBytes || blob.Encoding != "base64" {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnsupported, fmt.Errorf("unsupported revision blob"))
	}
	body, err := decodeContent(fileEntry{Content: blob.Content, Encoding: blob.Encoding})
	if err != nil || int64(len(body)) != blob.Size {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnavailable, fmt.Errorf("invalid revision blob"))
	}
	return body, nil
}

type revisionEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Mode string `json:"mode"`
	ID   string `json:"id"`
	SHA  string `json:"sha"`
	Size int64  `json:"size"`
}

func (a *apiClient) revisionBlob(ctx context.Context, repo repository, sha, relative string, maxBytes int64) (string, error) {
	// GitHub's contents API can resolve symlinks to a different file. Walk
	// only the requested tree chain, even when the whole repository is large.
	github := a.config.provider == ProviderGitHub
	parts := splitPath(relative)
	tree := sha
	missing := plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorNotFound, fmt.Errorf("file missing at revision"))
	unsupported := plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnsupported, fmt.Errorf("unsupported revision entry"))
	for page := 1; page <= maxCollectionSize/maxPageSize; page++ {
		var rows []revisionEntry
		wanted := relative
		if github {
			response, err := a.request(ctx, http.MethodGet, "/repos/"+escapedRepository(repo.FullPath)+"/git/trees/"+tree, nil, nil)
			if err != nil {
				return "", err
			}
			var listing struct {
				Tree      []revisionEntry `json:"tree"`
				Truncated bool            `json:"truncated"`
			}
			if err := decodeJSON(response, &listing); err != nil {
				return "", err
			}
			if listing.Truncated {
				return "", unsupported
			}
			rows = listing.Tree
			wanted = parts[0]
		} else {
			query := url.Values{"ref": {sha}, "page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(maxPageSize)}}
			if dir := path.Dir(relative); dir != "." {
				query.Set("path", dir)
			}
			response, err := a.request(ctx, http.MethodGet, "/projects/"+url.PathEscape(repo.ID)+"/repository/tree", query, nil)
			if err != nil {
				return "", err
			}
			if err := decodeJSON(response, &rows); err != nil {
				return "", err
			}
		}
		next := ""
		for _, row := range rows {
			if row.Path != wanted {
				continue
			}
			oid := row.ID
			if github {
				oid = row.SHA
			}
			if !(plugin.EngineCatalogSegment{Term: TermRef, Kind: KindCommit, Name: oid}).ValidGitRef() {
				return "", unsupported
			}
			if github && len(parts) > 1 {
				if row.Type != "tree" || row.Mode != "040000" {
					return "", unsupported
				}
				next = oid
				break
			}
			if row.Type != "blob" || (row.Mode != "100644" && row.Mode != "100755") || row.Size > maxBytes {
				return "", unsupported
			}
			return oid, nil
		}
		if github {
			if next == "" {
				return "", missing
			}
			tree, parts = next, parts[1:]
		} else if len(rows) < maxPageSize {
			return "", missing
		}
	}
	return "", unsupported
}
