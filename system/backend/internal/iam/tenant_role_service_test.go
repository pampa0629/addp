package iam

import (
	"errors"
	"reflect"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/go-sql-driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestTenantRoleKeyValidation(t *testing.T) {
	for _, key := range []string{"", "ontology_manager", "Custom.manager", "custom.Manager", "1custom.manager", "custom.1manager", "custom.role-name", "custom..manager", "custom.role.extra", "custom.本体", "custom.role\nextra", "custom .manager"} {
		t.Run(key, func(t *testing.T) {
			_, _, _, err := validateTenantRoleDefinition(key, "Role", []string{"ontology.revision.read"})
			if !errors.Is(err, ErrTenantRoleKeyInvalid) || !errors.Is(err, commonapi.ErrBadRequest) {
				t.Fatalf("error = %v, want role key invalid / bad request", err)
			}
		})
	}
	for _, key := range []string{"custom.ontology_manager", "tenant.reader", "a.b", "custom_2.role_3"} {
		got, _, _, err := validateTenantRoleDefinition(" \t"+key+"\n", "Role", []string{"ontology.revision.read"})
		if err != nil || got != key {
			t.Fatalf("key = %q, err = %v, want %q", got, err, key)
		}
	}
	_, _, _, err := validateTenantRoleDefinition("custom.reader", " ", []string{"ontology.revision.read"})
	if !errors.Is(err, commonapi.ErrBadRequest) || errors.Is(err, ErrTenantRoleKeyInvalid) {
		t.Fatalf("missing name misclassified as role key error: %v", err)
	}
}

func TestNormalizeTenantRoleAssignmentIDs(t *testing.T) {
	t.Run("sorts explicit role IDs", func(t *testing.T) {
		got, err := normalizeTenantRoleAssignmentIDs([]int64{9, 3, 7})
		if err != nil {
			t.Fatal(err)
		}
		if want := []int64{3, 7, 9}; !reflect.DeepEqual(got, want) {
			t.Fatalf("role IDs = %v, want %v", got, want)
		}
	})

	for name, roleIDs := range map[string][]int64{
		"empty":     nil,
		"duplicate": {3, 3},
		"invalid":   {0},
		"too many":  make([]int64, maxTenantRoleAssignmentBatchSize+1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := normalizeTenantRoleAssignmentIDs(roleIDs); !errors.Is(err, commonapi.ErrBadRequest) {
				t.Fatalf("error = %v, want bad request", err)
			}
		})
	}
}

func TestRoleAssignmentConflictClassification(t *testing.T) {
	const overlap = "role assignment validity interval overlaps an existing assignment"
	const suffix = "\n[10.0.0.1:2882] [timestamp] [trace]"
	for _, tc := range []struct {
		name    string
		number  uint16
		message string
		want    error
	}{
		{"trigger", 1062, overlap, ErrTenantRoleAssignmentAlreadyExists},
		{"observer", 1062, overlap + suffix, ErrTenantRoleAssignmentAlreadyExists},
		{"other unique key", 1062, "Duplicate entry '" + overlap + "' for key 'PRIMARY'", commonapi.ErrConflict},
		{"different diagnostic", 1062, overlap + "\n[other]", commonapi.ErrConflict},
		{"lock timeout", 1205, overlap, nil},
		{"deadlock", 1213, overlap, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { pool.Close() })
			// Use the real translation policy on the local connection. No SQL
			// reaches the driver because the callback supplies the diagnostic.
			db.Dialector, err = platformmysql.Dialector(database.Config{DBName: "system"})
			if err != nil {
				t.Fatal(err)
			}
			db.TranslateError = true
			cause := &mysql.MySQLError{Number: tc.number, Message: tc.message}
			if err := db.Callback().Create().Before("gorm:create").Register("test:overlap", func(tx *gorm.DB) { tx.AddError(cause) }); err != nil {
				t.Fatal(err)
			}
			err = NewRepository(db).CreateTenantRoleAssignment(t.Context(), &RoleAssignment{})
			if !db.TranslateError {
				t.Fatal("error translation disabled outside this write")
			}
			if tc.want == nil {
				if !errors.Is(err, cause) {
					t.Fatalf("lost original error: %v", err)
				}
			} else if err != tc.want || !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// Exercise the service's real batch transaction without an external database.
// SQLite supplies the rollback, not the production lock or interval semantics.
func TestRoleAssignmentBatchRollback(t *testing.T) {
	db := newIdentityTransactionDB(t)
	if err := db.AutoMigrate(&Principal{}, &Tenant{}, &TenantMembership{}, &Role{}, &RoleAssignment{}, &AuditLog{}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"CREATE TABLE system.permissions(id INTEGER PRIMARY KEY, permission_key TEXT, status TEXT)",
		"CREATE TABLE system.role_permissions(role_id INTEGER, permission_id INTEGER)",
		"CREATE TRIGGER system.bump AFTER INSERT ON role_assignments BEGIN UPDATE principals SET authorization_version=authorization_version+1 WHERE id=NEW.principal_id; END",
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []any{
		&Principal{ID: 1, PrincipalType: PrincipalTypeUser},
		&Principal{ID: 2, PrincipalType: PrincipalTypeUser, AuthorizationVersion: 7},
		&Tenant{ID: 1, Code: "test", Name: "Test"},
		&TenantMembership{ID: 1, TenantID: 1, PrincipalID: 2, SourceType: "manual", JoinedAt: time.Now()},
		&Role{ID: 1, RoleKey: "one", RoleType: "tenant_builtin", Status: "active", AllowedScopeTypes: DBStringList{"tenant"}, AllowedPrincipalTypes: DBStringList{"user"}},
		&Role{ID: 2, RoleKey: "two", RoleType: "tenant_builtin", Status: "active", AllowedScopeTypes: DBStringList{"tenant"}, AllowedPrincipalTypes: DBStringList{"user"}},
	} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	check := func(tx *gorm.DB, want int) {
		t.Helper()
		var grants, audits, version int
		err := tx.Session(&gorm.Session{NewDB: true}).Raw(`SELECT (SELECT COUNT(*) FROM system.role_assignments),
			(SELECT COUNT(*) FROM system.audit_logs WHERE event_name='iam.tenant_role_assignment.created'),
			(SELECT authorization_version FROM system.principals WHERE id=2)`).Row().Scan(&grants, &audits, &version)
		if err != nil || grants != want || audits != want || version != 7+want {
			t.Fatalf("grants=%d audits=%d version=%d: %v", grants, audits, version, err)
		}
	}
	if err := db.Callback().Create().Before("gorm:create").Register("test:second-grant", func(tx *gorm.DB) {
		if a, ok := tx.Statement.Dest.(*RoleAssignment); ok && a.RoleID == 2 {
			check(tx, 1)
			tx.AddError(&mysql.MySQLError{Number: 1062, Message: "role assignment validity interval overlaps an existing assignment"})
		}
	}); err != nil {
		t.Fatal(err)
	}
	got, err := NewTenantRoleService(NewRepository(db), time.Now).CreateAssignments(t.Context(), CreateTenantRoleAssignmentsInput{
		TenantID: 1, MembershipID: 1, ActorPrincipalID: 1, RoleIDs: []int64{2, 1}, Reason: "partial assignment",
	})
	if len(got) != 0 || !errors.Is(err, ErrTenantRoleAssignmentAlreadyExists) {
		t.Fatalf("grants=%d overlap=%v", len(got), err)
	}
	check(db, 0)
}

func TestAssignmentExpiryAtStoragePrecision(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 59, 59, 999999000, time.FixedZone("UTC+8", 8*3600))
	if expiry, err := assignmentExpiry(nil, now); expiry != nil || err != nil {
		t.Fatalf("unbounded: %v %v", expiry, err)
	}
	for _, delta := range []time.Duration{-time.Microsecond, 0, 999 * time.Nanosecond, time.Microsecond, time.Microsecond + 999*time.Nanosecond} {
		input := now.Add(delta)
		expiry, err := assignmentExpiry(&input, now.UTC())
		if delta < time.Microsecond {
			if expiry != nil || !errors.Is(err, commonapi.ErrBadRequest) {
				t.Fatalf("accepted empty interval %s: %v %v", delta, expiry, err)
			}
		} else if err != nil || expiry == nil || !expiry.Equal(now.Add(time.Microsecond)) {
			t.Fatalf("duration %s: %v %v", delta, expiry, err)
		}
		if !input.Equal(now.Add(delta)) {
			t.Fatal("modified caller timestamp")
		}
	}
}
