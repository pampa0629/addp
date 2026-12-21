package service

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/ontology/internal/models"
	"github.com/addp/ontology/internal/repository"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

func TestInstalledOntologyRevision(t *testing.T) {
	if os.Getenv("ADDP_TEST_ONTOLOGY_DEPLOYMENT") != "1" {
		t.Skip("requires isolated Ontology deployment")
	}
	db, err := bootstrap.OpenPlatformRuntime(database.Config{Host: os.Getenv("POSTGRES_HOST"), Port: os.Getenv("POSTGRES_PORT"), DBName: os.Getenv("POSTGRES_DB"), Schema: "ontology"}, "ontology", &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo := repository.NewPlatformRevisionRepository(db)
	actor := platformTestActor()
	// Full deployments have already registered the real transfer.task.create revision.
	snapshot := platformTestSnapshot(t, "transfer.task.fixture", 2)
	row, err := repo.Store(t.Context(), actor, snapshot, 0)
	if err != nil {
		t.Fatal(err)
	}
	read, err := repo.Get(t.Context(), actor, row.Capability, row.Revision)
	if err != nil || read.Payload != string(snapshot.CanonicalJSON()) || read.Digest != snapshot.Digest() {
		t.Fatalf("frozen revision read error: %v", err)
	}
	if err := db.Model(row).Update("payload", "{}").Error; err == nil {
		t.Fatal("immutable revision was rewritten")
	}
	if err := db.Delete(row).Error; err == nil {
		t.Fatal("immutable revision was deleted")
	}
	var event models.PlatformRevisionEvent
	if err := db.Where("capability=? AND revision=?", row.Capability, row.Revision).First(&event).Error; err != nil || event.ID <= 0 {
		t.Fatalf("expected a database-assigned event ID, got %d: %v", event.ID, err)
	}
	// Distinguish the ID guard from the event's natural unique constraint.
	event.ID += 1000
	err = db.Create(&event).Error
	if db.Dialector.Name() == "mysql" {
		if err == nil || !strings.Contains(err.Error(), "event id is assigned by the database") {
			t.Fatalf("expected the event ID guard, got %v", err)
		}
	} else {
		var identityErr *pgconn.PgError
		if !errors.As(err, &identityErr) || identityErr.Code != "428C9" {
			t.Fatalf("expected a generated-column violation, got %v", err)
		}
	}
	t.Logf("capability %s revision %d retained its exact payload and digest %s", row.Capability, row.Revision, read.Digest)
}
