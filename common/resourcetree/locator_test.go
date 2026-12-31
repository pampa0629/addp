package resourcetree

import (
	"reflect"
	"testing"

	gitplugin "github.com/addp/common/engine/plugins/git"
)

func TestParseURI(t *testing.T) {
	tests := []struct {
		name      string
		uri       string
		want      *ResourceLocator
		wantError bool
	}{
		{
			name: "PostgreSQL 表",
			uri:  "addp://engine/1/path/public/users?type=table",
			want: &ResourceLocator{
				EngineID: 1,
				Path:     []string{"public", "users"},
				Type:     TypeTable,
			},
			wantError: false,
		},
		{
			name: "PostgreSQL 表 with item_id",
			uri:  "addp://engine/1/path/public/users?type=table&item_id=100",
			want: &ResourceLocator{
				EngineID: 1,
				Path:     []string{"public", "users"},
				Type:     TypeTable,
				ItemID:   uintPtr(100),
			},
			wantError: false,
		},
		{
			name: "MongoDB 集合",
			uri:  "addp://engine/2/path/business/orders?type=collection",
			want: &ResourceLocator{
				EngineID: 2,
				Path:     []string{"business", "orders"},
				Type:     TypeCollection,
			},
			wantError: false,
		},
		{
			name: "MinIO 对象",
			uri:  "addp://engine/3/path/uploads/2024/geo/data.shp?type=object",
			want: &ResourceLocator{
				EngineID: 3,
				Path:     []string{"uploads", "2024", "geo", "data.shp"},
				Type:     TypeObject,
			},
			wantError: false,
		},
		{
			name: "MinIO 目录",
			uri:  "addp://engine/3/path/uploads/2024?type=directory",
			want: &ResourceLocator{
				EngineID: 3,
				Path:     []string{"uploads", "2024"},
				Type:     TypeDirectory,
			},
			wantError: false,
		},
		{
			name: "空路径（引擎根节点）",
			uri:  "addp://engine/1/path/?type=root",
			want: &ResourceLocator{
				EngineID: 1,
				Path:     []string{},
				Type:     TypeRoot,
			},
			wantError: false,
		},
		{
			name: "空路径（server 根节点）",
			uri:  "addp://engine/1/path/?type=server",
			want: &ResourceLocator{
				EngineID: 1,
				Path:     []string{},
				Type:     TypeServer,
			},
			wantError: false,
		},
		{
			name: "空路径（service 根节点）",
			uri:  "addp://engine/3/path/?type=service",
			want: &ResourceLocator{
				EngineID: 3,
				Path:     []string{},
				Type:     TypeService,
			},
			wantError: false,
		},
		{
			name: "特殊字符（空格）",
			uri:  "addp://engine/1/path/public/user%20files?type=table",
			want: &ResourceLocator{
				EngineID: 1,
				Path:     []string{"public", "user files"},
				Type:     TypeTable,
			},
			wantError: false,
		},
		{
			name: "中文路径",
			uri:  "addp://engine/1/path/%E6%95%B0%E6%8D%AE%E5%BA%93/%E7%94%A8%E6%88%B7%E8%A1%A8?type=table",
			want: &ResourceLocator{
				EngineID: 1,
				Path:     []string{"数据库", "用户表"},
				Type:     TypeTable,
			},
			wantError: false,
		},
		{
			name:      "错误的协议",
			uri:       "http://engine/1/path/public/users?type=table",
			want:      nil,
			wantError: true,
		},
		{
			name:      "缺少 type 参数",
			uri:       "addp://engine/1/path/public/users",
			want:      nil,
			wantError: true,
		},
		{
			name:      "无效的 engine_id",
			uri:       "addp://engine/invalid/path/public/users?type=table",
			want:      nil,
			wantError: true,
		},
		{
			name:      "错误的路径格式",
			uri:       "addp://engine/1/invalid/public/users?type=table",
			want:      nil,
			wantError: true,
		},
		{
			name:      "node_id 和 item_id 互斥",
			uri:       "addp://engine/1/path/public/users?type=table&node_id=10&item_id=100",
			want:      nil,
			wantError: true,
		},
		{
			name:      "非法 item_id",
			uri:       "addp://engine/1/path/public/users?type=table&item_id=abc",
			want:      nil,
			wantError: true,
		},
		{
			name:      "非法 node_id",
			uri:       "addp://engine/1/path/public?type=schema&node_id=0",
			want:      nil,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseURI(tt.uri)
			if (err != nil) != tt.wantError {
				t.Errorf("ParseURI() error = %v, wantError %v", err, tt.wantError)
				return
			}
			if tt.wantError {
				return
			}
			if !equalResourceLocator(got, tt.want) {
				t.Errorf("ParseURI() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestToURI(t *testing.T) {
	tests := []struct {
		name string
		loc  *ResourceLocator
		want string
	}{
		{
			name: "PostgreSQL 表",
			loc: &ResourceLocator{
				EngineID: 1,
				Path:     []string{"public", "users"},
				Type:     TypeTable,
			},
			want: "addp://engine/1/path/public/users?type=table",
		},
		{
			name: "PostgreSQL 表 with item_id",
			loc: &ResourceLocator{
				EngineID: 1,
				Path:     []string{"public", "users"},
				Type:     TypeTable,
				ItemID:   uintPtr(100),
			},
			want: "addp://engine/1/path/public/users?type=table&item_id=100",
		},
		{
			name: "MinIO 深层路径",
			loc: &ResourceLocator{
				EngineID: 3,
				Path:     []string{"uploads", "2024", "geo", "data.shp"},
				Type:     TypeObject,
			},
			want: "addp://engine/3/path/uploads/2024/geo/data.shp?type=object",
		},
		{
			name: "特殊字符（空格）",
			loc: &ResourceLocator{
				EngineID: 1,
				Path:     []string{"public", "user files"},
				Type:     TypeTable,
			},
			want: "addp://engine/1/path/public/user%20files?type=table",
		},
		{
			name: "空路径 root",
			loc: &ResourceLocator{
				EngineID: 1,
				Path:     []string{},
				Type:     TypeRoot,
			},
			want: "addp://engine/1/path/?type=root",
		},
		{
			name: "空路径 service",
			loc: &ResourceLocator{
				EngineID: 3,
				Path:     []string{},
				Type:     TypeService,
			},
			want: "addp://engine/3/path/?type=service",
		},
		{
			name: "Schema 节点 with node_id",
			loc: &ResourceLocator{
				EngineID: 1,
				Path:     []string{"public"},
				Type:     TypeSchema,
				NodeID:   uintPtr(10),
			},
			want: "addp://engine/1/path/public?type=schema&node_id=10",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.loc.ToURI()
			if got != tt.want {
				t.Errorf("ToURI() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPathString(t *testing.T) {
	tests := []struct {
		name string
		loc  *ResourceLocator
		want string
	}{
		{
			name: "两级路径",
			loc: &ResourceLocator{
				Path: []string{"public", "users"},
			},
			want: "public/users",
		},
		{
			name: "四级路径",
			loc: &ResourceLocator{
				Path: []string{"uploads", "2024", "geo", "data.shp"},
			},
			want: "uploads/2024/geo/data.shp",
		},
		{
			name: "空路径",
			loc: &ResourceLocator{
				Path: []string{},
			},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.loc.PathString()
			if got != tt.want {
				t.Errorf("PathString() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFullName(t *testing.T) {
	tests := []struct {
		name string
		loc  *ResourceLocator
		want string
	}{
		{
			name: "表（schema.table 格式）",
			loc: &ResourceLocator{
				Path: []string{"public", "users"},
				Type: TypeTable,
			},
			want: "public.users",
		},
		{
			name: "集合（database.collection 格式）",
			loc: &ResourceLocator{
				Path: []string{"business", "orders"},
				Type: TypeCollection,
			},
			want: "business.orders",
		},
		{
			name: "对象（bucket/path 格式）",
			loc: &ResourceLocator{
				Path: []string{"uploads", "2024", "data.shp"},
				Type: TypeObject,
			},
			want: "uploads/2024/data.shp",
		},
		{
			name: "目录（bucket/path 格式）",
			loc: &ResourceLocator{
				Path: []string{"uploads", "2024"},
				Type: TypeDirectory,
			},
			want: "uploads/2024",
		},
		{
			name: "表（单级路径）",
			loc: &ResourceLocator{
				Path: []string{"users"},
				Type: TypeTable,
			},
			want: "users",
		},
		{
			name: "Neo4j graph canonical name",
			loc:  &ResourceLocator{Path: []string{"neo4j", "graph"}, Type: TypeGraph},
			want: "neo4j.graph",
		},
		{
			name: "opaque graph key",
			loc:  &ResourceLocator{Path: []string{"tenant.alpha/2026"}, Type: TypeGraph},
			want: "tenant.alpha/2026",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.loc.FullName()
			if got != tt.want {
				t.Errorf("FullName() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLastSegment(t *testing.T) {
	tests := []struct {
		name string
		loc  *ResourceLocator
		want string
	}{
		{
			name: "多级路径",
			loc: &ResourceLocator{
				Path: []string{"public", "users"},
			},
			want: "users",
		},
		{
			name: "单级路径",
			loc: &ResourceLocator{
				Path: []string{"public"},
			},
			want: "public",
		},
		{
			name: "空路径",
			loc: &ResourceLocator{
				Path: []string{},
			},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.loc.LastSegment()
			if got != tt.want {
				t.Errorf("LastSegment() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParentPath(t *testing.T) {
	tests := []struct {
		name string
		loc  *ResourceLocator
		want *ResourceLocator
	}{
		{
			name: "表的父路径（schema）",
			loc: &ResourceLocator{
				EngineID: 1,
				Path:     []string{"public", "users"},
				Type:     TypeTable,
			},
			want: &ResourceLocator{
				EngineID: 1,
				Path:     []string{"public"},
				Type:     TypeSchema,
			},
		},
		{
			name: "集合的父路径（database）",
			loc: &ResourceLocator{
				EngineID: 2,
				Path:     []string{"business", "orders"},
				Type:     TypeCollection,
			},
			want: &ResourceLocator{
				EngineID: 2,
				Path:     []string{"business"},
				Type:     TypeDatabase,
			},
		},
		{
			name: "对象的父路径（directory）",
			loc: &ResourceLocator{
				EngineID: 3,
				Path:     []string{"uploads", "2024", "data.shp"},
				Type:     TypeObject,
			},
			want: &ResourceLocator{
				EngineID: 3,
				Path:     []string{"uploads", "2024"},
				Type:     TypeDirectory,
			},
		},
		{
			name: "空路径",
			loc: &ResourceLocator{
				EngineID: 1,
				Path:     []string{},
				Type:     TypeDatabase,
			},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.loc.ParentPath()
			if !equalResourceLocator(got, tt.want) {
				t.Errorf("ParentPath() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestClone(t *testing.T) {
	original := &ResourceLocator{
		EngineID: 1,
		Path:     []string{"public", "users"},
		Type:     TypeTable,
		ItemID:   uintPtr(100),
	}

	cloned := original.Clone()

	// 验证值相等
	if !equalResourceLocator(original, cloned) {
		t.Errorf("Clone() = %+v, want %+v", cloned, original)
	}

	// 验证是深拷贝（修改 cloned 不影响 original）
	cloned.Path[0] = "private"
	if original.Path[0] == "private" {
		t.Error("Clone() should create a deep copy, but modifying clone affected original")
	}

	*cloned.ItemID = 200
	if *original.ItemID == 200 {
		t.Error("Clone() should create a deep copy of ItemID, but modifying clone affected original")
	}
}

func TestCloneNodeID(t *testing.T) {
	original := &ResourceLocator{
		EngineID: 1,
		Path:     []string{"public"},
		Type:     TypeSchema,
		NodeID:   uintPtr(10),
	}

	cloned := original.Clone()
	if !equalResourceLocator(original, cloned) {
		t.Errorf("Clone() = %+v, want %+v", cloned, original)
	}

	*cloned.NodeID = 20
	if *original.NodeID == 20 {
		t.Error("Clone() should create a deep copy of NodeID, but modifying clone affected original")
	}
}

func TestRoundTrip(t *testing.T) {
	// 测试 ToURI -> ParseURI 往返转换
	tests := []*ResourceLocator{
		{
			EngineID: 1,
			Path:     []string{"public", "users"},
			Type:     TypeTable,
		},
		{
			EngineID: 2,
			Path:     []string{"business", "orders"},
			Type:     TypeCollection,
			ItemID:   uintPtr(100),
		},
		{
			EngineID: 3,
			Path:     []string{"uploads", "2024", "geo", "data.shp"},
			Type:     TypeObject,
		},
		{
			EngineID: 1,
			Path:     []string{"数据库", "用户表"},
			Type:     TypeTable,
		},
	}

	for _, original := range tests {
		t.Run(original.FullName(), func(t *testing.T) {
			uri := original.ToURI()
			parsed, err := ParseURI(uri)
			if err != nil {
				t.Fatalf("ParseURI() error = %v", err)
			}
			if !equalResourceLocator(original, parsed) {
				t.Errorf("Round trip failed: original = %+v, parsed = %+v", original, parsed)
			}
		})
	}
}

// 辅助函数

func uintPtr(n uint) *uint {
	return &n
}

func equalResourceLocator(a, b *ResourceLocator) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	if a.EngineID != b.EngineID || a.Type != b.Type {
		return false
	}

	if len(a.Path) != len(b.Path) {
		return false
	}
	for i := range a.Path {
		if a.Path[i] != b.Path[i] {
			return false
		}
	}

	if (a.ItemID == nil) != (b.ItemID == nil) {
		return false
	}
	if a.ItemID != nil && *a.ItemID != *b.ItemID {
		return false
	}
	if (a.NodeID == nil) != (b.NodeID == nil) {
		return false
	}
	if a.NodeID != nil && *a.NodeID != *b.NodeID {
		return false
	}
	if !reflect.DeepEqual(a.CatalogPath, b.CatalogPath) {
		return false
	}

	return true
}

func TestIndexFullNameKeepsDotsAsOnePathSegment(t *testing.T) {
	segments := ParseFullNamePath("elasticsearch", "index", "orders.v1")
	if len(segments) != 1 || segments[0] != "orders.v1" {
		t.Fatal(segments)
	}
	loc := &ResourceLocator{EngineID: 91, Path: segments, Type: TypeIndex}
	parsed, err := ParseURI(loc.ToURI())
	if err != nil || len(parsed.Path) != 1 || parsed.Path[0] != "orders.v1" {
		t.Fatal(parsed, err)
	}
}

func TestLocatorPathSegmentsDecodeExactlyOnce(t *testing.T) {
	for _, name := range []string{"订单 100%.csv", "literal%2F.csv", "literal%2E%2E.csv", "name/with/slash", " plus+name.csv "} {
		t.Run(name, func(t *testing.T) {
			itemID := uint(20122)
			original := &ResourceLocator{EngineID: 26, Path: []string{"samples", name}, Type: TypeFile, ItemID: &itemID}
			parsed, err := ParseURI(original.ToURI())
			if err != nil {
				t.Fatal(err)
			}
			if !equalResourceLocator(original, parsed) {
				t.Fatalf("round trip changed path: %#v", parsed)
			}
		})
	}
}

func TestLocatorRoundTripPreservesStructuredGitCatalogPath(t *testing.T) {
	path := gitplugin.FilePath(gitplugin.RefPath(17, []string{"group", "sub"}, "demo", gitplugin.KindBranch, "main"), "docs/guide.md")
	original, err := LocatorFromCatalogPath(path, TypeFile, nil, uintPtr(41))
	if err != nil {
		t.Fatalf("LocatorFromCatalogPath() error = %v", err)
	}
	parsed, err := ParseURI(original.ToURI())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if !equalResourceLocator(original, parsed) {
		t.Fatalf("structured locator round trip changed value: original=%#v parsed=%#v", original, parsed)
	}
	converted, err := EngineCatalogPathFromLocator(gitplugin.CatalogModel(), parsed)
	if err != nil {
		t.Fatalf("EngineCatalogPathFromLocator() error = %v", err)
	}
	if !reflect.DeepEqual(converted, path) {
		t.Fatalf("converted catalog path = %#v, want %#v", converted, path)
	}
}

func TestEngineCatalogPathFromLocatorGitNamespace(t *testing.T) {
	loc, err := ParseURI("addp://engine/49/path/pampa0629?type=namespace")
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	got, err := EngineCatalogPathFromLocator(gitplugin.CatalogModel(), loc)
	if err != nil {
		t.Fatalf("EngineCatalogPathFromLocator() error = %v", err)
	}
	want := gitplugin.NamespacePath(49, []string{"pampa0629"})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("converted catalog path = %#v, want %#v", got, want)
	}
}
