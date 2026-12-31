package authorizationfacts

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/addp/common/engine/plugin"
)

const MaxNodeIdentityBytes = 16 << 10
const MaxNodeIdentityPageBytes = 128 << 10

// NodeIdentityQuery identifies one owner node. It carries no ACL or source connection.
type NodeIdentityQuery struct {
	Target plugin.EngineCatalogPath `json:"target"`
}

// ValidNodeIdentityTarget checks the supported tabular, filesystem and object navigation shapes.
// Names remain opaque; a dot or slash inside a quoted schema is not a hierarchy.
func ValidNodeIdentityTarget(path plugin.EngineCatalogPath) bool {
	if path.EngineID == 0 || uint64(path.EngineID) > 1<<63-1 || len(path.Segments) < 1 || len(path.Segments) > 64 {
		return false
	}
	if IsGitNodeIdentityTarget(path) {
		return true
	}
	if path.Segments[0].Term == plugin.EngineCatalogTermService {
		if path.Segments[0] != (plugin.EngineCatalogSegment{Term: "service", Kind: "service", Name: ""}) {
			return false
		}
		for i, part := range path.Segments[1:] {
			term := plugin.EngineCatalogTermPrefix
			kind := plugin.EngineCatalogKindPrefix
			if i == 0 {
				term = plugin.EngineCatalogTermBucket
				kind = plugin.EngineCatalogKindBucket
			}
			if part.Term != term || part.Kind != kind || part.Name == "" || len(part.Name) > 4096 || !utf8.ValidString(part.Name) || strings.ContainsAny(part.Name, "/\\\x00") || part.Name == "." || part.Name == ".." {
				return false
			}
		}
		if len(path.Segments) == 1 {
			return reflect.DeepEqual(path, plugin.ObjectRootPath(path.EngineID))
		}
		names := []string{}
		for _, part := range path.Segments[2:] {
			names = append(names, part.Name)
		}
		return reflect.DeepEqual(path, plugin.ObjectDirectoryPath(path.EngineID, path.Segments[1].Name, strings.Join(names, "/")))
	}
	if path.Segments[0].Term == plugin.EngineCatalogTermRoot {
		for i, part := range path.Segments {
			if i == 0 {
				if part != (plugin.EngineCatalogSegment{Term: "root", Kind: "root", Name: ""}) {
					return false
				}
				continue
			}
			if part.Term != "directory" || part.Kind != "directory" || part.Name == "" || len(part.Name) > 4096 || !utf8.ValidString(part.Name) || strings.ContainsAny(part.Name, "/\\\x00") || part.Name == "." || part.Name == ".." {
				return false
			}
		}
		return reflect.DeepEqual(path, plugin.FileDirectoryPath(path.EngineID, path.StringPath()))
	}
	if path.Version != plugin.EngineCatalogPathVersion || path.Segments[0] != (plugin.EngineCatalogSegment{Term: "server", Kind: "server"}) {
		return false
	}
	for _, part := range path.Segments[1:] {
		limit := 4096
		switch part.Term {
		case plugin.EngineCatalogTermSchema, plugin.EngineCatalogTermDatabase:
			if len(path.Segments) != 2 {
				return false
			}
			limit = 512
		case "namespace":
			// Repeated native segments must leave room for the table leaf.
			if len(path.Segments) >= 64 {
				return false
			}
		default:
			return false
		}
		if part.Kind != plugin.EngineCatalogKindNamespace || part.Name == "" || !utf8.ValidString(part.Name) || len(part.Name) > limit || strings.ContainsRune(part.Name, 0) {
			return false
		}
	}
	return true
}

// IsGitNodeIdentityTarget recognizes Git service, namespace, repository, ref
// and directory nodes. File leaves are DataItems and therefore never node
// identity targets.
func IsGitNodeIdentityTarget(path plugin.EngineCatalogPath) bool {
	if path.Version != plugin.EngineCatalogPathVersion || path.EngineID == 0 || len(path.Segments) < 1 || len(path.Segments) > 64 {
		return false
	}
	if path.Segments[0] != (plugin.EngineCatalogSegment{Term: "service", Kind: "service", Name: ""}) {
		return false
	}
	if len(path.Segments) == 1 {
		return false
	}
	validName := func(value string, allowSlash bool) bool {
		if value == "" || value == "." || value == ".." || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return false
		}
		if allowSlash {
			return !strings.ContainsRune(value, '\\')
		}
		return !strings.ContainsAny(value, "/\\")
	}
	index := 1
	namespaces := 0
	for index < len(path.Segments) && path.Segments[index].Term == "namespace" {
		segment := path.Segments[index]
		if segment.Kind != "namespace" || !validName(segment.Name, false) {
			return false
		}
		namespaces++
		index++
	}
	if namespaces == 0 {
		return false
	}
	if index == len(path.Segments) {
		return true
	}
	repository := path.Segments[index]
	if repository.Term != "repository" || repository.Kind != "repository" || !validName(repository.Name, false) {
		return false
	}
	index++
	if index == len(path.Segments) {
		return true
	}
	ref := path.Segments[index]
	if ref.Term != "ref" || (ref.Kind != "branch" && ref.Kind != "tag" && ref.Kind != "commit") || !validName(ref.Name, true) {
		return false
	}
	index++
	for ; index < len(path.Segments); index++ {
		segment := path.Segments[index]
		if segment.Term != "directory" || segment.Kind != "directory" || !validName(segment.Name, false) {
			return false
		}
	}
	return true
}

func (q NodeIdentityQuery) Validate() error {
	if !ValidNodeIdentityTarget(q.Target) {
		return errors.New("invalid node identity target")
	}
	return nil
}

// NodeIdentity is a committed existence observation, never an access decision.
type NodeIdentity struct {
	TenantID uint                     `json:"tenant_id"`
	Target   plugin.EngineCatalogPath `json:"target"`
	Exists   bool                     `json:"exists"`
}

func (f NodeIdentity) Validate(tenantID uint, query NodeIdentityQuery) error {
	if tenantID == 0 || f.TenantID != tenantID || query.Validate() != nil || !reflect.DeepEqual(f.Target, query.Target) {
		return errors.New("invalid node identity response")
	}
	return nil
}

// NodeIdentityPageQuery lists only immediate owner nodes, never child items.
type NodeIdentityPageQuery struct {
	Target   plugin.EngineCatalogPath `json:"target"`
	Page     int                      `json:"page"`
	PageSize int                      `json:"page_size"`
}

func (q NodeIdentityPageQuery) Validate() error {
	if !ValidNodeIdentityTarget(q.Target) || q.Page < 1 || q.PageSize < 1 || q.PageSize > 100 || q.Page > int(^uint(0)>>1)/q.PageSize {
		return errors.New("invalid node identity page query")
	}
	return nil
}

// NodeIdentityOwnerPageQuery binds System's catalog namespace to its private Meta request.
type NodeIdentityOwnerPageQuery struct {
	NodeIdentityPageQuery
	NamespaceTerm string `json:"namespace_term,omitempty"`
}

func (q NodeIdentityPageQuery) ForEngine(kind string) (NodeIdentityOwnerPageQuery, error) {
	owner := NodeIdentityOwnerPageQuery{NodeIdentityPageQuery: q}
	if !NodeIdentityMatchesEngine(kind, q.Target) {
		return owner, errors.New("node path differs from engine catalog")
	}
	if q.Target.Segments[0].Term == plugin.EngineCatalogTermServer {
		model, _ := nodeGrantModel(kind)
		branch, ok := plugin.EngineCatalogFirstBusinessBranch(model)
		if !ok {
			return owner, errors.New("catalog has no namespace branch")
		}
		owner.NamespaceTerm = branch.Term
	}
	return owner, owner.Validate()
}

func (q NodeIdentityOwnerPageQuery) Validate() error {
	if err := q.NodeIdentityPageQuery.Validate(); err != nil {
		return err
	}
	if q.Target.Segments[0].Term == plugin.EngineCatalogTermServer {
		if (q.NamespaceTerm == plugin.EngineCatalogTermDatabase || q.NamespaceTerm == plugin.EngineCatalogTermSchema || q.NamespaceTerm == "namespace") &&
			(len(q.Target.Segments) == 1 || q.Target.Segments[1].Term == q.NamespaceTerm) {
			return nil
		}
	} else if q.NamespaceTerm == "" {
		return nil
	}
	return errors.New("invalid catalog namespace for node page")
}

func (q NodeIdentityOwnerPageQuery) ValidatePage(tenantID uint, page *NodeIdentityPage) error {
	if err := page.Validate(tenantID, q.NodeIdentityPageQuery); err != nil {
		return err
	}
	for _, node := range page.Nodes {
		if q.NamespaceTerm != "" && node.Target.Segments[1].Term != q.NamespaceTerm {
			return errors.New("node page differs from engine catalog")
		}
	}
	return nil
}

type NodeIdentityPage struct {
	Parent   NodeIdentity   `json:"parent"`
	Nodes    []NodeIdentity `json:"nodes"`
	Total    int            `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
}

func (p NodeIdentityPage) Validate(tenantID uint, q NodeIdentityPageQuery) error {
	if q.Validate() != nil || p.Parent.Validate(tenantID, NodeIdentityQuery{Target: q.Target}) != nil || p.Page != q.Page || p.PageSize != q.PageSize || p.Total < 0 || p.Nodes == nil {
		return errors.New("invalid node identity page")
	}
	remaining := p.Total - (q.Page-1)*q.PageSize
	if remaining < 0 {
		remaining = 0
	}
	if remaining > q.PageSize {
		remaining = q.PageSize
	}
	if len(p.Nodes) != remaining || (!p.Parent.Exists && p.Total != 0) || (q.Target.Segments[0].Term == "server" && len(q.Target.Segments) == 2 && q.Target.Segments[1].Term != "namespace" && p.Total != 0) {
		return errors.New("invalid node identity page size")
	}
	seen := make(map[string]bool, len(p.Nodes))
	for _, node := range p.Nodes {
		if !node.Exists || node.TenantID != tenantID || !ValidNodeIdentityTarget(node.Target) || node.Target.EngineID != q.Target.EngineID || len(node.Target.Segments) != len(q.Target.Segments)+1 {
			return errors.New("invalid child node identity")
		}
		for i, segment := range q.Target.Segments {
			if node.Target.Segments[i] != segment {
				return errors.New("invalid child node scope")
			}
		}
		name := node.Target.Segments[len(node.Target.Segments)-1].Name
		if seen[name] {
			return errors.New("duplicate child node identity")
		}
		seen[name] = true
	}
	return nil
}

// nodeGrantModel limits issuance to engines with a verified Meta node projection.
// The registered provider owns the path version, root and branch kinds.
func nodeGrantModel(engineType string) (plugin.EngineCatalogModelSpec, bool) {
	switch engineType {
	case "postgresql", "nfs", "minio", "gaussdb", "git", "highgo", "opengauss", "oracle", "dameng", "hdfs", "ftp", "rustfs", "mysql", "tidb", "oceanbase", "starrocks", "doris", "clickhouse", "mongodb", "iceberg_rest", "elasticsearch", "redis", "kafka":
	default:
		return plugin.EngineCatalogModelSpec{}, false
	}
	p, err := plugin.Get(engineType)
	provider, ok := p.(plugin.EngineCatalogModelProvider)
	if err != nil || !ok {
		return plugin.EngineCatalogModelSpec{}, false
	}
	model := provider.EngineCatalogModel()
	return model, model.PathVersion == plugin.EngineCatalogPathVersion && len(model.Levels) != 0
}

// RootHasDirectItems recognizes a root whose only level consists of
// DataItems. It has no namespace for Meta to enumerate below the root.
func RootHasDirectItems(engineType string) bool {
	model, ok := nodeGrantModel(engineType)
	return ok && len(model.Levels) == 1 && model.Levels[0].Role == plugin.EngineCatalogRoleLeaf
}

// NavigationRoot describes a selectable root. Meta separately proves its existence.
func NavigationRoot(engineType string, engineID uint) (plugin.EngineCatalogPath, bool) {
	model, ok := nodeGrantModel(engineType)
	if !ok || engineID == 0 {
		return plugin.EngineCatalogPath{}, false
	}
	return plugin.EngineCatalogRootPath(model, engineID), true
}

func NodeIdentityMatchesEngine(engineType string, path plugin.EngineCatalogPath) bool {
	if engineType == "git" {
		return (len(path.Segments) == 1 && path.Segments[0] == (plugin.EngineCatalogSegment{Term: "service", Kind: "service", Name: ""})) || IsGitNodeIdentityTarget(path)
	}
	model, ok := nodeGrantModel(engineType)
	if !ok || !ValidNodeIdentityTarget(path) || model.RootTerm != path.Segments[0].Term {
		return false
	}
	level := 0
	for _, part := range path.Segments[1:] {
		if level >= len(model.Levels) {
			return false
		}
		want := model.Levels[level]
		if want.Role != plugin.EngineCatalogRoleBranch || part.Term != want.Term || !slices.Contains(want.Kinds, part.Kind) {
			return false
		}
		if !want.Repeated && part.Term != plugin.EngineCatalogTermDirectory && part.Term != plugin.EngineCatalogTermPrefix {
			level++
		}
	}
	return true
}
