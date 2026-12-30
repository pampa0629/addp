package git

import (
	"fmt"
	"strings"

	"github.com/addp/common/engine/plugin"
)

const (
	Type = "git"

	ProviderGitHub = "github"
	ProviderGitLab = "gitlab"

	TermService    = "service"
	TermNamespace  = "namespace"
	TermRepository = "repository"
	TermRef        = "ref"
	TermDirectory  = "directory"
	TermFile       = "file"

	KindService    = "service"
	KindNamespace  = "namespace"
	KindRepository = "repository"
	KindBranch     = "branch"
	KindTag        = "tag"
	KindCommit     = "commit"
	KindDirectory  = "directory"
	KindFile       = "file"
)

func CatalogModel() plugin.EngineCatalogModelSpec {
	return plugin.EngineCatalogModelSpec{
		PathVersion: plugin.EngineCatalogPathVersion,
		RootTerm:    TermService,
		Levels: []plugin.EngineCatalogLevelSpec{
			{Term: TermNamespace, Kinds: []string{KindNamespace}, Role: plugin.EngineCatalogRoleBranch, Repeated: true, I18nKey: plugin.EngineCatalogTermI18nKey(TermNamespace)},
			{Term: TermRepository, Kinds: []string{KindRepository}, Role: plugin.EngineCatalogRoleBranch, I18nKey: plugin.EngineCatalogTermI18nKey(TermRepository)},
			{Term: TermRef, Kinds: []string{KindBranch, KindTag, KindCommit}, Role: plugin.EngineCatalogRoleBranch, I18nKey: plugin.EngineCatalogTermI18nKey(TermRef)},
			{Term: TermDirectory, Kinds: []string{KindDirectory}, Role: plugin.EngineCatalogRoleBranch, Optional: true, Repeated: true, I18nKey: plugin.EngineCatalogTermI18nKey(TermDirectory)},
			{Term: TermFile, Kinds: []string{KindFile}, Role: plugin.EngineCatalogRoleLeaf, I18nKey: plugin.EngineCatalogTermI18nKey(TermFile)},
		},
	}
}

func RootPath(engineID uint) plugin.EngineCatalogPath {
	return plugin.EngineCatalogRootPath(CatalogModel(), engineID)
}

func appendSegment(parent plugin.EngineCatalogPath, term, kind, name string) plugin.EngineCatalogPath {
	result := plugin.EngineCatalogPath{
		Version:  parent.Version,
		EngineID: parent.EngineID,
		Segments: append([]plugin.EngineCatalogSegment(nil), parent.Segments...),
	}
	if result.Version == "" {
		result.Version = plugin.EngineCatalogPathVersion
	}
	result.Segments = append(result.Segments, plugin.EngineCatalogSegment{Term: term, Kind: kind, Name: name})
	return result
}

func NamespacePath(engineID uint, namespace []string) plugin.EngineCatalogPath {
	result := RootPath(engineID)
	for _, name := range namespace {
		if strings.TrimSpace(name) == "" {
			continue
		}
		result = appendSegment(result, TermNamespace, KindNamespace, name)
	}
	return result
}

func RepositoryPath(engineID uint, namespace []string, repository string) plugin.EngineCatalogPath {
	result := NamespacePath(engineID, namespace)
	return appendSegment(result, TermRepository, KindRepository, repository)
}

func RefPath(engineID uint, namespace []string, repository, refKind, refName string) plugin.EngineCatalogPath {
	result := RepositoryPath(engineID, namespace, repository)
	return appendSegment(result, TermRef, refKind, refName)
}

func DirectoryPath(parent plugin.EngineCatalogPath, directory string) plugin.EngineCatalogPath {
	result := parent
	for _, part := range splitPath(directory) {
		result = appendSegment(result, TermDirectory, KindDirectory, part)
	}
	return result
}

func FilePath(parent plugin.EngineCatalogPath, file string) plugin.EngineCatalogPath {
	parts := splitPath(file)
	if len(parts) == 0 {
		return parent
	}
	for _, part := range parts[:len(parts)-1] {
		parent = appendSegment(parent, TermDirectory, KindDirectory, part)
	}
	return appendSegment(parent, TermFile, KindFile, parts[len(parts)-1])
}

func splitPath(value string) []string {
	value = strings.Trim(value, "/")
	if value == "" {
		return nil
	}
	parts := strings.Split(value, "/")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" && part != "." {
			result = append(result, part)
		}
	}
	return result
}

func pathKind(pathValue plugin.EngineCatalogPath) string {
	if len(pathValue.Segments) == 0 {
		return ""
	}
	return pathValue.Segments[len(pathValue.Segments)-1].Kind
}

func isRoot(pathValue plugin.EngineCatalogPath) bool {
	return len(pathValue.Segments) == 1 && pathValue.Segments[0].Term == TermService && pathValue.Segments[0].Kind == KindService
}

func validatePath(pathValue plugin.EngineCatalogPath) error {
	invalid := func(message string) error {
		return plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, fmt.Errorf("git %s", message))
	}
	if pathValue.Version != plugin.EngineCatalogPathVersion || len(pathValue.Segments) == 0 || pathValue.Segments[0].Term != TermService || pathValue.Segments[0].Kind != KindService {
		return invalid("catalog path requires a service root")
	}
	if len(pathValue.Segments) == 1 {
		return nil
	}
	index := 1
	if pathValue.Segments[index].Term != TermNamespace || pathValue.Segments[index].Kind != KindNamespace {
		return invalid("catalog path requires at least one namespace")
	}
	for index < len(pathValue.Segments) && pathValue.Segments[index].Term == TermNamespace {
		if !validCatalogName(pathValue.Segments[index].Name, false) {
			return invalid("namespace name is empty")
		}
		index++
	}
	if index == len(pathValue.Segments) {
		return nil
	}
	if index >= len(pathValue.Segments) || pathValue.Segments[index].Term != TermRepository || pathValue.Segments[index].Kind != KindRepository || !validCatalogName(pathValue.Segments[index].Name, false) {
		return invalid("repository segment is missing")
	}
	index++
	if index == len(pathValue.Segments) {
		return nil
	}
	ref := pathValue.Segments[index]
	if ref.Term != TermRef || (ref.Kind != KindBranch && ref.Kind != KindTag && ref.Kind != KindCommit) || !validCatalogName(ref.Name, true) {
		return invalid("ref segment is invalid")
	}
	index++
	for ; index < len(pathValue.Segments); index++ {
		segment := pathValue.Segments[index]
		if index == len(pathValue.Segments)-1 && segment.Term == TermFile && segment.Kind == KindFile && validCatalogName(segment.Name, false) {
			return nil
		}
		if segment.Term != TermDirectory || segment.Kind != KindDirectory || !validCatalogName(segment.Name, false) {
			return invalid("directory or file segment is invalid")
		}
	}
	return nil
}

// validCatalogName rejects path separators and traversal spellings in physical
// tree names. Ref names may contain slashes because Git allows names such as
// feature/api, while a namespace, repository, directory, or file is one tree
// segment in the catalog model.
func validCatalogName(name string, allowRefSlash bool) bool {
	if strings.TrimSpace(name) == "" || name == "." || name == ".." || strings.IndexByte(name, 0) >= 0 {
		return false
	}
	if allowRefSlash {
		return !strings.ContainsAny(name, "\\")
	}
	return !strings.ContainsAny(name, "/\\")
}

func isFile(pathValue plugin.EngineCatalogPath) bool {
	return pathKind(pathValue) == KindFile
}

func fileRelativePath(pathValue plugin.EngineCatalogPath) string {
	refIndex := findRefIndex(pathValue)
	if refIndex < 0 || refIndex+1 >= len(pathValue.Segments) {
		return ""
	}
	parts := make([]string, 0, len(pathValue.Segments)-refIndex-1)
	for _, segment := range pathValue.Segments[refIndex+1:] {
		parts = append(parts, segment.Name)
	}
	return strings.Join(parts, "/")
}

func findRefIndex(pathValue plugin.EngineCatalogPath) int {
	for index, segment := range pathValue.Segments {
		if segment.Term == TermRef {
			return index
		}
	}
	return -1
}

func refDetails(pathValue plugin.EngineCatalogPath) (kind, name string, ok bool) {
	index := findRefIndex(pathValue)
	if index < 0 || index >= len(pathValue.Segments) {
		return "", "", false
	}
	segment := pathValue.Segments[index]
	return segment.Kind, segment.Name, true
}

func namespaceAndRepository(pathValue plugin.EngineCatalogPath) ([]string, string) {
	if len(pathValue.Segments) < 3 {
		return nil, ""
	}
	lastNamespace := len(pathValue.Segments) - 1
	for lastNamespace >= 1 && pathValue.Segments[lastNamespace].Term != TermNamespace {
		lastNamespace--
	}
	if lastNamespace < 1 {
		return nil, ""
	}
	namespace := make([]string, 0, lastNamespace)
	for _, segment := range pathValue.Segments[1 : lastNamespace+1] {
		namespace = append(namespace, segment.Name)
	}
	repositoryIndex := lastNamespace + 1
	if repositoryIndex >= len(pathValue.Segments) || pathValue.Segments[repositoryIndex].Term != TermRepository {
		return nil, ""
	}
	return namespace, pathValue.Segments[repositoryIndex].Name
}
