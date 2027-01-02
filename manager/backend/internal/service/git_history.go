package service

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/manager/internal/protection"
)

// Only the display fields of a commit are returned to the browser.
type GitRevision struct {
	SHA         string    `json:"sha"`
	Author      string    `json:"author"`
	CommittedAt time.Time `json:"committed_at"`
	Message     string    `json:"message"`
}
type GitHistoryPage struct {
	Items   []GitRevision `json:"items"`
	HasMore bool          `json:"has_more"`
}
type GitHistoryQuery struct {
	Tenant                                      uint
	Credential, Locator, ImageLocator, Revision string
	Page                                        int
}

type historyChecker interface {
	ObserveGitHistoryRead(context.Context, string, plugin.EngineCatalogPath, int64) error
}

const historyPageSize = 20

func (s *MetadataService) gitHistoryTarget(ctx context.Context, q GitHistoryQuery, locator string) (*storageRead, error) {
	target, _, err := s.resolveStorageDataItem(ctx, locator, &q.Tenant)
	if err != nil {
		return nil, err
	}
	if target.EngineType != "git" || target.engine.Version <= 0 {
		return nil, client.ErrManagerPreviewReadDenied
	}
	return s.prepareStorageRead(ctx, target, &q.Tenant, q.Credential, true, nil)
}

// The browser can select a page and a full SHA, never the provider ref.
// Look the SHA up again on that file's live history, including for embeds.
func (s *MetadataService) GitHistory(ctx context.Context, q GitHistoryQuery, gate protection.UnmanagedDataItemGate) (*GitHistoryPage, []byte, string, error) {
	checker, ok := s.objectSourceChecker.(historyChecker)
	if !ok {
		return nil, nil, "", client.ErrManagerPreviewReadUnavailable
	}
	source, err := s.gitHistoryTarget(ctx, q, q.Locator)
	if err != nil {
		return nil, nil, "", err
	}
	target := source
	if q.ImageLocator != "" {
		target, err = s.gitHistoryTarget(ctx, q, q.ImageLocator)
		if err != nil {
			return nil, nil, "", err
		}
		if !sameGitRef(*source.objectTarget, *target.objectTarget) || source.target.engine.Version != target.target.engine.Version {
			return nil, nil, "", client.ErrManagerPreviewReadDenied
		}
	}
	check := func() error {
		for _, r := range []*storageRead{source, target} {
			if err := checker.ObserveGitHistoryRead(ctx, q.Credential, *r.objectTarget, r.target.engine.Version); err != nil {
				return err
			}
			if err := protection.RequireUnmanagedDataItem(ctx, gate, q.Tenant, r.target.ItemFingerprint, time.Now().UTC()); err != nil {
				return err
			}
			if source == target {
				break
			}
		}
		return nil
	}
	if err := check(); err != nil {
		return nil, nil, "", err
	}
	registered, err := plugin.Get("git")
	if err != nil {
		return nil, nil, "", err
	}
	git, ok := registered.(*gitplugin.Plugin)
	if !ok {
		return nil, nil, "", client.ErrManagerPreviewReadUnavailable
	}
	provider := git.ForScan()
	info := plugin.ConnectionInfo(source.target.engine.ConnectionInfo)
	// Only lists need a lookahead. Rechecking content uses one aligned provider page.
	limit := historyPageSize
	if q.Revision == "" {
		limit++
	}
	rows, err := provider.ListContentRevisions(ctx, info, *source.objectTarget, plugin.ContentRevisionListOptions{Offset: (q.Page - 1) * historyPageSize, Limit: limit})
	if err != nil {
		return nil, nil, "", err
	}
	page := &GitHistoryPage{Items: make([]GitRevision, 0, len(rows)), HasMore: len(rows) > historyPageSize}
	found := false
	for _, row := range rows[:min(len(rows), historyPageSize)] {
		if !(plugin.EngineCatalogSegment{Term: "ref", Kind: "commit", Name: row.Revision}).ValidGitRef() {
			return nil, nil, "", client.ErrManagerPreviewReadUnavailable
		}
		found = found || q.Revision == row.Revision
		page.Items = append(page.Items, GitRevision{SHA: row.Revision, Author: row.AuthorName, Message: row.Message, CommittedAt: row.CommittedAt})
	}
	if err := check(); err != nil {
		return nil, nil, "", err
	}
	if q.Revision == "" {
		return page, nil, "", nil
	}
	if !found {
		return nil, nil, "", client.ErrManagerPreviewReadDenied
	}
	body, err := provider.ReadRevisionFile(ctx, info, *target.objectTarget, q.Revision, 16<<20)
	if err != nil {
		return nil, nil, "", err
	}
	mime := http.DetectContentType(body)
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
	default:
		if q.ImageLocator != "" || !utf8.Valid(body) || slices.Contains(body, byte(0)) || strings.HasPrefix(mime, "image/") {
			return nil, nil, "", plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnsupported, ErrDownloadNotSupported)
		}
		mime = "text/plain; charset=utf-8"
	}
	if err := check(); err != nil {
		return nil, nil, "", err
	}
	return nil, body, mime, nil
}

func sameGitRef(a, b plugin.EngineCatalogPath) bool {
	for i, s := range a.Segments {
		if s.Term == "ref" {
			return a.EngineID == b.EngineID && len(b.Segments) > i && slices.Equal(a.Segments[:i+1], b.Segments[:i+1])
		}
	}
	return false
}
