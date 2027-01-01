package repository

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"

	gitplugin "github.com/addp/common/engine/plugins/git"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/schema"
	"github.com/addp/meta/internal/models"
	metamigrations "github.com/addp/meta/migrations"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestAuthorizationBasisStartupMigrationAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("META_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("requires standard Meta PostgreSQL gate")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	defer pool.Close()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Exec("DROP SCHEMA IF EXISTS meta CASCADE; CREATE SCHEMA meta").Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.AutoMigrate(&models.MetaNode{}, &models.MetaItem{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Exec(`CREATE TABLE meta.startup_schema_revision(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),version bigint NOT NULL);INSERT INTO meta.startup_schema_revision VALUES(true,5)`).Error; err != nil {
		t.Fatal(err)
	}
	const name = "028_authorization_basis_revision.sql"
	data, err := metamigrations.FS.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	fixture := fstest.MapFS{name: &fstest.MapFile{Data: data}}
	applied := 0
	upgrade := func() error {
		return schema.Migrate(tx, "meta", SchemaVersion, func(db *gorm.DB) error { applied++; return runSQLMigrations(db, fixture, ".") })
	}
	if err := upgrade(); err != nil {
		t.Fatal(err)
	}
	if err := schema.Require(tx, "meta", SchemaVersion); err != nil {
		t.Fatal("new Worker cannot start", err)
	}
	if err := schema.Require(tx, "meta", 5); err == nil {
		t.Fatal("old Worker accepted new schema")
	}
	var generation string
	if err := tx.Raw("SELECT generation::text FROM meta.authorization_basis_generation WHERE singleton").Scan(&generation).Error; err != nil || generation == "" {
		t.Fatal("startup did not apply revision migration", err)
	}
	if err := upgrade(); err != nil || applied != 1 {
		t.Fatal("restart replayed revision migration", applied, err)
	}
	t.Run("Git ref identity upgrade", func(t *testing.T) {
		attrs := func(p any) models.JSONMap { return models.JSONMap{"storage": map[string]any{"catalog_path": p}} }
		ref := gitplugin.RefPath(49, []string{"team"}, "repo", "branch", "feature/api")
		dir := gitplugin.DirectoryPath(ref, "doc")
		node := models.MetaNode{TenantID: 7, EngineID: 49, NodeType: "ref", Name: "feature/api", FullName: ref.StringPath(), Attributes: attrs(ref)}
		if err := tx.Create(&node).Error; err != nil {
			t.Fatal(err)
		}
		child := models.MetaNode{TenantID: 7, EngineID: 49, NodeType: "dir", ParentNodeID: &node.ID, Name: "doc", FullName: dir.StringPath(), Attributes: attrs(dir)}
		if err := tx.Create(&child).Error; err != nil {
			t.Fatal(err)
		}
		file := gitplugin.FilePath(dir, "README.md")
		item := models.MetaItem{TenantID: 7, EngineID: 49, ItemType: "file", NodeID: child.ID, Name: "README.md", FullName: file.StringPath(), Attributes: attrs(file), Fingerprint: commonmodels.GenerateItemFingerprint(49, file.StringPath())}
		if err := tx.Create(&item).Error; err != nil {
			t.Fatal(err)
		}
		stale := item
		stale.ID = 0
		stale.Fingerprint = commonmodels.GenerateItemFingerprint(49, "stale")
		if err := tx.Create(&stale).Error; err != nil {
			t.Fatal(err)
		}
		longName := strings.Repeat("feature/", 31) + "release"
		longRef := gitplugin.RefPath(49, []string{"team"}, "repo", "tag", longName)
		longNode := models.MetaNode{TenantID: 7, EngineID: 49, NodeType: "ref", Name: longName, FullName: longRef.StringPath(), Attributes: attrs(longRef)}
		if err := tx.Create(&longNode).Error; err != nil {
			t.Fatal(err)
		}
		if err := tx.Exec("UPDATE meta.startup_schema_revision SET version=11").Error; err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := schema.Migrate(tx, "meta", SchemaVersion, func(db *gorm.DB) error { return migrateGitRefIdentities(db, 11) }); err != nil {
				t.Fatal(err)
			}
		}
		var migrated models.MetaNode
		if err := tx.First(&migrated, longNode.ID).Error; err != nil || migrated.Name != longRef.Segments[3].GitRefNodeName() || migrated.FullName != longRef.StoragePath() {
			t.Fatal("long ref migration", err)
		}
		var n models.MetaNode
		if err := tx.First(&n, node.ID).Error; err != nil || n.Name != "branch:feature%2Fapi" || n.FullName != ref.StoragePath() {
			t.Fatal("ref migration", n.Name, err)
		}
		var got models.MetaItem
		if err := tx.First(&got, item.ID).Error; err != nil || got.NodeID != child.ID || got.FullName != file.StoragePath() || got.Fingerprint != commonmodels.GenerateItemFingerprint(49, file.StoragePath()) {
			t.Fatal("file migration", got.FullName, err)
		}
		var skipped models.MetaItem
		if err := tx.First(&skipped, stale.ID).Error; err != nil || skipped.Fingerprint != stale.Fingerprint || skipped.FullName != stale.FullName {
			t.Fatal("stale identity rebound", err)
		}
	})
}
