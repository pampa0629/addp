package service

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanresource"
	"gorm.io/gorm"
)

func TestResolveNodeIdentity(t *testing.T) {
	exerciseNodeIdentity(t, metatest.OpenMetadataDB(t))
}

func TestResolveGitNodeIdentity(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	const tenant, engine = 7, 249
	rootPath := gitplugin.RootPath(engine)
	namespacePath := gitplugin.NamespacePath(engine, []string{"pampa0629"})
	repositoryPath := gitplugin.RepositoryPath(engine, []string{"pampa0629"}, "gischain")
	refPath := gitplugin.RefPath(engine, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "main")
	directoryPath := gitplugin.DirectoryPath(refPath, "docs")
	create := func(parent *uint, nodeType, name, fullName string, path plugin.EngineCatalogPath) models.MetaNode {
		node := models.MetaNode{TenantID: tenant, EngineID: engine, ParentNodeID: parent, NodeType: nodeType, Name: name, FullName: fullName,
			Attributes: scanresource.FileDirectoryNodeAttributesWithCatalogPath(fullName, path)}
		if err := db.Create(&node).Error; err != nil {
			t.Fatal(err)
		}
		return node
	}
	root := create(nil, "service", "GitHub pampa0629 addp", "", rootPath)
	namespace := create(&root.ID, "namespace", "pampa0629", namespacePath.StringPath(), namespacePath)
	repository := create(&namespace.ID, "repository", "gischain", repositoryPath.StringPath(), repositoryPath)
	ref := create(&repository.ID, "ref", "branch:main", refPath.StoragePath(), refPath)
	create(&ref.ID, "dir", "docs", directoryPath.StoragePath(), directoryPath)
	svc := NewMetadataQueryService(db)
	for _, path := range []plugin.EngineCatalogPath{rootPath, namespacePath, repositoryPath, refPath, directoryPath} {
		fact, err := svc.ResolveNodeIdentity(t.Context(), tenant, authorizationfacts.NodeIdentityQuery{Target: path})
		if err != nil || !fact.Exists {
			t.Fatalf("Git node %s: %+v %v", path.StringPath(), fact, err)
		}
	}
	tag := gitplugin.RefPath(engine, []string{"pampa0629"}, "gischain", gitplugin.KindTag, "main")
	for _, other := range []plugin.EngineCatalogPath{tag, gitplugin.DirectoryPath(tag, "docs")} {
		fact, err := svc.ResolveNodeIdentity(t.Context(), tenant, authorizationfacts.NodeIdentityQuery{Target: other})
		if err != nil || fact.Exists {
			t.Fatalf("branch proved a tag %v: %+v %v", other, fact, err)
		}
	}
	create(&repository.ID, "ref", "tag:main", tag.StoragePath(), tag)
	refs, err := svc.QueryNodeIdentities(t.Context(), tenant, authorizationfacts.NodeIdentityOwnerPageQuery{NodeIdentityPageQuery: authorizationfacts.NodeIdentityPageQuery{Target: repositoryPath, Page: 1, PageSize: 100}})
	if err != nil || len(refs.Nodes) != 2 || refs.Nodes[0].Target.StoragePath() != refPath.StoragePath() || refs.Nodes[1].Target.StoragePath() != tag.StoragePath() {
		t.Fatalf("Git refs: %+v %v", refs, err)
	}
	page, err := svc.QueryNodeIdentities(t.Context(), tenant, authorizationfacts.NodeIdentityOwnerPageQuery{NodeIdentityPageQuery: authorizationfacts.NodeIdentityPageQuery{Target: rootPath, Page: 1, PageSize: 100}})
	if err != nil || page.Total != 1 || len(page.Nodes) != 1 || page.Nodes[0].Target.StringPath() != namespacePath.StringPath() {
		t.Fatalf("Git root children: %+v %v", page, err)
	}
}

func exerciseNodeIdentity(t *testing.T, db *gorm.DB) {
	t.Helper()
	const tenant = 7
	t.Run("multipart namespace uses escaped identity and direct children", func(t *testing.T) {
		const engine = 132
		ctx := context.Background()
		svc := NewMetadataQueryService(db)
		root := models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "server", Name: "Polaris"}
		if err := db.Create(&root).Error; err != nil {
			t.Fatal(err)
		}
		parent := root.ID
		q := authorizationfacts.NodeIdentityOwnerPageQuery{NodeIdentityPageQuery: authorizationfacts.NodeIdentityPageQuery{Target: plugin.EngineCatalogRootPath(plugin.IcebergCatalogModel(), engine), Page: 1, PageSize: 100}, NamespaceTerm: "namespace"}
		for i, name := range []string{"a.b", "team/data"} {
			node := models.MetaNode{TenantID: tenant, EngineID: engine, ParentNodeID: &parent, NodeType: "namespace", Name: name, FullName: []string{"a.b", "a.b/team%2Fdata"}[i]}
			if err := db.Create(&node).Error; err != nil {
				t.Fatal(err)
			}
			page, err := svc.QueryNodeIdentities(ctx, tenant, q)
			if err != nil || page.Total != 1 || page.Nodes[0].Target.Segments[i+1].Name != name {
				t.Fatalf("namespace page %+v: %v", page, err)
			}
			parent = node.ID
			q.Target = page.Nodes[0].Target
		}
		query := authorizationfacts.NodeIdentityQuery{Target: q.Target}
		if f, err := svc.ResolveNodeIdentity(ctx, tenant, query); err != nil || !f.Exists {
			t.Fatal(f, err)
		}
		if f, err := svc.ResolveNodeIdentity(ctx, tenant+1, query); err != nil || f.Exists {
			t.Fatal(f, err)
		}
		if err := db.Model(&models.MetaNode{}).Where("id=?", parent).Update("full_name", "a.b/team/data").Error; err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ResolveNodeIdentity(ctx, tenant, query); err == nil {
			t.Fatal("unescaped name accepted")
		}
	})
	for i, term := range []string{"schema", "database"} {
		engine := uint(128 + i)
		root := models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "server", Name: "PG", Attributes: models.JSONMap{"secret": "private-sentinel"}}
		if err := db.Create(&root).Error; err != nil {
			t.Fatal(err)
		}
		name := " exact.schema/ "
		node := models.MetaNode{TenantID: tenant, EngineID: engine, ParentNodeID: &root.ID, NodeType: term, Name: name, FullName: name, Attributes: root.Attributes}
		if err := db.Create(&node).Error; err != nil {
			t.Fatal(err)
		}
		ignored := models.MetaNode{TenantID: tenant, EngineID: engine, ParentNodeID: &root.ID, NodeType: "directory", Name: "not-a-PG-schema", FullName: "not-a-PG-schema"}
		if err := db.Create(&ignored).Error; err != nil {
			t.Fatal(err)
		}
		svc := NewMetadataQueryService(db)
		query := authorizationfacts.NodeIdentityQuery{Target: plugin.TabularNamespacePath(engine, term, name)}
		read := func(q authorizationfacts.NodeIdentityQuery, want bool) {
			t.Helper()
			result, err := svc.ResolveNodeIdentity(context.Background(), tenant, q)
			if err != nil || result.Exists != want || result.Validate(tenant, q) != nil {
				t.Fatalf("node=%+v err=%v want=%v", result, err, want)
			}
			encoded, _ := json.Marshal(result)
			var shape map[string]any
			if json.Unmarshal(encoded, &shape) != nil || len(shape) != 3 {
				t.Fatal("node observation leaked nonidentity columns")
			}
		}
		pageQuery := authorizationfacts.NodeIdentityOwnerPageQuery{NodeIdentityPageQuery: authorizationfacts.NodeIdentityPageQuery{Target: plugin.EngineCatalogRootPath(plugin.TabularCatalogModel(term), engine), Page: 1, PageSize: 1}, NamespaceTerm: term}
		page, err := svc.QueryNodeIdentities(context.Background(), tenant, pageQuery)
		if err != nil || page.Total != 1 || len(page.Nodes) != 1 || page.Nodes[0].Target.Segments[1].Name != name || pageQuery.ValidatePage(tenant, page) != nil {
			t.Fatalf("minimal immediate node list: %+v %v", page, err)
		}
		pageQuery.Page = 2
		if empty, err := svc.QueryNodeIdentities(context.Background(), tenant, pageQuery); err != nil || empty.Total != 1 || len(empty.Nodes) != 0 {
			t.Fatalf("node pagination: %+v %v", empty, err)
		}
		pageQuery.Page = 1
		pageQuery.Target = query.Target
		if children, err := svc.QueryNodeIdentities(context.Background(), tenant, pageQuery); err != nil || children.Total != 0 || len(children.Nodes) != 0 || !children.Parent.Exists {
			t.Fatalf("schema must not enumerate DataItems: %+v %v", children, err)
		}
		if foreign, err := svc.QueryNodeIdentities(context.Background(), tenant+1, pageQuery); err != nil || foreign.Total != 0 || foreign.Parent.Exists {
			t.Fatal("foreign node enumeration", foreign, err)
		}
		read(query, true)
		read(authorizationfacts.NodeIdentityQuery{Target: plugin.EngineCatalogRootPath(plugin.TabularCatalogModel(term), engine)}, true)
		read(authorizationfacts.NodeIdentityQuery{Target: plugin.TabularNamespacePath(engine, term, name+"suffix")}, false)
		read(authorizationfacts.NodeIdentityQuery{Target: plugin.TabularNamespacePath(engine+1, term, name)}, false)
		foreign, err := svc.ResolveNodeIdentity(context.Background(), tenant+1, query)
		if err != nil || foreign.Exists {
			t.Fatal("foreign node became visible")
		}
		if _, err := svc.ResolveNodeIdentity(context.Background(), 0, query); err == nil {
			t.Fatal("empty tenant accepted")
		}
		if err := db.Model(&node).Update("full_name", "different").Error; err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ResolveNodeIdentity(context.Background(), tenant, query); err == nil {
			t.Fatal("inconsistent typed identity accepted")
		}
		if err := db.Delete(&node).Error; err != nil {
			t.Fatal(err)
		}
		read(query, false)
		root.ID = 0
		if err := db.Create(&root).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ResolveNodeIdentity(context.Background(), tenant, query); err == nil {
			t.Fatal("ambiguous root treated as absence")
		}
	}
}

func TestNFSOrdinaryNodeIdentityExcludesWholeContainers(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	root := models.MetaNode{TenantID: 7, EngineID: 129, NodeType: "root", Name: "NFS"}
	if e := db.Create(&root).Error; e != nil {
		t.Fatal(e)
	}
	dir := models.MetaNode{TenantID: 7, EngineID: 129, ParentNodeID: &root.ID, NodeType: "dir", Name: " a.b ", FullName: " a.b "}
	if e := db.Create(&dir).Error; e != nil {
		t.Fatal(e)
	}
	whole := models.MetaNode{TenantID: 7, EngineID: 129, ParentNodeID: &dir.ID, NodeType: "dir", Name: "one.gdb", FullName: " a.b /one.gdb"}
	if e := db.Create(&whole).Error; e != nil {
		t.Fatal(e)
	}
	item := models.MetaItem{TenantID: 7, EngineID: 129, NodeID: whole.ID, Name: whole.Name, FullName: whole.FullName, ItemType: "file", Fingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Attributes: models.JSONMap{"item": map[string]any{"layout": "whole", "format": "filegdb"}}}
	if e := db.Create(&item).Error; e != nil {
		t.Fatal(e)
	}
	svc := NewMetadataQueryService(db)
	for _, target := range []plugin.EngineCatalogPath{plugin.FileDirectoryPath(129, ""), plugin.FileDirectoryPath(129, dir.FullName)} {
		q := authorizationfacts.NodeIdentityQuery{Target: target}
		got, e := svc.ResolveNodeIdentity(context.Background(), 7, q)
		if e != nil || !got.Exists {
			t.Fatalf("ordinary node: %+v %v", got, e)
		}
	}
	q := authorizationfacts.NodeIdentityQuery{Target: plugin.FileDirectoryPath(129, whole.FullName)}
	if got, e := svc.ResolveNodeIdentity(context.Background(), 7, q); e != nil || got.Exists {
		t.Fatalf("whole became a node grant: %+v %v", got, e)
	}
	pq := authorizationfacts.NodeIdentityOwnerPageQuery{NodeIdentityPageQuery: authorizationfacts.NodeIdentityPageQuery{Target: plugin.FileDirectoryPath(129, dir.FullName), Page: 1, PageSize: 100}}
	if got, e := svc.QueryNodeIdentities(context.Background(), 7, pq); e != nil || got.Total != 0 {
		t.Fatalf("whole candidate leaked: %+v %v", got, e)
	}
	pq.Target = plugin.FileDirectoryPath(129, "")
	if got, e := svc.QueryNodeIdentities(context.Background(), 7, pq); e != nil || got.Total != 1 || got.Nodes[0].Target.StringPath() != dir.FullName {
		t.Fatalf("direct node page: %+v %v", got, e)
	}
}

func TestMinIONodeIdentityAndDirectItems(t *testing.T) {
	exerciseMinIONodeIdentity(t, metatest.OpenMetadataDB(t))
}
func exerciseMinIONodeIdentity(t *testing.T, db *gorm.DB) {
	t.Helper()
	const tenant, engine = 7, 829
	root := models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "service", Name: "MinIO", FullName: ""}
	create := func(node *models.MetaNode) {
		t.Helper()
		if err := db.Create(node).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&root)
	bucket := models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "bucket", Name: "bucket", FullName: "bucket", ParentNodeID: &root.ID}
	create(&bucket)
	prefix := models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "prefix", Name: " exact.prefix ", FullName: "bucket/ exact.prefix ", ParentNodeID: &bucket.ID}
	create(&prefix)
	whole := models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "prefix", Name: "whole.parquet", FullName: "bucket/ exact.prefix /whole.parquet", ParentNodeID: &prefix.ID}
	create(&whole)
	child := models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "prefix", Name: "child", FullName: "bucket/ exact.prefix /child", ParentNodeID: &prefix.ID}
	create(&child)
	for i, row := range []models.MetaItem{
		{NodeID: prefix.ID, Name: "scene.ifc", FullName: "bucket/ exact.prefix /scene.ifc"},
		{NodeID: whole.ID, Name: whole.Name, FullName: whole.FullName, Attributes: models.JSONMap{"item": map[string]any{"layout": "whole", "format": "parquet"}}},
		{NodeID: child.ID, Name: "nested.ifc", FullName: "bucket/ exact.prefix /child/nested.ifc"},
	} {
		row.TenantID = tenant
		row.EngineID = engine
		row.ItemType = "object"
		row.Fingerprint = fmt.Sprintf("%064x", 8290+i)
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	svc := NewMetadataQueryService(db)
	targets := []plugin.EngineCatalogPath{plugin.ObjectRootPath(engine), plugin.ObjectDirectoryPath(engine, "bucket", ""), plugin.ObjectDirectoryPath(engine, "bucket", prefix.Name)}
	for i, target := range targets {
		q := authorizationfacts.NodeIdentityOwnerPageQuery{NodeIdentityPageQuery: authorizationfacts.NodeIdentityPageQuery{Target: target, Page: 1, PageSize: 100}}
		result, err := svc.QueryNodeIdentities(t.Context(), tenant, q)
		if err != nil || !result.Parent.Exists || result.Total != 1 || !result.Nodes[0].Exists {
			t.Fatalf("level%d: %+v %v", i, result, err)
		}
		result, err = svc.QueryNodeIdentities(t.Context(), tenant+1, q)
		if err != nil || result.Parent.Exists || result.Total != 0 {
			t.Fatalf("foreign tenant %+v %v", result, err)
		}
	}
	wholePath := plugin.ObjectDirectoryPath(engine, "bucket", prefix.Name+"/whole.parquet")
	fact, err := svc.ResolveNodeIdentity(t.Context(), tenant, authorizationfacts.NodeIdentityQuery{Target: wholePath})
	if err != nil || fact.Exists {
		t.Fatalf("whole prefix became node %+v %v", fact, err)
	}
	parent := targets[2]
	page, err := svc.QueryDataItemIdentities(t.Context(), tenant, authorizationfacts.IdentityQuery{EngineID: engine, Parent: &parent, Page: 1, PageSize: 100})
	if err != nil || page.Total != 2 {
		t.Fatalf("direct object/whole items %+v %v", page, err)
	}
	for _, row := range page.Data {
		if row.Name == "nested.ifc" {
			t.Fatal("descendant leaked into direct items")
		}
	}
	if err := db.Model(&prefix).Update("full_name", "bucket/other").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResolveNodeIdentity(t.Context(), tenant, authorizationfacts.NodeIdentityQuery{Target: parent}); err == nil {
		t.Fatal("changed prefix identity accepted")
	}
}
