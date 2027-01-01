package plugin

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"unicode/utf8"
)

// GitRefStorageName is a single Meta component. The kind separator cannot
// occur in a Git ref. Escape percent first so a literal %2F survives.
func (s EngineCatalogSegment) GitRefStorageName() string {
	return s.Kind + ":" + strings.ReplaceAll(strings.ReplaceAll(s.Name, "%", "%25"), "/", "%2F")
}

// GitRefNodeName fits Meta's 255-character node key. The full identity
// stays in full_name and catalog_path. A literal colon is invalid in a ref,
// so the compact key cannot alias a short, unabridged name.
func (s EngineCatalogSegment) GitRefNodeName() string {
	name := s.GitRefStorageName()
	if utf8.RuneCountInString(name) <= 255 {
		return name
	}
	return fmt.Sprintf("%s::%x", s.Kind, sha256.Sum256([]byte(s.Name)))
}

// StoragePath keeps StringPath as the display/provider projection. A Git ref
// is one typed component, even when the name contains directory separators.
func (p EngineCatalogPath) StoragePath() string {
	if len(p.Segments) < 4 || p.Segments[0].Term != "service" || p.Segments[1].Term != "namespace" {
		return p.StringPath()
	}
	names := make([]string, 0, len(p.Segments)-1)
	for _, s := range p.Segments[1:] {
		if s.Term == "ref" {
			names = append(names, s.GitRefStorageName())
		} else {
			names = append(names, s.Name)
		}
	}
	return strings.Join(names, "/")
}

// ValidGitRef prevents a movable name from being presented as a pinned commit.
func (s EngineCatalogSegment) ValidGitRef() bool {
	if s.Term != "ref" || strings.TrimSpace(s.Name) == "" || !utf8.ValidString(s.Name) || strings.ContainsAny(s.Name, ":\\\x00") {
		return false
	}
	switch s.Kind {
	case "branch", "tag":
		for _, part := range strings.Split(s.Name, "/") {
			if part == "" || part == "." || part == ".." {
				return false
			}
		}
		return true
	case "commit":
		return (len(s.Name) == 40 || len(s.Name) == 64) && strings.Trim(s.Name, "0123456789abcdef") == ""
	}
	return false
}
