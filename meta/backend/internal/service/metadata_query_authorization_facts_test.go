package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metaattr"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func seedAuthorizationFacts(t *testing.T, db *gorm.DB, namespaceTerm, itemType string, engineID uint) models.MetaItem {
	t.Helper()
	root := models.MetaNode{TenantID: 7, EngineID: engineID, NodeType: "server", Name: "PG", Depth: 0, FullName: ""}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	parent := models.MetaNode{TenantID: 7, EngineID: engineID, ParentNodeID: &root.ID, NodeType: namespaceTerm, Name: "Out.door", FullName: "Out.door", Depth: 1}
	if err := db.Create(&parent).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Hour)
	item := models.MetaItem{TenantID: 7, EngineID: engineID, NodeID: parent.ID, ItemType: itemType, Name: " active.table ", FullName: "Out.door. active.table ", ScannedDepth: "basic", ScannedAt: &now,
		Attributes: models.JSONMap{"schema_version": 1, "item": map[string]any{"layout": "single", "data_type": "table"}, "storage": map[string]any{"schema_name": parent.Name}, "password": "must-not-leak"}}
	item.Fingerprint = commonModels.GenerateItemFingerprint(item.EngineID, item.FullName)
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	return item
}

func exerciseAuthorizationFacts(t *testing.T, db *gorm.DB) {
	t.Helper()
	t.Run("native dataset from provider table summary", func(t *testing.T) {
		item := seedAuthorizationFacts(t, db, "schema", "table", 4099)
		root := plugin.TabularItemPath(item.EngineID, "schema", "Out.door", item.Name)
		svc := NewMetadataQueryService(db)
		read := func() *authorizationfacts.AuthorizationFacts {
			t.Helper()
			if err := db.Save(&item).Error; err != nil {
				t.Fatal(err)
			}
			facts, err := svc.GetDataItemAuthorizationFacts(t.Context(), item.TenantID, item.Fingerprint)
			if err != nil {
				t.Fatal(err)
			}
			return facts
		}
		original := read()
		metaattr.ApplyTableItemAttributes(item.Attributes, plugin.EngineCatalogEntryTableSummary(&datatype.TableInfo{Kind: "table", Native: map[string]any{"scope_format": datatype.NativeDatasetScope}}))
		facts := read()
		b, err := facts.ProvePrimaryTarget(root)
		if err != nil || b.Scope == nil || b.Scope.Format != datatype.NativeDatasetScope || b.ItemFingerprint != original.ItemFingerprint || b.BoundaryHash == *original.BoundaryHash {
			t.Fatalf("whole target %+v: %v", facts, err)
		}
		if _, err := facts.ProveNativeTarget(root); err == nil {
			t.Fatal("dataset became a raw table")
		}
		tree := &ResourceTreeService{metadataQueryService: svc}
		targets, err := tree.metadataItemVisibilityTargets(t.Context(), item.TenantID, item.EngineID, []uint{item.ID})
		if err != nil || !reflect.DeepEqual(targets[item.ID], root) {
			t.Fatalf("metadata navigation target: got %+v, want %+v, error %v", targets[item.ID], root, err)
		}
		metaattr.SetItem(item.Attributes, "layout", "single")
		if got := read(); got.Boundary != nil || got.BasisState != authorizationfacts.AuthorizationBasisNeedsRefresh {
			t.Fatalf("inconsistent layout accepted: %+v", got)
		}
		metaattr.ApplyTableItemAttributes(item.Attributes, &datatype.TableInfo{Kind: "table"})
		recovered := read()
		if _, err := recovered.ProveNativeTarget(root); err != nil || *recovered.BoundaryHash != *original.BoundaryHash {
			t.Fatalf("independent table did not recover its own boundary: %+v, %v", recovered, err)
		}
	})
	t.Run("Iceberg table UUID", func(t *testing.T) {
		item := seedAuthorizationFacts(t, db, "namespace", "table", 407)
		// One literal dot in the first native namespace and a slash in the second.
		child := models.MetaNode{TenantID: item.TenantID, EngineID: item.EngineID, ParentNodeID: &item.NodeID, NodeType: "namespace", Name: "research/team", FullName: "Out.door/research%2Fteam", Depth: 2}
		if err := db.Create(&child).Error; err != nil {
			t.Fatal(err)
		}
		item.NodeID = child.ID
		item.Name = "记录"
		item.FullName = child.FullName + "/%E8%AE%B0%E5%BD%95"
		item.Fingerprint = commonModels.GenerateItemFingerprint(item.EngineID, item.FullName)
		id := uuid.NewString()
		native := map[string]any{"table_uuid": id}
		item.Attributes = models.JSONMap{"item": map[string]any{"layout": "single", "data_type": "table", "format": "iceberg"}, "type_info": map[string]any{"table": map[string]any{"kind": "table", "native": native}}}
		if err := db.Save(&item).Error; err != nil {
			t.Fatal(err)
		}
		service := NewMetadataQueryService(db)
		read := func() *authorizationfacts.AuthorizationFacts {
			t.Helper()
			f, err := service.GetDataItemAuthorizationFacts(t.Context(), item.TenantID, item.Fingerprint)
			if err != nil {
				t.Fatal(err)
			}
			return f
		}
		facts := read()
		if facts.TableUUID != id || facts.BoundaryHash == nil || facts.IcebergFieldDigest != "" {
			t.Fatalf("missing scanned identity: %+v", facts)
		}
		approved, err := facts.ApprovedBinding()
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(approved)
		if err != nil {
			t.Fatal(err)
		}
		var decoded authorizationfacts.Binding
		if err = json.Unmarshal(body, &decoded); err != nil || decoded.TableUUID != id {
			t.Fatalf("invalid grant binding: %s, %v", body, err)
		}
		schema := item.Attributes["type_info"].(map[string]any)["table"].(map[string]any)
		fields := []datatype.FieldInfo{{Name: "phone", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 3}}}
		saveFields := func() *authorizationfacts.AuthorizationFacts {
			t.Helper()
			schema["fields"] = datatype.FieldInfoPayload(fields)
			if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
				t.Fatal(err)
			}
			fresh := read()
			if fresh.BoundaryHash == nil || *fresh.BoundaryHash != approved.BoundaryHash {
				t.Fatal("field observation changed the Grant")
			}
			return fresh
		}
		first := saveFields()
		wire, err := json.Marshal(first)
		var decodedFacts authorizationfacts.AuthorizationFacts
		if err != nil || json.Unmarshal(wire, &decodedFacts) != nil || decodedFacts.IcebergFieldDigest == "" || strings.Contains(string(wire), "phone") {
			t.Fatal("field digest missing or column name leaked")
		}
		fields[0].Iceberg.FieldID++
		if replaced := saveFields(); replaced.IcebergFieldDigest == "" || replaced.IcebergFieldDigest == first.IcebergFieldDigest {
			t.Fatal("same-name replacement retained field digest")
		}
		fields[0].Type, fields[0].NativeType = datatype.FieldTypeDecimal, "decimal(19,0)"
		if saveFields().IcebergFieldDigest != "" {
			t.Fatal("legacy precision produced digest")
		}
		fields[0].Precision = 19
		original := saveFields().IcebergFieldDigest
		fields[0].Precision, fields[0].NativeType = 20, "decimal(20,0)"
		widened := saveFields().IcebergFieldDigest
		fields[0].Scale, fields[0].NativeType = 1, "decimal(20,1)"
		scaled := saveFields().IcebergFieldDigest
		if original == "" || widened == "" || scaled == "" || original == widened || widened == scaled {
			t.Fatal("Decimal identity drift retained field digest")
		}
		fields[0].Iceberg = nil
		if incomplete := saveFields(); incomplete.IcebergFieldDigest != "" {
			t.Fatal("missing ID produced digest")
		}
		native["snapshot_id"] = "224"
		if err = db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
			t.Fatal(err)
		}
		if fresh := read(); fresh.BoundaryHash == nil || *fresh.BoundaryHash != approved.BoundaryHash {
			t.Fatalf("a new snapshot changed the grant: %+v", fresh)
		}
		native["table_uuid"] = uuid.NewString()
		if err = db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
			t.Fatal(err)
		}
		if fresh := read(); fresh.BoundaryHash == nil || *fresh.BoundaryHash == approved.BoundaryHash {
			t.Fatalf("replacement retained the old grant: %+v", fresh)
		}
		delete(native, "table_uuid")
		if err = db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
			t.Fatal(err)
		}
		if fresh := read(); fresh.Boundary != nil || fresh.BasisState != authorizationfacts.AuthorizationBasisNeedsRefresh {
			t.Fatalf("missing UUID authorized: %+v", fresh)
		}
	})
	exerciseMetadataItemFacts(t, db)
	for index, target := range []struct{ namespace, itemType string }{{"schema", "table"}, {"database", "table"}, {"database", "collection"}} {
		t.Run(target.namespace+"/"+target.itemType, func(t *testing.T) {
			exerciseSingleAuthorizationFacts(t, db, target.namespace, target.itemType, uint(index+2))
		})
	}
}

func exerciseSingleAuthorizationFacts(t *testing.T, db *gorm.DB, namespaceTerm, itemType string, engineID uint) {
	t.Helper()
	item := seedAuthorizationFacts(t, db, namespaceTerm, itemType, engineID)
	if itemType == "collection" {
		delete(item.Attributes, "storage")
		if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := NewMetadataQueryService(db)
	items, branchErr := s.ListItemsByBranch(engineID, 7, "Out.door")
	if branchErr != nil || len(items) != 1 || items[0].Fingerprint != item.Fingerprint {
		t.Fatalf("branch lookup must use the structural root's direct child: items=%+v err=%v", items, branchErr)
	}
	// A legacy orphan and a nested same-name branch must not broaden the filter.
	orphan := models.MetaNode{TenantID: 7, EngineID: engineID, NodeType: namespaceTerm, Name: "Out.door", FullName: "Out.door"}
	if err := db.Create(&orphan).Error; err != nil {
		t.Fatal(err)
	}
	nested := models.MetaNode{TenantID: 7, EngineID: engineID, ParentNodeID: &item.NodeID, NodeType: namespaceTerm, Name: "Out.door", FullName: "Out.door.Out.door"}
	if err := db.Create(&nested).Error; err != nil {
		t.Fatal(err)
	}
	for index, decoy := range []models.MetaItem{
		{TenantID: 7, EngineID: engineID, NodeID: orphan.ID, Name: "orphan"},
		{TenantID: 7, EngineID: engineID, NodeID: nested.ID, Name: "nested"},
		{TenantID: 8, EngineID: engineID, NodeID: item.NodeID, Name: "other_tenant"},
		{TenantID: 7, EngineID: engineID + 100, NodeID: item.NodeID, Name: "other_engine"},
		{TenantID: 7, EngineID: engineID, NodeID: item.NodeID, Name: "deleted"},
	} {
		decoy.ItemType, decoy.FullName = itemType, "Out.door."+decoy.Name
		decoy.Fingerprint = commonModels.GenerateItemFingerprint(decoy.EngineID, decoy.FullName)
		if err := db.Create(&decoy).Error; err != nil {
			t.Fatal(err)
		}
		if index == 4 {
			if err := db.Delete(&decoy).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	items, branchErr = s.ListItemsByBranch(engineID, 7, "Out.door")
	if branchErr != nil || len(items) != 1 || items[0].Fingerprint != item.Fingerprint {
		t.Fatalf("branch filter included a different owner, nested, legacy or deleted item: %+v %v", items, branchErr)
	}
	facts, err := s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
	if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete {
		t.Fatalf("facts=%+v err=%v", facts, err)
	}
	if facts.ItemType != itemType || facts.Boundary.NativeTarget.Segments[1].Term != namespaceTerm || facts.Boundary.NativeTarget.Segments[2].Term != itemType || facts.Boundary.NativeTarget.Segments[1].Name != "Out.door" || facts.Boundary.NativeTarget.Segments[2].Name != item.Name {
		t.Fatal("native names were split or trimmed")
	}
	encoded, _ := json.Marshal(facts)
	if strings.Contains(string(encoded), "password") || strings.Contains(string(encoded), "scanned_depth") {
		t.Fatal("non-boundary facts leaked")
	}
	hash := *facts.BoundaryHash
	if err := db.Model(&item).Updates(map[string]any{"row_count": 500, "size_bytes": 1000, "scanned_depth": "deep", "scanned_at": time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	facts, err = s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
	if err != nil || *facts.BoundaryHash != hash {
		t.Fatal("content/deep scan changed boundary", err)
	}
	if _, err := s.GetDataItemAuthorizationFacts(context.Background(), 8, item.Fingerprint); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("cross tenant not hidden", err)
	}
	// Parent ownership is part of the committed boundary, not inferred from the name.
	if err := db.Model(&models.MetaNode{}).Where("id = ?", item.NodeID).Update("engine_id", engineID+100).Error; err != nil {
		t.Fatal(err)
	}
	facts, err = s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
	if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisIncomplete || facts.Boundary != nil {
		t.Fatal("cross-engine parent accepted", err)
	}
	if err := db.Model(&models.MetaNode{}).Where("id = ?", item.NodeID).Update("engine_id", engineID).Error; err != nil {
		t.Fatal(err)
	}
	if itemType == "table" {
		item.Attributes["type_info"] = map[string]any{"table": map[string]any{"kind": "view"}}
		if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
			t.Fatal(err)
		}
		facts, err = s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
		if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.Boundary.MetadataTarget == nil {
			t.Fatal("view metadata identity missing", err)
		}
		if _, err := facts.ApprovedBinding(); err == nil {
			t.Fatal("view metadata became ordinary content proof")
		}
		delete(item.Attributes, "type_info")
		if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
			t.Fatal(err)
		}
	}
	if itemType == "collection" {
		if err := db.Model(&models.MetaNode{}).Where("id = ?", item.NodeID).Update("node_type", "schema").Error; err != nil {
			t.Fatal(err)
		}
		facts, err = s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
		if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.Boundary.MetadataTarget == nil {
			t.Fatal("metadata identity missing for typed collection", err)
		}
		if err := db.Model(&models.MetaNode{}).Where("id = ?", item.NodeID).Update("node_type", namespaceTerm).Error; err != nil {
			t.Fatal(err)
		}
	}
	item.Attributes["item"] = map[string]any{"data_type": "table"}
	if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
		t.Fatal(err)
	}
	facts, err = s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
	if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisIncomplete || facts.BoundaryHash != nil || facts.Boundary != nil {
		t.Fatal("deep flag implied complete boundary", err)
	}
	item.Attributes["item"] = map[string]any{"layout": "whole"}
	if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
		t.Fatal(err)
	}
	facts, err = s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
	if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisUnsupported {
		t.Fatal("unimplemented whole allowed", err)
	}
	item.Attributes["item"] = map[string]any{"layout": "single"}
	if itemType == "collection" {
		if err := db.Model(&models.MetaNode{}).Where("id = ?", item.NodeID).Update("full_name", "other").Error; err != nil {
			t.Fatal(err)
		}
	} else {
		item.Attributes["storage"] = map[string]any{"schema_name": "other"}
	}
	if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
		t.Fatal(err)
	}
	facts, err = s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
	if itemType == "collection" {
		if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisNeedsRefresh {
			t.Fatal("inconsistent parent identity accepted", err)
		}
	} else {
		if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.Boundary.MetadataTarget == nil {
			t.Fatal("metadata identity depends on content entrypoint", err)
		}
		if _, err := facts.ApprovedBinding(); err == nil {
			t.Fatal("inconsistent content entrypoint became readable")
		}
	}
	if err := db.Delete(&item).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("deleted target not hidden", err)
	}
}

func TestDataItemAuthorizationFacts(t *testing.T) {
	exerciseAuthorizationFacts(t, metatest.OpenMetadataDB(t))
}

// Runs in both SQLite T1 and the existing authorization-facts PostgreSQL gate.
func exerciseMetadataItemFacts(t *testing.T, db *gorm.DB) {
	t.Helper()
	for index, label := range []string{"file", "object", "view", "index", "keyspace", "topic", "file-whole", "object-whole", "catalog-table"} {
		t.Run("metadata-only/"+label, func(t *testing.T) {
			kind := strings.TrimSuffix(label, "-whole")
			if label == "catalog-table" {
				kind = "table"
			}
			engineID := uint(7800 + index)
			rootTerm, branchTerm, branchKind, sep := "server", "schema", "namespace", "."
			if kind == "file" {
				rootTerm, branchTerm, branchKind, sep = "root", "dir", "directory", "/"
			}
			if kind == "object" {
				rootTerm, branchTerm, branchKind, sep = "service", "bucket", "bucket", "/"
			}
			if kind == "index" || kind == "topic" {
				rootTerm = "service"
			}
			root := models.MetaNode{TenantID: 7, EngineID: engineID, NodeType: rootTerm, Name: "Engine", FullName: ""}
			if err := db.Create(&root).Error; err != nil {
				t.Fatal(err)
			}
			nodeID := root.ID
			fullName := "a.b 空格"
			parent := models.MetaNode{}
			if kind == "file" || kind == "object" || kind == "view" || kind == "table" {
				parent = models.MetaNode{TenantID: 7, EngineID: engineID, ParentNodeID: &root.ID, NodeType: branchTerm, Name: "out.put", FullName: "out.put"}
				if label == "catalog-table" {
					catalog := models.MetaNode{TenantID: 7, EngineID: engineID, ParentNodeID: &root.ID, NodeType: "catalog", Name: "cat.alog", FullName: "cat.alog"}
					if err := db.Create(&catalog).Error; err != nil {
						t.Fatal(err)
					}
					parent.ParentNodeID = &catalog.ID
					parent.FullName = catalog.FullName + "." + parent.Name
				}
				if err := db.Create(&parent).Error; err != nil {
					t.Fatal(err)
				}
				nodeID = parent.ID
				fullName = parent.FullName + sep + fullName
			}
			item := models.MetaItem{TenantID: 7, EngineID: engineID, NodeID: nodeID, ItemType: kind, Name: "a.b 空格", FullName: fullName, Attributes: models.JSONMap{"item": map[string]any{"layout": "single", "data_type": "container", "format": "geopackage"}, "statistics": map[string]any{"private": "never return"}}}
			if strings.HasSuffix(label, "-whole") {
				scope := models.MetaNode{TenantID: 7, EngineID: engineID, ParentNodeID: &nodeID, NodeType: "dir", Name: item.Name, FullName: item.FullName}
				if kind == "object" {
					scope.NodeType = "prefix"
				}
				if err := db.Create(&scope).Error; err != nil {
					t.Fatal(err)
				}
				nodeID = scope.ID
				item.NodeID = nodeID
				item.Attributes["item"] = map[string]any{"layout": "whole", "data_type": "table", "format": "parquet"}
			}
			if kind == "view" {
				item.ItemType = "table"
				item.Attributes["type_info"] = map[string]any{"table": map[string]any{"kind": "view"}}
			}
			item.Fingerprint = commonModels.GenerateItemFingerprint(engineID, fullName)
			if err := db.Create(&item).Error; err != nil {
				t.Fatal(err)
			}
			service := NewMetadataQueryService(db)
			facts, err := service.GetDataItemAuthorizationFacts(t.Context(), 7, item.Fingerprint)
			if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.Boundary.MetadataTarget == nil {
				t.Fatalf("metadata identity: %+v %v", facts, err)
			}
			b, err := facts.MetadataBinding()
			if err != nil {
				t.Fatal(err)
			}
			target, err := b.PrimaryTarget()
			if err != nil {
				t.Fatal(err)
			}
			if target.Segments[len(target.Segments)-1].Name != item.Name {
				t.Fatal("opaque item name was split")
			}
			if parent.ID != 0 && target.Segments[1].Kind != branchKind {
				t.Fatal("persisted directory/namespace type was not normalized")
			}
			if _, err := facts.ApprovedBinding(); err == nil {
				t.Fatal("metadata-only identity authorized content")
			}
			raw, err := json.Marshal(facts)
			if err != nil || strings.Contains(string(raw), "never return") {
				t.Fatal("private facts leaked", err)
			}
			hash := *facts.BoundaryHash
			if err := db.Model(&item).Updates(map[string]any{"row_count": 99, "size_bytes": 123, "scanned_depth": "deep"}).Error; err != nil {
				t.Fatal(err)
			}
			again, err := service.GetDataItemAuthorizationFacts(t.Context(), 7, item.Fingerprint)
			if err != nil || *again.BoundaryHash != hash {
				t.Fatal("content statistics changed metadata identity", err)
			}
			if _, err := service.GetDataItemAuthorizationFacts(t.Context(), 8, item.Fingerprint); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatal("cross tenant exposed metadata", err)
			}
			if err := db.Model(&models.MetaNode{}).Where("id=?", nodeID).Update("tenant_id", 8).Error; err != nil {
				t.Fatal(err)
			}
			denied, err := service.GetDataItemAuthorizationFacts(t.Context(), 7, item.Fingerprint)
			if err != nil || denied.BasisState == authorizationfacts.AuthorizationBasisComplete || denied.Boundary != nil {
				t.Fatal("foreign parent accepted", err)
			}
		})
	}
}

func TestIndexReadUsesExactMappingAndRetainsMetadata(t *testing.T) {
	item := models.MetaItem{ID: 1, TenantID: 7, EngineID: 14, NodeID: 9, Name: "orders.v1", FullName: "orders.v1", ItemType: "index", Fingerprint: commonModels.GenerateItemFingerprint(14, "orders.v1"), Attributes: models.JSONMap(metaattr.BuildAttributes(metaattr.DataItemAttributesInput{Layout: "single", DataType: datatype.Unknown}))}
	project := func() *authorizationfacts.AuthorizationFacts {
		f, err := projectDataItemAuthorizationFacts(item, time.Now(), func(tenant, engine, id uint) (models.MetaNode, error) {
			return models.MetaNode{ID: id, TenantID: tenant, EngineID: engine, NodeType: "service"}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	if project().IndexRead != nil {
		t.Fatal("unconfirmed index")
	}
	metaattr.ApplyTableItemAttributes(item.Attributes, &datatype.TableInfo{Name: item.Name, Kind: "index", Native: map[string]interface{}{"schema_type": "mapping"}})
	f := project()
	if f.IndexRead == nil || f.Boundary.MetadataTarget == nil || f.IndexRead.BoundaryHash == *f.BoundaryHash || !reflect.DeepEqual(f.IndexRead.NativeTarget, plugin.IndexItemPath(14, item.Name)) {
		t.Fatalf("index facts: %+v", f)
	}
	f.IndexRead.NativeTarget = plugin.IndexItemPath(14, "orders.v2")
	if f.Validate() == nil {
		t.Fatal("different index accepted")
	}
	item.Name, item.FullName = "orders.*", "orders.*"
	item.Fingerprint = commonModels.GenerateItemFingerprint(item.EngineID, item.Name)
	if project().IndexRead != nil {
		t.Fatal("wildcard acquired index read")
	}
}

func TestTopicReadUsesOneDirectTopic(t *testing.T) {
	item := models.MetaItem{ID: 1, TenantID: 7, EngineID: 14, NodeID: 9, Name: "orders.v1", FullName: "orders.v1", ItemType: "topic", Fingerprint: commonModels.GenerateItemFingerprint(14, "orders.v1"), Attributes: models.JSONMap(metaattr.BuildAttributes(metaattr.DataItemAttributesInput{Layout: "single", DataType: datatype.Unknown}))}
	f, err := projectDataItemAuthorizationFacts(item, time.Now(), func(tenant, engine, id uint) (models.MetaNode, error) {
		return models.MetaNode{ID: id, TenantID: tenant, EngineID: engine, NodeType: "service"}, nil
	})
	if err != nil || f.TopicRead == nil || f.SingleRead() == nil || f.SingleRead().BoundaryHash == *f.BoundaryHash || !plugin.IsExactTopicPath(f.TopicRead.NativeTarget) {
		t.Fatalf("topic boundary: %+v %v", f, err)
	}
	f.TopicRead.NativeTarget = plugin.TopicItemPath(14, "other")
	if f.Validate() == nil {
		t.Fatal("another topic accepted")
	}
}

func TestKeyspaceReadUsesExactMappingAndRetainsMetadata(t *testing.T) {
	item := models.MetaItem{ID: 1, TenantID: 7, EngineID: 14, NodeID: 9, Name: "keyspace", FullName: "keyspace", ItemType: "keyspace", Fingerprint: commonModels.GenerateItemFingerprint(14, "keyspace"), Attributes: models.JSONMap(metaattr.BuildAttributes(metaattr.DataItemAttributesInput{Layout: "single", DataType: datatype.Unknown}))}
	project := func() *authorizationfacts.AuthorizationFacts {
		f, err := projectDataItemAuthorizationFacts(item, time.Now(), func(tenant, engine, id uint) (models.MetaNode, error) {
			return models.MetaNode{ID: id, TenantID: tenant, EngineID: engine, NodeType: "server"}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	if project().KeyspaceRead != nil {
		t.Fatal("unconfirmed keyspace")
	}
	item.Attributes = models.JSONMap(metaattr.BuildAttributes(metaattr.DataItemAttributesInput{Layout: "single", DataType: datatype.KeyValue}))
	f := project()
	if f.SingleRead() == nil || f.Boundary.MetadataTarget == nil || f.SingleRead().BoundaryHash == *f.BoundaryHash || !plugin.IsExactKeyspacePath(f.SingleRead().NativeTarget) {
		t.Fatalf("keyspace facts %+v", f)
	}
	f.KeyspaceRead.NativeTarget = plugin.KeyspacePath(15)
	if f.Validate() == nil {
		t.Fatal("different engine accepted")
	}
	item.Name, item.FullName = "prefix", "prefix"
	item.Fingerprint = commonModels.GenerateItemFingerprint(14, item.Name)
	if project().SingleRead() != nil {
		t.Fatal("prefix acquired read")
	}
}
