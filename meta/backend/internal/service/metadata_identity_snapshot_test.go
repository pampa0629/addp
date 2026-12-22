package service

import (
	"errors"
	"reflect"
	"testing"

	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

func TestIdentityChainMatchesLevelReads(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	for id := uint(1); id <= 66; id++ {
		parent := id + 1
		n := models.MetaNode{ID: id, TenantID: 7, EngineID: 14, ParentNodeID: &parent, NodeType: "dir", Name: "dir"}
		if err := db.Create(&n).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, change string
		last         uint
	}{
		{"depth cap", "", 64},
		{"cycle", "parent_node_id=1", 3},
		{"dangling", "parent_node_id=99", 3},
		{"zero", "parent_node_id=0", 3},
		{"root", "parent_node_id=NULL", 3},
		{"deleted", "deleted_at=CURRENT_TIMESTAMP", 2},
		{"other tenant", "tenant_id=8", 2},
		{"other engine", "engine_id=15", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := db.Begin()
			defer tx.Rollback()
			if tc.change != "" {
				if err := tx.Exec("UPDATE meta.meta_node SET " + tc.change + " WHERE id=3").Error; err != nil {
					t.Fatal(err)
				}
			}
			// A second, absent starting node forces the breadth-first path without adding ancestors.
			items := []models.MetaItem{{EngineID: 14, NodeID: 1}, {EngineID: 14, NodeID: 100}}
			single, err := loadMetadataIdentityNodes(tx, 7, items[:1])
			if err != nil {
				t.Fatal(err)
			}
			multi, err := loadMetadataIdentityNodes(tx, 7, items)
			if err != nil {
				t.Fatal(err)
			}
			for id := uint(1); id <= 66; id++ {
				got, err := single(7, 14, id)
				want, other := multi(7, 14, id)
				if !reflect.DeepEqual(got, want) || !errors.Is(err, other) || (id <= tc.last) != (err == nil) {
					t.Fatalf("id %d: chain %v %v, levels %v %v", id, got, err, want, other)
				}
			}
			for _, scope := range [][2]uint{{8, 14}, {7, 15}} {
				if _, err := single(scope[0], scope[1], 1); !errors.Is(err, gorm.ErrRecordNotFound) {
					t.Fatalf("unexpected lookup outside scope: %v", err)
				}
			}
		})
	}
}
