package service

import (
	"context"
	"errors"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"gorm.io/gorm"
	"testing"
	"time"

	"github.com/addp/common/datatype"
	commonjson "github.com/addp/common/jsonmap"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
)

func TestGetDataItemSecurityFactsReturnsOnlyCanonicalStructure(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	fields := []datatype.FieldInfo{
		{Name: "userInfo", Path: []string{"userInfo"}, Type: datatype.FieldTypeJSON, Nullable: true},
		{Name: "userInfo.phone", Path: []string{"userInfo", "phone"}, Type: datatype.FieldTypeString, Nullable: true, Comment: "手机号"},
	}
	item := models.MetaItem{TenantID: 7, EngineID: 11, NodeID: 2, ItemType: "collection", Name: "Persons", FullName: "Outdoor.Persons", Fingerprint: "outdoor-persons", ScannedAt: &now, Attributes: models.JSONMap{
		"type_info":  map[string]interface{}{"table": commonjson.MapFromStruct(&datatype.TableInfo{Name: "Persons", Fields: fields})},
		"connection": map[string]interface{}{"password": "must-not-leak"},
	}}
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	facts, err := NewMetadataQueryService(db).GetDataItemSecurityFacts(7, item.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if facts.ItemFingerprint != item.Fingerprint || len(facts.Fields) != 2 || facts.Fields[1].Comment != "手机号" || facts.SourceSnapshotHash == "" {
		t.Fatalf("facts = %#v", facts)
	}
}

func TestGetDocumentSecurityFactsDoesNotFabricateEmptyTableSnapshot(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	item := models.MetaItem{
		TenantID: 7, EngineID: 11, NodeID: 2, ItemType: "file", Name: "contacts.docx",
		FullName: "docs/contacts.docx", Fingerprint: "document-1", ScannedAt: &now,
		Attributes: models.JSONMap{"item": map[string]interface{}{"data_type": "document", "format": "docx"}},
	}
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	facts, err := NewMetadataQueryService(db).GetDataItemSecurityFacts(7, item.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.Fields) != 0 || facts.SourceSnapshotHash != "" {
		t.Fatalf("document facts = %#v", facts)
	}
}

func TestResolveProtectionItemChecksExactPathAndTenant(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	node := models.MetaNode{TenantID: 7, EngineID: 11, NodeType: "namespace", Name: "a.b", FullName: "a.b"}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	item := models.MetaItem{TenantID: 7, EngineID: 11, NodeID: node.ID, ItemType: "table", Name: "sales", FullName: "a.b/sales", Fingerprint: commonmodels.GenerateItemFingerprint(11, "a.b/sales")}
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	s := NewMetadataQueryService(db)
	loc := resourcetree.ResourceLocator{EngineID: 11, Path: []string{"a.b", "sales"}, Type: resourcetree.TypeTable, ItemID: &item.ID}
	identity, err := s.ResolveProtectionItem(context.Background(), 7, loc.ToURI())
	if err != nil || identity.Fingerprint != item.Fingerprint {
		t.Fatalf("identity %v: %v", identity, err)
	}
	if _, err = s.ResolveProtectionItem(context.Background(), 8, loc.ToURI()); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("cross-tenant: %v", err)
	}
	loc.Path = []string{"a", "b", "sales"}
	if _, err = s.ResolveProtectionItem(context.Background(), 7, loc.ToURI()); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("substituted namespace: %v", err)
	}
}

func TestIcebergSecurityFactsRequireDeepScanOfSameTable(t *testing.T) {
	const table = "01234567-0000-4000-8000-111111111111"
	for _, tc := range []struct {
		name     string
		identity *datatype.IcebergFieldIdentity
		ok       bool
	}{
		{"basic", nil, false}, {"legacy", nil, false},
		{"wrong table", &datatype.IcebergFieldIdentity{TableUUID: "01234567-0000-4000-8000-111111111112", FieldID: 8}, false},
		{"valid", &datatype.IcebergFieldIdentity{TableUUID: table, FieldID: 8}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := metatest.OpenMetadataDB(t)
			info := &datatype.TableInfo{Name: "observations", Native: map[string]any{"table_uuid": table}}
			if tc.name != "basic" {
				info.Fields = []datatype.FieldInfo{{Name: "phone", Type: datatype.FieldTypeString, Iceberg: tc.identity}}
			}
			item := models.MetaItem{TenantID: 7, EngineID: 11, NodeID: 2, ItemType: "table", Name: info.Name, FullName: "science.observations", Fingerprint: "iceberg-protected", Attributes: models.JSONMap{
				"item": map[string]any{"format": "iceberg"}, "type_info": map[string]any{"table": datatype.TableInfoPayload(info)},
			}}
			if err := db.Create(&item).Error; err != nil {
				t.Fatal(err)
			}
			facts, err := NewMetadataQueryService(db).GetDataItemSecurityFacts(7, item.Fingerprint)
			if !tc.ok {
				if err == nil || facts != nil {
					t.Fatalf("expected unavailable facts, got %+v", facts)
				}
				return
			}
			if err != nil || len(facts.Fields) != 1 || facts.Fields[0].Iceberg == nil || *facts.Fields[0].Iceberg != *tc.identity || facts.SourceSnapshotHash == "" {
				t.Fatalf("facts=%+v, err=%v", facts, err)
			}
		})
	}
}
