package resourcetree

import (
	"reflect"
	"strings"
	"testing"
	"time"

	enginePlugin "github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/common/models"
)

func TestTreeBuilderPreservesStructuredGitCatalogPathFromMetaAttributes(t *testing.T) {
	path := gitplugin.FilePath(gitplugin.RefPath(77, []string{"group"}, "demo", gitplugin.KindBranch, "feature/api"), "docs/guide.md")
	attrs := map[string]interface{}{"storage": map[string]interface{}{"catalog_path": path}}
	itemID := uint(9)
	item := models.MetaItem{ID: itemID, EngineID: 77, ItemType: "file", Name: "guide.md", FullName: path.StoragePath(), Attributes: attrs}
	nodes := NewTreeBuilder().ConvertMetaItems(&models.Engine{ID: 77, EngineType: gitplugin.Type}, []models.MetaItem{item})
	if len(nodes) != 1 {
		t.Fatalf("nodes = %d, want 1", len(nodes))
	}
	parsed, err := ParseURI(nodes[0].Locator)
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if full, err := parsed.FullNameForEngine(gitplugin.Type); err != nil || full != item.FullName || parsed.PathString() != path.StringPath() {
		t.Fatalf("Git locator round trip: %s %v", full, err)
	}
	if parsed.CatalogPath == nil || !reflect.DeepEqual(*parsed.CatalogPath, path) {
		t.Fatalf("catalog path = %#v, want %#v", parsed.CatalogPath, path)
	}
}

func TestLongGitRefNodeRetainsReadableName(t *testing.T) {
	name := strings.Repeat("feature/", 31) + "release"
	ref := gitplugin.RefPath(77, []string{"team"}, "repo", "branch", name)
	key := ref.Segments[3].GitRefNodeName()
	if len(key) > 255 || key == ref.Segments[3].GitRefStorageName() {
		t.Fatal("ref node key exceeds column")
	}
	node := &models.MetaNode{ID: 10, EngineID: 77, NodeType: "ref", Name: key, FullName: ref.StoragePath(), Attributes: models.JSONMap{"storage": map[string]any{"catalog_path": ref}}}
	got := NewTreeBuilder().convertMetaNode(&models.Engine{ID: 77, EngineType: gitplugin.Type}, node)
	if got.Label != "branch:"+name {
		t.Fatal("storage key shown as label", got.Label)
	}
}
func TestCatalogPathFromAttributesAcceptsJSONMapSections(t *testing.T) {
	path := gitplugin.FilePath(gitplugin.RefPath(77, []string{"group"}, "demo", gitplugin.KindBranch, "main"), "README.md")
	attrs := models.JSONMap{"storage": models.JSONMap{"catalog_path": path}}
	got, ok := CatalogPathFromAttributes(attrs)
	if !ok || !reflect.DeepEqual(*got, path) {
		t.Fatalf("catalog path = %#v, ok=%v, want %#v", got, ok, path)
	}
}

func TestConvertNodeType(t *testing.T) {
	tests := []struct {
		name         string
		metaNodeType string
		want         ResourceType
	}{
		{
			name:         "数据库",
			metaNodeType: "database",
			want:         TypeDatabase,
		},
		{
			name:         "Schema",
			metaNodeType: "schema",
			want:         TypeSchema,
		},
		{
			name:         "Bucket",
			metaNodeType: "bucket",
			want:         TypeBucket,
		},
		{
			name:         "对象存储前缀",
			metaNodeType: "prefix",
			want:         TypePrefix,
		},
		{
			name:         "表",
			metaNodeType: "table",
			want:         TypeTable,
		},
		{
			name:         "集合",
			metaNodeType: "collection",
			want:         TypeCollection,
		},
		{
			name:         "图整体",
			metaNodeType: "graph",
			want:         TypeGraph,
		},
		{
			name:         "对象",
			metaNodeType: "object",
			want:         TypeObject,
		},
		{
			name:         "未知类型",
			metaNodeType: "unknown_type",
			want:         TypeUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := convertNodeType(tt.metaNodeType)
			if got != tt.want {
				t.Errorf("convertNodeType(%s) = %v, want %v", tt.metaNodeType, got, tt.want)
			}
		})
	}
}

func TestParsePath(t *testing.T) {
	tests := []struct {
		name     string
		fullName string
		nodeType string
		want     []string
	}{
		{
			name:     "Schema 单级",
			fullName: "public",
			nodeType: "schema",
			want:     []string{"public"},
		},
		{
			name:     "Database 单级",
			fullName: "business",
			nodeType: "database",
			want:     []string{"business"},
		},
		{
			name:     "MinIO 多级路径",
			fullName: "uploads/2024/geo",
			nodeType: "prefix",
			want:     []string{"uploads", "2024", "geo"},
		},
		{
			name:     "Bucket",
			fullName: "my-bucket",
			nodeType: "bucket",
			want:     []string{"my-bucket"},
		},
		{
			name:     "空路径",
			fullName: "",
			nodeType: "schema",
			want:     []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parsePath(tt.fullName, tt.nodeType)
			if !equalStringSlice(got, tt.want) {
				t.Errorf("parsePath(%s, %s) = %v, want %v", tt.fullName, tt.nodeType, got, tt.want)
			}
		})
	}
}

func TestBuildFromMeta(t *testing.T) {
	builder := NewTreeBuilder()

	engine := &models.Engine{
		ID:         1,
		Name:       "PostgreSQL 主库",
		EngineType: "postgresql",
	}

	now := time.Now()
	rootID := uint(99)
	metaNodes := []*models.MetaNode{
		{
			ID:           rootID,
			EngineID:     1,
			ParentNodeID: nil,
			NodeType:     "server",
			Name:         "PostgreSQL 主库",
			FullName:     "",
			Depth:        0,
			ScanStatus:   "completed",
			ItemCount:    2,
		},
		{
			ID:             100,
			EngineID:       1,
			ParentNodeID:   &rootID,
			NodeType:       "schema",
			Name:           "public",
			FullName:       "public",
			Depth:          1,
			Path:           "public",
			ScanStatus:     "completed",
			LastScanAt:     &now,
			ItemCount:      10,
			TotalSizeBytes: 1024000,
		},
		{
			ID:             101,
			EngineID:       1,
			ParentNodeID:   &rootID,
			NodeType:       "schema",
			Name:           "private",
			FullName:       "private",
			Depth:          1,
			Path:           "private",
			ScanStatus:     "pending",
			ItemCount:      5,
			TotalSizeBytes: 512000,
		},
	}

	tree, err := builder.BuildFromMeta(engine, metaNodes, nil)
	if err != nil {
		t.Fatalf("BuildFromMeta() error = %v", err)
	}

	// 验证根节点
	if tree.Label != "PostgreSQL 主库" {
		t.Errorf("tree.Label = %s, want %s", tree.Label, "PostgreSQL 主库")
	}
	if tree.Type != "server" {
		t.Errorf("tree.Type = %s, want %s", tree.Type, "server")
	}
	if tree.Locator != "addp://engine/1/path/?type=server&node_id=99" {
		t.Errorf("tree.Locator = %s, want explicit catalog root locator", tree.Locator)
	}

	// 验证子节点数量
	if len(tree.Children) != 2 {
		t.Errorf("len(tree.Children) = %d, want 2", len(tree.Children))
	}

	// 验证第一个子节点
	if len(tree.Children) > 0 {
		child := tree.Children[0]
		if child.Label != "public" {
			t.Errorf("child.Label = %s, want %s", child.Label, "public")
		}
		if child.Type != "schema" {
			t.Errorf("child.Type = %s, want %s", child.Type, "schema")
		}

		// 验证 Locator
		expectedLocator := "addp://engine/1/path/public?type=schema&node_id=100"
		if child.Locator != expectedLocator {
			t.Errorf("child.Locator = %s, want %s", child.Locator, expectedLocator)
		}

		// 验证元数据
		if nodeID, ok := child.Metadata["node_id"].(uint); !ok || nodeID != 100 {
			t.Errorf("child.Metadata[node_id] = %v, want 100", child.Metadata["node_id"])
		}
		if itemCount, ok := child.Metadata["item_count"].(int); !ok || itemCount != 10 {
			t.Errorf("child.Metadata[item_count] = %v, want 10", child.Metadata["item_count"])
		}
	}
}

func TestBuildFromMetaFallbackRootUsesCatalogRootTermLabel(t *testing.T) {
	builder := NewTreeBuilder()
	caps := enginePlugin.NewObjectCapabilities("minio")
	capsJSON, err := enginePlugin.MarshalEngineCapabilities(caps)
	if err != nil {
		t.Fatalf("MarshalEngineCapabilities() error = %v", err)
	}
	capabilities := models.JSONString(capsJSON)

	engine := &models.Engine{
		ID:           7,
		Name:         "Object Store",
		EngineType:   "minio",
		Capabilities: &capabilities,
	}
	tree, err := builder.BuildFromMeta(engine, nil, nil)
	if err != nil {
		t.Fatalf("BuildFromMeta() error = %v", err)
	}
	if tree.Type != string(TypeService) {
		t.Fatalf("root type = %s, want %s", tree.Type, TypeService)
	}
	if tree.TypeLabel != enginePlugin.EngineCatalogTermI18nKey(string(TypeService)) {
		t.Fatalf("root type label = %s", tree.TypeLabel)
	}
}

func TestCatalogRootResourceTypePrefersCatalogModelRootTerm(t *testing.T) {
	caps := enginePlugin.NewObjectCapabilities("custom_object")
	caps.EngineFamily = "tabular"
	caps.EngineType = "postgresql"
	capsJSON, err := enginePlugin.MarshalEngineCapabilities(caps)
	if err != nil {
		t.Fatalf("MarshalEngineCapabilities() error = %v", err)
	}
	capabilities := models.JSONString(capsJSON)

	engine := &models.Engine{
		ID:           8,
		Name:         "Custom Root",
		EngineType:   "postgresql",
		Capabilities: &capabilities,
	}

	if got := EngineCatalogRootResourceType(engine); got != TypeService {
		t.Fatalf("EngineCatalogRootResourceType() = %s, want %s", got, TypeService)
	}
}

func TestCatalogRootResourceTypeUsesOceanBaseCapabilities(t *testing.T) {
	caps := enginePlugin.NewTabularCapabilities("oceanbase", enginePlugin.EngineCatalogTermDatabase, enginePlugin.TabularCapabilityOptions{})
	capsJSON, err := enginePlugin.MarshalEngineCapabilities(caps)
	if err != nil {
		t.Fatalf("MarshalEngineCapabilities() error = %v", err)
	}
	capabilities := models.JSONString(capsJSON)
	engine := &models.Engine{ID: 9, Name: "OceanBase", EngineType: "oceanbase", Capabilities: &capabilities}

	if got := EngineCatalogRootResourceType(engine); got != TypeServer {
		t.Fatalf("EngineCatalogRootResourceType() = %s, want %s", got, TypeServer)
	}
}

func TestBuildFromMetadataTreeAttachesItems(t *testing.T) {
	builder := NewTreeBuilder()
	engine := &models.Engine{
		ID:         7,
		Name:       "PostgreSQL 主库",
		EngineType: "postgresql",
	}
	schemaID := uint(11)
	rootID := uint(10)
	rowCount := int64(42)
	sizeBytes := int64(2048)
	lastModified := time.Date(2026, 5, 31, 9, 30, 0, 0, time.UTC)
	tree, err := builder.BuildFromMetadataTree(engine, &models.MetadataTree{
		TopNodes: []models.MetaNode{
			{
				ID:         rootID,
				EngineID:   7,
				NodeType:   "server",
				Name:       "PostgreSQL 主库",
				FullName:   "",
				Depth:      0,
				ItemCount:  1,
				ScanStatus: "completed",
			},
		},
		ChildNodes: []models.MetaNode{
			{
				ID:           schemaID,
				EngineID:     7,
				ParentNodeID: &rootID,
				NodeType:     "schema",
				Name:         "public",
				FullName:     "public",
				Depth:        1,
				ItemCount:    1,
				ScanStatus:   "completed",
			},
		},
		Items: []models.MetaItem{
			{
				ID:            21,
				EngineID:      7,
				NodeID:        schemaID,
				ItemType:      "table",
				Name:          "roads",
				FullName:      "public.roads",
				RowCount:      &rowCount,
				SizeBytes:     &sizeBytes,
				DataUpdatedAt: &lastModified,
				Attributes: map[string]interface{}{
					"item": map[string]interface{}{
						"data_type": "table",
					},
					"storage": map[string]interface{}{
						"physical_path": "warehouse/roads.parquet",
					},
					"type_info": map[string]interface{}{
						"table": map[string]interface{}{
							"fields": []interface{}{
								map[string]interface{}{"name": "id", "type": "integer"},
								map[string]interface{}{"name": "geom", "type": "geometry"},
							},
						},
					},
					"capabilities": map[string]interface{}{
						"spatial": map[string]interface{}{
							"geometry_columns": []interface{}{
								map[string]interface{}{"name": "geom", "geometry_type": "Polygon", "srid": 4326},
							},
							"primary_geometry_column": "geom",
						},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildFromMetadataTree() error = %v", err)
	}
	if len(tree.Children) != 1 {
		t.Fatalf("len(tree.Children) = %d, want 1", len(tree.Children))
	}
	schema := tree.Children[0]
	if len(schema.Children) != 1 {
		t.Fatalf("len(schema.Children) = %d, want 1: %#v", len(schema.Children), schema.Children)
	}
	item := schema.Children[0]
	if item.Label != "roads" || item.Type != "table" {
		t.Fatalf("item = %s/%s, want roads/table", item.Label, item.Type)
	}
	if !strings.Contains(item.Locator, "public/roads") || !strings.Contains(item.Locator, "item_id=21") {
		t.Fatalf("item locator = %q, want real item locator", item.Locator)
	}
	if got := item.Metadata["size_bytes"]; got != sizeBytes {
		t.Fatalf("item size_bytes = %#v, want %d", got, sizeBytes)
	}
	if got := item.Metadata["row_count"]; got != rowCount {
		t.Fatalf("item row_count = %#v, want %d", got, rowCount)
	}
	if got := commonJSON.Int64(item.Metadata, "type_info.table", "row_count"); got != rowCount {
		t.Fatalf("item type_info.table.row_count = %d, want %d", got, rowCount)
	}
	if got := item.Metadata["data_type"]; got != "table" {
		t.Fatalf("item data_type metadata = %#v, want table", got)
	}
	if got := item.Metadata["physical_path"]; got != "warehouse/roads.parquet" {
		t.Fatalf("item physical_path metadata = %#v, want warehouse/roads.parquet", got)
	}
	if got := item.Metadata["last_modified_at"]; got != lastModified.Format(time.RFC3339) {
		t.Fatalf("item last_modified_at metadata = %#v, want %s", got, lastModified.Format(time.RFC3339))
	}
	if got := item.Metadata["field_count"]; got != 2 {
		t.Fatalf("item field_count metadata = %#v, want 2", got)
	}
	spatial, ok := item.Metadata["spatial"].(map[string]interface{})
	if !ok {
		t.Fatalf("item spatial metadata = %#v, want map", item.Metadata["spatial"])
	}
	if spatial["primary_geometry_column"] != "geom" || spatial["geometry_type"] != "Polygon" || spatial["srid"] != 4326 {
		t.Fatalf("item spatial metadata = %#v, want primary geom Polygon SRID 4326", spatial)
	}
	geometryColumns, ok := spatial["geometry_columns"].([]string)
	if !ok || len(geometryColumns) != 1 || geometryColumns[0] != "geom" {
		t.Fatalf("item spatial geometry_columns = %#v, want [geom]", spatial["geometry_columns"])
	}
}

func TestBuildFromMetaMergesWholeScopeItemWithSamePathDirectory(t *testing.T) {
	builder := NewTreeBuilder()
	engine := &models.Engine{ID: 26, Name: "Business NFS", EngineType: "nfs"}
	parentID := uint(95)
	metaNodes := []*models.MetaNode{
		{
			ID:           parentID,
			EngineID:     26,
			ParentNodeID: nil,
			NodeType:     "dir",
			Name:         "lake",
			FullName:     "lake",
			Depth:        1,
			Path:         "lake",
			ScanStatus:   "completed",
			ItemCount:    1,
		},
	}
	items := []models.MetaItem{{
		ID: 975, EngineID: 26, NodeID: parentID, ItemType: "file", Name: "lake", FullName: "lake",
		Attributes: map[string]interface{}{
			"item":    map[string]interface{}{"layout": "whole", "data_type": "table", "format": "parquet"},
			"storage": map[string]interface{}{"physical_path": "lake"},
		},
	}}

	tree, err := builder.BuildFromMeta(engine, metaNodes, items)
	if err != nil {
		t.Fatalf("BuildFromMeta() error = %v", err)
	}
	if len(tree.Children) != 1 {
		t.Fatalf("len(tree.Children) = %d, want 1: %#v", len(tree.Children), tree.Children)
	}
	child := tree.Children[0]
	if child.Label != "lake" || child.Type != "file" {
		t.Fatalf("child = %s/%s, want lake/file", child.Label, child.Type)
	}
	if strings.Contains(child.Locator, "node_id=95") || !strings.Contains(child.Locator, "item_id=975") {
		t.Fatalf("locator = %q, want whole-scope item locator", child.Locator)
	}
	if got := child.Metadata["data_type"]; got != "table" {
		t.Fatalf("child data_type metadata = %#v, want table", got)
	}
	if got := child.Metadata["format"]; got != "parquet" {
		t.Fatalf("child format metadata = %#v, want parquet", got)
	}
	if got := child.Metadata["layout"]; got != "whole" {
		t.Fatalf("child layout metadata = %#v, want whole", got)
	}
	if got := child.Metadata["physical_path"]; got != "lake" {
		t.Fatalf("child physical_path metadata = %#v, want lake", got)
	}
}

func TestConvertMetaItemsPreservesStorageTableFullName(t *testing.T) {
	builder := NewTreeBuilder()
	items := []models.MetaItem{
		{
			ID:       42,
			EngineID: 26,
			NodeID:   7,
			ItemType: "table",
			Name:     "orders",
			FullName: "lake/warehouse/orders",
			Attributes: map[string]interface{}{
				"item": map[string]interface{}{
					"layout":    "whole",
					"data_type": "table",
					"format":    "parquet",
				},
			},
		},
	}

	nodes := builder.ConvertMetaItems(&models.Engine{ID: 26, EngineType: "nfs"}, items)
	if len(nodes) != 1 {
		t.Fatalf("len(nodes) = %d, want 1", len(nodes))
	}
	node := nodes[0]
	if node.Locator != "addp://engine/26/path/lake%2Fwarehouse%2Forders?type=table&item_id=42" {
		t.Fatalf("item locator = %q", node.Locator)
	}
	if node.Metadata["item_id"] != uint(42) || node.HasChildren {
		t.Fatalf("item identity or leaf semantics lost: %#v", node)
	}

}

func TestBuildFromMetaKeepsObjectPrefixLocatorType(t *testing.T) {
	builder := NewTreeBuilder()
	engine := &models.Engine{
		ID:         9,
		Name:       "Object Store",
		EngineType: "s3",
	}
	rootID := uint(1)
	bucketID := uint(2)
	tree, err := builder.BuildFromMeta(engine, []*models.MetaNode{
		{ID: rootID, EngineID: 9, NodeType: "service", Name: "Object Store", FullName: "", ItemCount: 1},
		{ID: bucketID, EngineID: 9, ParentNodeID: &rootID, NodeType: "bucket", Name: "addp", FullName: "addp", ItemCount: 1},
		{ID: 3, EngineID: 9, ParentNodeID: &bucketID, NodeType: "prefix", Name: "reports", FullName: "addp/reports", ItemCount: 1},
	}, nil)
	if err != nil {
		t.Fatalf("BuildFromMeta() error = %v", err)
	}
	prefix := tree.Children[0].Children[0]
	if prefix.Type != "prefix" {
		t.Fatalf("prefix.Type = %q, want prefix", prefix.Type)
	}
	if prefix.Locator != "addp://engine/9/path/addp/reports?type=prefix&node_id=3" {
		t.Fatalf("prefix.Locator = %q, want prefix locator", prefix.Locator)
	}
}

func TestBuildFromMetaKeepsTopicLocatorTypeAndName(t *testing.T) {
	builder := NewTreeBuilder()
	engine := &models.Engine{
		ID:         19,
		Name:       "Business Kafka",
		EngineType: "kafka",
	}
	rootID := uint(342)
	tree, err := builder.BuildFromMeta(engine, []*models.MetaNode{
		{ID: rootID, EngineID: 19, NodeType: "service", Name: "Business Kafka", FullName: "", ItemCount: 1},
	}, []models.MetaItem{{
		ID: 52381, EngineID: 19, NodeID: rootID, ItemType: "topic",
		Name: "addp.transfer.orders.v1", FullName: "addp.transfer.orders.v1",
	}})
	if err != nil {
		t.Fatalf("BuildFromMeta() error = %v", err)
	}
	if len(tree.Children) != 1 {
		t.Fatalf("len(tree.Children) = %d, want 1", len(tree.Children))
	}
	topic := tree.Children[0]
	if topic.Type != "topic" {
		t.Fatalf("topic.Type = %q, want topic", topic.Type)
	}
	if topic.Locator != "addp://engine/19/path/addp.transfer.orders.v1?type=topic&item_id=52381" {
		t.Fatalf("topic.Locator = %q", topic.Locator)
	}
}

func TestGetNodeByLocator(t *testing.T) {
	// 构建测试树
	tree := &TreeNode{
		Locator: "addp://engine/1/path/?type=server",
		Label:   "Root",
		Type:    "server",
		Children: []*TreeNode{
			{
				Locator: "addp://engine/1/path/public?type=schema",
				Label:   "public",
				Type:    "schema",
				Children: []*TreeNode{
					{
						Locator: "addp://engine/1/path/public/users?type=table",
						Label:   "users",
						Type:    "table",
					},
				},
			},
		},
	}

	tests := []struct {
		name     string
		locator  string
		wantNil  bool
		wantType string
	}{
		{
			name:     "查找根节点",
			locator:  "addp://engine/1/path/?type=server",
			wantNil:  false,
			wantType: "server",
		},
		{
			name:     "查找 schema",
			locator:  "addp://engine/1/path/public?type=schema",
			wantNil:  false,
			wantType: "schema",
		},
		{
			name:     "查找表",
			locator:  "addp://engine/1/path/public/users?type=table",
			wantNil:  false,
			wantType: "table",
		},
		{
			name:     "查找不存在的节点",
			locator:  "addp://engine/1/path/private/data?type=table",
			wantNil:  true,
			wantType: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := GetNodeByLocator(tree, tt.locator)
			if (got == nil) != tt.wantNil {
				t.Errorf("GetNodeByLocator() = %v, wantNil %v", got, tt.wantNil)
				return
			}
			if !tt.wantNil && got.Type != tt.wantType {
				t.Errorf("GetNodeByLocator().Type = %s, want %s", got.Type, tt.wantType)
			}
		})
	}
}

func TestFilterTreeByType(t *testing.T) {
	// 构建测试树
	tree := &TreeNode{
		Locator: "addp://engine/1/path/?type=server",
		Label:   "Root",
		Type:    "server",
		Children: []*TreeNode{
			{
				Locator: "addp://engine/1/path/public?type=schema",
				Label:   "public",
				Type:    "schema",
				Children: []*TreeNode{
					{
						Locator: "addp://engine/1/path/public/users?type=table",
						Label:   "users",
						Type:    "table",
					},
					{
						Locator: "addp://engine/1/path/public/orders?type=table",
						Label:   "orders",
						Type:    "table",
					},
				},
			},
			{
				Locator: "addp://engine/1/path/private?type=schema",
				Label:   "private",
				Type:    "schema",
				Children: []*TreeNode{
					{
						Locator: "addp://engine/1/path/private/logs?type=table",
						Label:   "logs",
						Type:    "table",
					},
				},
			},
		},
	}

	// 过滤只保留 schema 和 table
	filtered := FilterTreeByType(tree, []string{"schema", "table"})

	// 根节点虽然不在过滤集合内，但作为匹配后代的结构路径仍应保留。
	if filtered == nil || filtered.Type != "server" {
		t.Fatalf("filtered = %#v, want server catalog root", filtered)
	}
	if filtered.Locator != "addp://engine/1/path/?type=server" {
		t.Errorf("filtered.Locator = %s, want canonical catalog root locator", filtered.Locator)
	}

	// 验证 schema 节点仍存在
	if len(filtered.Children) != 2 {
		t.Errorf("len(filtered.Children) = %d, want 2", len(filtered.Children))
	}

	// 验证 table 节点仍存在
	if len(filtered.Children) > 0 && len(filtered.Children[0].Children) != 2 {
		t.Errorf("len(filtered.Children[0].Children) = %d, want 2", len(filtered.Children[0].Children))
	}
}

func TestGetIconByType(t *testing.T) {
	tests := []struct {
		nodeType string
		want     string
	}{
		{"database", "Database"},
		{"schema", "Folder"},
		{"bucket", "FolderOpen"},
		{"server", "FolderOpen"},
		{"service", "FolderOpen"},
		{"table", "Table"},
		{"collection", "DocumentText"},
		{"object", "Document"},
		{"unknown", "Document"},
	}

	for _, tt := range tests {
		t.Run(tt.nodeType, func(t *testing.T) {
			got := getIconByType(tt.nodeType)
			if got != tt.want {
				t.Errorf("getIconByType(%s) = %s, want %s", tt.nodeType, got, tt.want)
			}
		})
	}
}

// 辅助函数

func equalStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
