package iam

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/infra/database/databasetest"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Exercise the repository write and the actual credential version check. The
// SQLite trigger models only the version bump. The OceanBase gate uses the
// installed routine, tenant guard and principal trigger on three OBServers.
func TestRevocationCommitRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "system.db")
	open := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
		pool.SetMaxOpenConns(1)
		if err := db.Exec("ATTACH DATABASE ? AS system", path).Error; err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	for _, stmt := range []string{
		"CREATE TABLE system.principals(id INTEGER PRIMARY KEY, authorization_version INTEGER NOT NULL)",
		"CREATE TABLE system.role_assignments(id INTEGER PRIMARY KEY, principal_id INTEGER, status TEXT, revoked_at DATETIME, revoked_by_principal_id INTEGER, revoked_reason TEXT, updated_at DATETIME)",
		"CREATE TRIGGER system.bump AFTER UPDATE ON role_assignments BEGIN UPDATE principals SET authorization_version=authorization_version+1 WHERE id=NEW.principal_id; END",
		"INSERT INTO system.principals VALUES (31,1)",
		"INSERT INTO system.role_assignments(id,principal_id,status) VALUES (6,31,'active')",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	reader := open()
	now := time.Now().UTC()
	tenant, member := int64(3), int64(6)
	active, enabled := TenantMembershipStatusActive, TenantStatusActive
	joined := now.Add(-time.Hour)
	snapshot := SessionCredentialAuthSnapshot{DatabaseTime: now, PrincipalType: PrincipalTypeUser, PrincipalStatus: PrincipalStatusActive,
		CredentialCreatedAt: joined, CredentialExpiresAt: now.Add(time.Minute), FamilyAuthenticatedAt: joined, FamilyExpiresAt: now.Add(time.Hour),
		FamilyContextType: ContextTypeTenant, FamilyPrincipalID: 31, FamilyAuthorizationVersion: 1, FamilyTenantMembershipID: &member, TenantID: &tenant, TenantMembershipID: &member, TenantMembershipJoinedAt: &joined, TenantMembershipStatus: &active, TenantStatus: &enabled}
	check := func(status string, version int64) {
		t.Helper()
		var actual string
		if err := reader.Raw("SELECT a.status,p.authorization_version FROM system.role_assignments a JOIN system.principals p ON a.principal_id=p.id WHERE a.id=6 AND p.id=31").Row().Scan(&actual, &snapshot.PrincipalAuthorizationVersion); err != nil || actual != status || snapshot.PrincipalAuthorizationVersion != version {
			t.Fatalf("assignment=%s version=%d: %v", actual, snapshot.PrincipalAuthorizationVersion, err)
		}
		err := validateSessionCredentialSnapshot(&snapshot)
		if status == "revoked" {
			assertCredentialValidationError(t, err, CredentialInvalidAuthorizationVersion)
		} else if err != nil {
			t.Fatal(err)
		}
	}
	revoke := func(db *gorm.DB) error {
		return NewRepository(db).Transaction(t.Context(), func(tx *Repository) error {
			return tx.RevokeTenantRoleAssignment(t.Context(), 6, 30, "gate", now)
		})
	}
	check("active", 1)
	for _, durable := range []bool{false, true} {
		if err := revoke(databasetest.LoseCommitReply(t, db, 1, durable)); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("revocation outcome: %v", err)
		}
		if durable {
			check("revoked", 2)
		} else {
			check("active", 1)
		}
	}
	if err := revoke(reader); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("replayed revocation: %v", err)
	}
	check("revoked", 2)
}
