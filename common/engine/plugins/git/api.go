package git

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/mimetype"
)

const (
	maxPageSize       = 100
	maxCollectionSize = 10000
	maxResponseBytes  = 64 << 20
)

type gitConfig struct {
	provider            string
	baseURL             *url.URL
	token               string
	accountScope        string
	repositoryAllowlist map[string]struct{}
}

type apiClient struct {
	config     gitConfig
	httpClient *http.Client
}

type repository struct {
	ID            string
	FullPath      string
	Name          string
	Namespace     []string
	DefaultBranch string
	Visibility    string
	Archived      bool
}

type ref struct {
	Name string
	Kind string
	SHA  string
}

type treeEntry struct {
	Name string
	Path string
	Type string
	SHA  string
	Size int64
}

type fileEntry struct {
	treeEntry
	Content  string
	Encoding string
}

type gitBlobResponse struct {
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
	Size     int64  `json:"size"`
}

func parseConfig(info plugin.ConnectionInfo) (gitConfig, error) {
	allowed := map[string]struct{}{
		"provider": {}, "base_url": {}, "token": {}, "account_scope": {}, "repository_allowlist": {},
	}
	for key := range info {
		if _, ok := allowed[key]; !ok {
			return gitConfig{}, fmt.Errorf("unknown git connection field %q", key)
		}
	}
	provider := strings.ToLower(strings.TrimSpace(plugin.GetString(info, "provider")))
	if provider != ProviderGitHub && provider != ProviderGitLab {
		return gitConfig{}, fmt.Errorf("unsupported git provider %q", provider)
	}
	token := strings.TrimSpace(plugin.GetString(info, "token"))
	if token == "" {
		return gitConfig{}, fmt.Errorf("git token is required")
	}
	baseURLText := strings.TrimSpace(plugin.GetString(info, "base_url"))
	if baseURLText == "" {
		if provider == ProviderGitHub {
			baseURLText = "https://api.github.com"
		} else {
			baseURLText = "https://gitlab.com/api/v4"
		}
	}
	baseURL, err := url.Parse(baseURLText)
	if err != nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Host == "" || baseURL.User != nil || baseURL.RawQuery != "" || baseURL.Fragment != "" {
		return gitConfig{}, fmt.Errorf("git base_url must be an HTTP(S) URL without credentials or query")
	}
	baseURL.Path = strings.TrimRight(baseURL.Path, "/")
	if provider == ProviderGitLab && baseURL.Path == "" {
		baseURL.Path = "/api/v4"
	}
	return gitConfig{
		provider:            provider,
		baseURL:             baseURL,
		token:               token,
		accountScope:        plugin.GetString(info, "account_scope"),
		repositoryAllowlist: parseAllowlist(plugin.GetString(info, "repository_allowlist")),
	}, nil
}

func parseAllowlist(raw string) map[string]struct{} {
	result := make(map[string]struct{})
	for _, value := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if value = strings.TrimSpace(value); value != "" {
			result[strings.ToLower(value)] = struct{}{}
		}
	}
	return result
}

func newAPI(info plugin.ConnectionInfo, client *http.Client) (*apiClient, error) {
	config, err := parseConfig(info)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return &apiClient{config: config, httpClient: client}, nil
}

func (a *apiClient) endpoint(endpoint string, query url.Values) string {
	value := *a.config.baseURL
	value.Path = strings.TrimRight(a.config.baseURL.Path, "/") + "/" + strings.TrimLeft(endpoint, "/")
	value.RawQuery = query.Encode()
	return value.String()
}

func (a *apiClient) request(ctx context.Context, method, endpoint string, query url.Values, headers http.Header) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, a.endpoint(endpoint, query), nil)
	if err != nil {
		return nil, err
	}
	if a.config.provider == ProviderGitHub {
		request.Header.Set("Authorization", "Bearer "+a.config.token)
		request.Header.Set("Accept", "application/vnd.github+json")
		request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	} else {
		request.Header.Set("PRIVATE-TOKEN", a.config.token)
		request.Header.Set("Accept", "application/json")
	}
	for key, values := range headers {
		for _, value := range values {
			request.Header.Add(key, value)
		}
	}
	response, err := a.httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		kind := plugin.EngineCatalogErrorUnavailable
		if response.StatusCode == http.StatusNotFound {
			kind = plugin.EngineCatalogErrorNotFound
		} else if response.StatusCode == http.StatusBadRequest {
			kind = plugin.EngineCatalogErrorInvalidPath
		} else if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusTooManyRequests {
			kind = plugin.EngineCatalogErrorUnavailable
		}
		return nil, plugin.WrapEngineCatalogError(kind, fmt.Errorf("git service returned HTTP %d", response.StatusCode))
	}
	return response, nil
}

func decodeJSON(response *http.Response, target interface{}) error {
	defer response.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes))
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode git response: %w", err)
	}
	return nil
}

func (a *apiClient) probe(ctx context.Context) (plugin.ConnectionProbeResult, error) {
	endpoint := "/user"
	response, err := a.request(ctx, http.MethodGet, endpoint, nil, nil)
	if err != nil {
		return plugin.ConnectionProbeResult{}, err
	}
	var user struct {
		Login    string `json:"login"`
		Username string `json:"username"`
	}
	if err := decodeJSON(response, &user); err != nil {
		return plugin.ConnectionProbeResult{}, err
	}
	version := response.Header.Get("X-GitLab-Version")
	if version == "" {
		version = response.Header.Get("X-GitHub-Media-Type")
	}
	if version == "" {
		version = a.config.provider + "-api"
	}
	if user.Login == "" && user.Username == "" {
		return plugin.ConnectionProbeResult{}, fmt.Errorf("git service returned no authenticated identity")
	}
	return plugin.ConnectionProbeResult{ServerVersion: version}, nil
}

func (a *apiClient) listRepositories(ctx context.Context) ([]repository, error) {
	result := make([]repository, 0)
	for page := 1; len(result) < maxCollectionSize; page++ {
		query := url.Values{}
		query.Set("per_page", strconv.Itoa(maxPageSize))
		query.Set("page", strconv.Itoa(page))
		var rows []struct {
			ID                interface{} `json:"id"`
			FullName          string      `json:"full_name"`
			PathWithNamespace string      `json:"path_with_namespace"`
			Name              string      `json:"name"`
			Path              string      `json:"path"`
			DefaultBranch     string      `json:"default_branch"`
			Visibility        string      `json:"visibility"`
			Archived          bool        `json:"archived"`
			Owner             struct {
				Login string `json:"login"`
			} `json:"owner"`
			Namespace struct {
				FullPath string `json:"full_path"`
			} `json:"namespace"`
		}
		endpoint := "/user/repos"
		if a.config.provider == ProviderGitLab {
			endpoint = "/projects"
			query.Set("membership", "true")
			query.Set("simple", "true")
		}
		response, err := a.request(ctx, http.MethodGet, endpoint, query, nil)
		if err != nil {
			return nil, err
		}
		if err := decodeJSON(response, &rows); err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			fullPath := row.FullName
			namespacePath := row.Owner.Login
			name := row.Name
			if a.config.provider == ProviderGitLab {
				fullPath = row.PathWithNamespace
				namespacePath = row.Namespace.FullPath
				name = row.Path
			}
			namespace := splitPath(namespacePath)
			if fullPath == "" && len(namespace) > 0 && name != "" {
				fullPath = strings.Join(append(append([]string(nil), namespace...), name), "/")
			}
			if len(namespace) == 0 || name == "" || fullPath == "" {
				continue
			}
			id := fmt.Sprint(row.ID)
			if !a.allowedRepository(fullPath) {
				continue
			}
			result = append(result, repository{ID: id, FullPath: fullPath, Name: name, Namespace: namespace, DefaultBranch: row.DefaultBranch, Visibility: row.Visibility, Archived: row.Archived})
		}
		if len(rows) < maxPageSize {
			break
		}
	}
	if len(result) >= maxCollectionSize {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnavailable, fmt.Errorf("git repository listing exceeds budget"))
	}
	return result, nil
}

func (a *apiClient) allowedRepository(fullPath string) bool {
	if len(a.config.repositoryAllowlist) == 0 {
		return true
	}
	_, ok := a.config.repositoryAllowlist[strings.ToLower(fullPath)]
	return ok
}

func (a *apiClient) listRefs(ctx context.Context, repo repository) ([]ref, error) {
	result := make([]ref, 0)
	for _, kind := range []string{KindBranch, KindTag} {
		for page := 1; len(result) < maxCollectionSize; page++ {
			query := url.Values{}
			query.Set("per_page", strconv.Itoa(maxPageSize))
			query.Set("page", strconv.Itoa(page))
			endpoint := ""
			if a.config.provider == ProviderGitHub {
				endpoint = "/repos/" + escapedRepository(repo.FullPath) + "/" + map[string]string{KindBranch: "branches", KindTag: "tags"}[kind]
			} else {
				endpoint = "/projects/" + url.PathEscape(repo.ID) + "/repository/" + map[string]string{KindBranch: "branches", KindTag: "tags"}[kind]
			}
			response, err := a.request(ctx, http.MethodGet, endpoint, query, nil)
			if err != nil {
				return nil, err
			}
			var rows []struct {
				Name   string `json:"name"`
				Commit struct {
					SHA string `json:"sha"`
					ID  string `json:"id"`
				} `json:"commit"`
				ID string `json:"id"`
			}
			if err := decodeJSON(response, &rows); err != nil {
				return nil, err
			}
			if len(rows) == 0 {
				break
			}
			for _, row := range rows {
				sha := row.Commit.SHA
				if sha == "" {
					sha = row.Commit.ID
				}
				if row.Name != "" && sha != "" {
					result = append(result, ref{Name: row.Name, Kind: kind, SHA: sha})
				}
			}
			if len(rows) < maxPageSize {
				break
			}
		}
	}
	if len(result) >= maxCollectionSize {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnavailable, fmt.Errorf("git ref listing exceeds budget"))
	}
	return result, nil
}

func (a *apiClient) listChildren(ctx context.Context, repo repository, revision, relative string) ([]treeEntry, error) {
	if a.config.provider == ProviderGitHub {
		query := url.Values{}
		query.Set("ref", revision)
		endpoint := "/repos/" + escapedRepository(repo.FullPath) + "/contents"
		if relative != "" {
			endpoint += "/" + escapedFilePath(relative)
		}
		response, err := a.request(ctx, http.MethodGet, endpoint, query, nil)
		if err != nil {
			return nil, err
		}
		var rows []struct {
			Name string `json:"name"`
			Path string `json:"path"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
			Size int64  `json:"size"`
		}
		if err := decodeJSON(response, &rows); err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorNotFound, fmt.Errorf("git directory is empty or unavailable"))
		}
		// GitHub's contents endpoint does not expose a page cursor for a
		// directory listing. Refuse to present a full-looking catalog when the
		// service has reached the endpoint's page-size boundary.
		if len(rows) >= maxPageSize {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnavailable, fmt.Errorf("git directory listing may be truncated at %d entries", maxPageSize))
		}
		result := make([]treeEntry, 0, len(rows))
		for _, row := range rows {
			entryType := row.Type
			if entryType != "dir" && entryType != "file" {
				entryType = "unsupported"
			}
			result = append(result, treeEntry{Name: row.Name, Path: row.Path, Type: entryType, SHA: row.SHA, Size: row.Size})
		}
		return result, nil
	}
	result := make([]treeEntry, 0)
	for page := 1; len(result) < maxCollectionSize; page++ {
		query := url.Values{}
		query.Set("ref", revision)
		query.Set("per_page", strconv.Itoa(maxPageSize))
		query.Set("page", strconv.Itoa(page))
		if relative != "" {
			query.Set("path", relative)
		}
		response, err := a.request(ctx, http.MethodGet, "/projects/"+url.PathEscape(repo.ID)+"/repository/tree", query, nil)
		if err != nil {
			return nil, err
		}
		var rows []struct {
			Name string `json:"name"`
			Path string `json:"path"`
			Type string `json:"type"`
			ID   string `json:"id"`
		}
		if err := decodeJSON(response, &rows); err != nil {
			return nil, err
		}
		for _, row := range rows {
			entryType := "unsupported"
			if row.Type == "tree" {
				entryType = "dir"
			} else if row.Type == "blob" {
				entryType = "file"
			}
			result = append(result, treeEntry{Name: row.Name, Path: row.Path, Type: entryType, SHA: row.ID})
		}
		if len(result) >= maxCollectionSize {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnavailable, fmt.Errorf("git directory listing exceeds budget"))
		}
		if len(rows) < maxPageSize {
			break
		}
	}
	return result, nil
}

func (a *apiClient) getFile(ctx context.Context, repo repository, revision, relative string) (fileEntry, error) {
	if relative == "" {
		return fileEntry{}, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git file path is empty"))
	}
	query := url.Values{}
	query.Set("ref", revision)
	if a.config.provider == ProviderGitHub {
		response, err := a.request(ctx, http.MethodGet, "/repos/"+escapedRepository(repo.FullPath)+"/contents/"+escapedFilePath(relative), query, nil)
		if err != nil {
			return fileEntry{}, err
		}
		var row struct {
			Name     string `json:"name"`
			Path     string `json:"path"`
			Type     string `json:"type"`
			SHA      string `json:"sha"`
			Size     int64  `json:"size"`
			Encoding string `json:"encoding"`
			Content  string `json:"content"`
		}
		if err := decodeJSON(response, &row); err != nil {
			return fileEntry{}, err
		}
		if row.Type != "file" {
			return fileEntry{}, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git target is not a file"))
		}
		if strings.EqualFold(strings.TrimSpace(row.Encoding), "none") {
			if row.SHA == "" {
				return fileEntry{}, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnsupported, fmt.Errorf("git file has no blob SHA for encoding %q", row.Encoding))
			}
			blob, err := a.getGitHubBlob(ctx, repo, row.SHA)
			if err != nil {
				return fileEntry{}, err
			}
			if blob.Size > 0 || row.Size == 0 {
				row.Size = blob.Size
			}
			row.Encoding = blob.Encoding
			row.Content = blob.Content
		}
		return fileEntry{treeEntry: treeEntry{Name: row.Name, Path: row.Path, Type: "file", SHA: row.SHA, Size: row.Size}, Content: row.Content, Encoding: row.Encoding}, nil
	}
	response, err := a.request(ctx, http.MethodGet, "/projects/"+url.PathEscape(repo.ID)+"/repository/files/"+escapedFilePath(relative), query, nil)
	if err != nil {
		return fileEntry{}, err
	}
	var row struct {
		FileName string `json:"file_name"`
		FilePath string `json:"file_path"`
		Size     int64  `json:"size"`
		BlobID   string `json:"blob_id"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := decodeJSON(response, &row); err != nil {
		return fileEntry{}, err
	}
	return fileEntry{treeEntry: treeEntry{Name: row.FileName, Path: row.FilePath, Type: "file", SHA: row.BlobID, Size: row.Size}, Content: row.Content, Encoding: row.Encoding}, nil
}

func (a *apiClient) getGitHubBlob(ctx context.Context, repo repository, sha string) (gitBlobResponse, error) {
	response, err := a.request(ctx, http.MethodGet, "/repos/"+escapedRepository(repo.FullPath)+"/git/blobs/"+url.PathEscape(sha), nil, nil)
	if err != nil {
		return gitBlobResponse{}, err
	}
	var row gitBlobResponse
	if err := decodeJSON(response, &row); err != nil {
		return gitBlobResponse{}, err
	}
	return row, nil
}

func (a *apiClient) listRevisions(ctx context.Context, repo repository, revision, relative string, options plugin.ContentRevisionListOptions) ([]plugin.ContentRevision, error) {
	limit, offset := options.Limit, options.Offset
	if limit == 0 {
		limit = maxPageSize
	}
	if offset < 0 || limit < 1 || limit > maxCollectionSize || offset > int(^uint(0)>>1)-limit {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("invalid history window"))
	}
	size := min(limit, maxPageSize)
	skip := offset % size
	var result []plugin.ContentRevision
	for page := offset/size + 1; len(result) < limit; page++ {
		rows, err := a.revisionPage(ctx, repo, revision, relative, page, size)
		if err != nil {
			return nil, err
		}
		if len(rows) > size {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnavailable, fmt.Errorf("invalid history page"))
		}
		if len(rows) <= skip {
			break
		}
		result = append(result, rows[skip:min(len(rows), skip+limit-len(result))]...)
		if len(rows) < size {
			break
		}
		skip = 0
	}
	return result, nil
}

func (a *apiClient) revisionPage(ctx context.Context, repo repository, revision, relative string, page, size int) ([]plugin.ContentRevision, error) {
	query := url.Values{}
	query.Set("path", relative)
	query.Set("per_page", strconv.Itoa(size))
	query.Set("page", strconv.Itoa(page))
	if revision != "" {
		if a.config.provider == ProviderGitHub {
			query.Set("sha", revision)
		} else {
			query.Set("ref_name", revision)
			query.Set("follow", "false")
		}
	}
	endpoint := ""
	if a.config.provider == ProviderGitHub {
		endpoint = "/repos/" + escapedRepository(repo.FullPath) + "/commits"
	} else {
		endpoint = "/projects/" + url.PathEscape(repo.ID) + "/repository/commits"
	}
	response, err := a.request(ctx, http.MethodGet, endpoint, query, nil)
	if err != nil {
		return nil, err
	}
	if a.config.provider == ProviderGitHub {
		var rows []struct {
			SHA     string `json:"sha"`
			Parents []struct {
				SHA string `json:"sha"`
			} `json:"parents"`
			Commit struct {
				Message string `json:"message"`
				Author  struct {
					Name  string    `json:"name"`
					Email string    `json:"email"`
					Date  time.Time `json:"date"`
				} `json:"author"`
				Committer struct {
					Name  string    `json:"name"`
					Email string    `json:"email"`
					Date  time.Time `json:"date"`
				} `json:"committer"`
			} `json:"commit"`
		}
		if err := decodeJSON(response, &rows); err != nil {
			return nil, err
		}
		result := make([]plugin.ContentRevision, 0, len(rows))
		for _, row := range rows {
			parents := make([]string, 0, len(row.Parents))
			for _, parent := range row.Parents {
				parents = append(parents, parent.SHA)
			}
			result = append(result, plugin.ContentRevision{Revision: row.SHA, ParentRevision: parents, AuthorName: row.Commit.Author.Name, AuthorEmail: row.Commit.Author.Email, CommitterName: row.Commit.Committer.Name, CommitterEmail: row.Commit.Committer.Email, Message: row.Commit.Message, CommittedAt: row.Commit.Committer.Date, Path: relative})
		}
		return result, nil
	}
	var rows []struct {
		ID             string    `json:"id"`
		ParentIDs      []string  `json:"parent_ids"`
		AuthorName     string    `json:"author_name"`
		AuthorEmail    string    `json:"author_email"`
		CommitterName  string    `json:"committer_name"`
		CommitterEmail string    `json:"committer_email"`
		Message        string    `json:"message"`
		CommittedDate  time.Time `json:"committed_date"`
	}
	if err := decodeJSON(response, &rows); err != nil {
		return nil, err
	}
	result := make([]plugin.ContentRevision, 0, len(rows))
	for _, row := range rows {
		result = append(result, plugin.ContentRevision{Revision: row.ID, ParentRevision: row.ParentIDs, AuthorName: row.AuthorName, AuthorEmail: row.AuthorEmail, CommitterName: row.CommitterName, CommitterEmail: row.CommitterEmail, Message: row.Message, CommittedAt: row.CommittedDate, Path: relative})
	}
	return result, nil
}

func escapedRepository(fullPath string) string {
	return strings.Join(splitPath(fullPath), "/")
}

func escapedFilePath(filePath string) string {
	return strings.Join(splitPath(filePath), "/")
}

func decodeContent(entry fileEntry) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(entry.Encoding)) {
	case "", "base64":
		value := strings.ReplaceAll(entry.Content, "\n", "")
		value = strings.ReplaceAll(value, "\r", "")
		content, err := base64.StdEncoding.DecodeString(value)
		if err != nil {
			return nil, fmt.Errorf("decode git file content: %w", err)
		}
		return content, nil
	case "utf-8", "utf8", "text":
		return []byte(entry.Content), nil
	default:
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnsupported, fmt.Errorf("git file encoding %q is not supported", entry.Encoding))
	}
}

func applyReadOptions(content []byte, options plugin.ReadOptions) ([]byte, error) {
	if options.Offset < 0 || options.Length < 0 {
		return nil, fmt.Errorf("git read offset and length must be non-negative")
	}
	if options.Offset > int64(len(content)) {
		return []byte{}, nil
	}
	start := int(options.Offset)
	end := len(content)
	if options.Length > 0 && options.Length < int64(end-start) {
		end = start + int(options.Length)
	}
	return content[start:end], nil
}

func contentType(fileName string) string {
	return mimetype.ByExtension(path.Ext(fileName))
}
