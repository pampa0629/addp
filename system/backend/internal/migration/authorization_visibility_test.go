package migration

import (
	"context"
	"testing"
	"time"

	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/system/internal/iam"
	"gorm.io/gorm"
)

func TestAuthorizationVisibility(t *testing.T) {
	reader, writer := databasetest.SQLiteSnapshotPair(t, "system")
	// Only model the version change here. The three-node fixture runs the
	// actual guarded procedure and triggers with restricted runtime accounts.
	for _, stmt := range []string{
		"CREATE TABLE system.principals(id INTEGER PRIMARY KEY, authorization_version INTEGER NOT NULL)",
		`CREATE TABLE system.role_assignments(id INTEGER PRIMARY KEY, tenant_id INTEGER, principal_id INTEGER,
          status TEXT, revoked_at DATETIME, revoked_by_principal_id INTEGER, revoked_reason TEXT, updated_at DATETIME)`,
		`CREATE TRIGGER system.bump AFTER UPDATE OF status ON role_assignments BEGIN
           UPDATE principals SET authorization_version=authorization_version+1 WHERE id=NEW.principal_id;
        END`,
		"INSERT INTO system.principals VALUES(20,1)",
		"INSERT INTO system.role_assignments(id,tenant_id,principal_id,status) VALUES(3,2,20,'active')",
	} {
		if err := writer.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	checkAuthorizationVisibility(t, reader, writer)
}

func checkAuthorizationVisibility(t *testing.T, reader, writer *gorm.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const tenantID, assignmentID, principalID = 2, 3, 20
	check := func(repo *iam.Repository, status string, version int64) {
		t.Helper()
		role, err := repo.GetTenantRoleAssignment(ctx, tenantID, assignmentID)
		if err != nil {
			t.Fatal(err)
		}
		principal, err := repo.GetPrincipal(ctx, principalID)
		if err != nil {
			t.Fatal(err)
		}
		if role.PrincipalID != principalID || role.Status != status || principal.AuthorizationVersion != version {
			t.Fatalf("assignment %d and principal %d: got %s/%d, want %s/%d", role.ID, role.PrincipalID, role.Status, principal.AuthorizationVersion, status, version)
		}
	}
	observe := iam.NewRepository(reader)
	err := observe.ReadOnlyRepeatableReadTransaction(ctx, func(snapshot *iam.Repository) error {
		check(snapshot, "active", 1)
		err := iam.NewRepository(writer).Transaction(ctx, func(tx *iam.Repository) error {
			if err := tx.RevokeTenantRoleAssignment(ctx, assignmentID, principalID, "gate", time.Now().UTC().Truncate(time.Microsecond)); err != nil {
				return err
			}
			check(tx, "revoked", 2)
			check(snapshot, "active", 1)
			return nil
		})
		if err != nil {
			return err
		}
		check(snapshot, "active", 1)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check(observe, "revoked", 2)
	t.Log("reader snapshot active/1, committed revocation visible on next read as revoked/2")
}
