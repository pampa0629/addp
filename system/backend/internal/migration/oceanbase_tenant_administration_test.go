package migration

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/infra/database/databasetest"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/common/schema"
	"github.com/addp/system/internal/iam"
	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestOceanBaseTenantRoleRevocation(t *testing.T) {
	if os.Getenv("ADDP_TEST_OCEANBASE_TENANT_REVOKE") != "1" {
		t.Skip("requires three disposable OceanBase endpoints with IAM fixture")
	}
	addresses := strings.Split(os.Getenv("ADDP_TEST_OCEANBASE_IAM_HOSTS"), ",")
	if len(addresses) != 3 || addresses[0] == addresses[1] || addresses[1] == addresses[2] || addresses[0] == addresses[2] {
		t.Fatal("expected three distinct OceanBase endpoints")
	}
	open := func(address, identity string) *gorm.DB {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			t.Fatal(err)
		}
		dialector, err := platformmysql.Dialector(database.Config{
			Host: host, Port: port, DBName: "system",
			User: os.Getenv(identity + "_USER"), Password: os.Getenv(identity + "_PASSWORD"),
		})
		if err != nil {
			t.Fatal(err)
		}
		db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		if !database.IsOceanBase(db) {
			t.Fatal("expected OceanBase")
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		return db.WithContext(t.Context())
	}
	deploy := open(addresses[0], "ADDP_DATABASE_DEPLOY")
	var runtime [3]*gorm.DB
	for i, address := range addresses {
		runtime[i] = open(address, "ADDP_DATABASE_RUNTIME")
	}
	account, host, err := mysqlRuntimeAccount(runtime[0])
	if err != nil {
		t.Fatal(err)
	}
	grantee := mysqlQuoteIdentifier(account) + "@" + mysqlQuoteIdentifier(host)
	if err := deploy.Exec("GRANT UPDATE ON system.role_assignments TO " + grantee).Error; err != nil {
		t.Fatal(err)
	}
	if err := PrepareOceanBaseTenantAdministration(deploy, runtime[0]); err == nil || !strings.Contains(err.Error(), "expected runtime write denial on system.role_assignments") {
		t.Fatalf("expected overprivileged runtime to block installation: %v", err)
	}
	var version, pending int
	if err := runtime[2].Raw(`SELECT version,pending_version FROM startup_schema_revision WHERE owner=?`,
		oceanBaseTenantAdministrationOwner).Row().Scan(&version, &pending); err != nil || version != 0 || pending != oceanBaseTenantAdministrationVersion {
		t.Fatalf("interrupted installation: version=%d pending=%d error=%v", version, pending, err)
	}
	if err := schema.RequireMySQL(runtime[2], oceanBaseTenantAdministrationOwner, oceanBaseTenantAdministrationVersion); err == nil {
		t.Fatal("incomplete installation was accepted")
	}
	if err := deploy.Exec("REVOKE UPDATE ON system.role_assignments FROM " + grantee).Error; err != nil {
		t.Fatal(err)
	}
	if err := PrepareOceanBaseTenantAdministration(deploy, runtime[0]); err != nil {
		t.Fatal(err)
	}
	if err := PrepareOceanBaseTenantAdministration(deploy, runtime[0]); err != nil {
		t.Fatal(err)
	}
	if err := schema.RequireMySQL(runtime[2], oceanBaseTenantAdministrationOwner, oceanBaseTenantAdministrationVersion); err != nil {
		t.Fatal(err)
	}

	// The full installation grants System DML on the existing principal lock slots.
	// This isolated fixture needs only the UPDATE privilege required for locking reads.
	if err := deploy.Exec("GRANT UPDATE ON system.iam_principal_lock_slots TO " + grantee).Error; err != nil {
		t.Fatal(err)
	}
	t.Run("tenant_authorization_readers_and_writer", func(t *testing.T) {
		readers := []*gorm.DB{runtime[0].Begin(), runtime[1].Begin()}
		for _, reader := range readers {
			if reader.Error != nil {
				t.Fatal(reader.Error)
			}
			defer reader.Rollback()
		}
		verify := func(tx *gorm.DB) error {
			principal, membership, tenant, err := iam.NewRepository(tx).LockUserAuthorizationSource(t.Context(), 10, 1, 1)
			if err == nil && (principal.ID != 10 || membership.PrincipalID != 10 || tenant.ID != 1) {
				return errors.New("authorization facts differ from the selected subject and tenant")
			}
			return err
		}
		if err := verify(readers[0]); err != nil {
			t.Fatal(err)
		}
		parallel := make(chan error, 1)
		go func() { parallel <- verify(readers[1]) }()
		select {
		case err := <-parallel:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("second authorization reader waited for the first")
		}
		entered, done := make(chan struct{}), make(chan error, 1)
		go func() {
			done <- iam.NewRepository(runtime[2]).Transaction(t.Context(), func(tx *iam.Repository) error {
				close(entered)
				_, err := tx.LockTenantForUpdate(t.Context(), 1)
				return err
			})
		}()
		<-entered
		for _, reader := range readers {
			select {
			case err := <-done:
				t.Fatalf("tenant writer finished with an authorization reader still active: %v", err)
			case <-time.After(300 * time.Millisecond):
			}
			if err := reader.Commit().Error; err != nil {
				t.Fatal(err)
			}
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("tenant writer waited after both authorization readers committed")
		}
	})

	var mysqlErr *mysqldriver.MySQLError
	err = runtime[1].Exec("UPDATE role_assignments SET status='revoked' WHERE id=1").Error
	if !errors.As(err, &mysqlErr) || mysqlErr.Number != 1142 {
		t.Fatalf("expected direct runtime writes to be rejected: %v", err)
	}
	revocationTime := time.Now().UTC().Truncate(time.Microsecond)
	revoke := func(db *gorm.DB, assignmentID, actorID int64) error {
		return iam.NewRepository(db).RevokeTenantRoleAssignment(t.Context(), assignmentID, actorID, "gate", revocationTime)
	}
	if err := revoke(runtime[1], 1, 10); !errors.As(err, &mysqlErr) || mysqlErr.Number != 1305 {
		t.Fatalf("expected autocommit invocation to fail: %v", err)
	}

	first := runtime[0].Begin()
	if first.Error != nil {
		t.Fatal(first.Error)
	}
	defer first.Rollback()
	if err := revoke(first, 1, 10); err != nil {
		t.Fatal(err)
	}

	second := runtime[1].Begin()
	if second.Error != nil {
		t.Fatal(second.Error)
	}
	defer second.Rollback()
	entered := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		close(entered)
		result <- revoke(second, 2, 10)
	}()
	<-entered
	select {
	case err := <-result:
		t.Fatalf("revoke finished before the first transaction committed: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := runtime[2].Transaction(func(tx *gorm.DB) error { return revoke(tx, 3, 20) }); err != nil {
		t.Fatalf("unrelated tenant revocation: %v", err)
	}
	if err := first.Commit().Error; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, commonapi.ErrBadRequest) || !strings.Contains(err.Error(), "tenant must retain an effective tenant administrator") {
			t.Fatalf("expected last-administrator denial: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("second revocation did not complete")
	}
	if err := second.Commit().Error; err != nil {
		t.Fatal(err)
	}

	for i, expected := range []string{"revoked/2", "active/1", "revoked/2", "active/1"} {
		var state string
		err := runtime[2].Raw(`SELECT CONCAT(a.status,'/',p.authorization_version)
			FROM role_assignments a JOIN principals p ON p.id=a.principal_id WHERE a.id=?`, i+1).Row().Scan(&state)
		if err != nil || state != expected {
			t.Fatalf("assignment %d: state=%q want=%q error=%v", i+1, state, expected, err)
		}
	}
	rollback := fmt.Errorf("roll back revocation after audit failure")
	if err := runtime[0].Transaction(func(tx *gorm.DB) error {
		if err := revoke(tx, 6, 20); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("rollback path: %v", err)
	}
	var state string
	if err := runtime[2].Raw(`SELECT CONCAT(a.status,'/',p.authorization_version,'/',g.generation)
		FROM role_assignments a JOIN principals p ON p.id=a.principal_id
		JOIN iam_tenant_administration_guard g ON g.tenant_id=a.tenant_id WHERE a.id=6`).Row().Scan(&state); err != nil || state != "active/1/1" {
		t.Fatalf("rolled-back assignment, subject version or tenant generation: %q, %v", state, err)
	}

	t.Run("revocation_commit_recovery", func(t *testing.T) {
		// Assignment 6 is still active after the preceding audit rollback.
		check := func(want string) {
			t.Helper()
			for i, db := range runtime {
				var got string
				err := db.Raw(`SELECT CONCAT(a.status,'/',p.authorization_version,'/',g.generation)
       FROM role_assignments a JOIN principals p ON p.id=a.principal_id
       JOIN iam_tenant_administration_guard g ON g.tenant_id=a.tenant_id
       WHERE a.id=6 AND a.principal_id=31 AND a.tenant_id=3`).Row().Scan(&got)
				if err != nil || got != want {
					t.Fatalf("observer %d revocation=%q want=%q: %v", i, got, want, err)
				}
			}
		}
		for _, durable := range []bool{false, true} {
			fault := databasetest.LoseCommitReply(t, runtime[0], 1, durable)
			err := fault.Transaction(func(tx *gorm.DB) error { return revoke(tx, 6, 30) })
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("revocation outcome: %v", err)
			}
			if durable {
				check("revoked/2/2")
			} else {
				check("active/1/1")
			}
		}
		if err := runtime[1].Transaction(func(tx *gorm.DB) error { return revoke(tx, 6, 30) }); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("duplicate revocation: %v", err)
		}
		if err := runtime[2].Transaction(func(tx *gorm.DB) error { return revoke(tx, 5, 30) }); !errors.Is(err, commonapi.ErrBadRequest) || !strings.Contains(err.Error(), "tenant must retain an effective tenant administrator") {
			t.Fatalf("last administrator: %v", err)
		}
		check("revoked/2/2")
	})

	t.Run("oauth_rejects_a_stale_authorization_snapshot", func(t *testing.T) {
		if err := deploy.Connection(func(conn *gorm.DB) error {
			if err := conn.Exec("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ").Error; err != nil {
				return err
			}
			return conn.Transaction(func(snapshot *gorm.DB) error {
				var status string
				read := func() error {
					return snapshot.Raw("SELECT status FROM principals WHERE id=70").Row().Scan(&status)
				}
				if err := read(); err != nil {
					return err
				}
				if status != "active" {
					return fmt.Errorf("unexpected initial OAuth subject status %q", status)
				}
				if err := runtime[2].Transaction(func(tx *gorm.DB) error {
					_, err := iam.NewRepository(tx).UpdatePrincipalStatus(t.Context(), 70, iam.PrincipalStatusSuspended, nil, nil)
					return err
				}); err != nil {
					return err
				}
				if err := read(); err != nil {
					return err
				}
				if status != "active" {
					return fmt.Errorf("repeatable read did not retain the pre-revocation snapshot: %q", status)
				}
				err := snapshot.Exec("CALL validate_oauth_service_client(70, 'tenant', 1, 'active')").Error
				if err == nil {
					return errors.New("OAuth accepted a stale authorization snapshot")
				}
				t.Logf("pre-revocation transaction refused: %v", err)
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		if err := runtime[2].Transaction(func(tx *gorm.DB) error {
			_, err := iam.NewRepository(tx).UpdatePrincipalStatus(t.Context(), 70, iam.PrincipalStatusActive, nil, nil)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("oauth_readers_and_revocation", func(t *testing.T) {
		verify := func(tx *gorm.DB) error {
			return tx.Exec("CALL validate_oauth_service_client(70, 'tenant', 1, 'active')").Error
		}
		first, second := deploy.Begin(), open(addresses[1], "ADDP_DATABASE_DEPLOY").Begin()
		if first.Error != nil || second.Error != nil {
			t.Fatalf("begin: %v, %v", first.Error, second.Error)
		}
		defer first.Rollback()
		defer second.Rollback()
		if err := verify(first); err != nil {
			t.Fatal(err)
		}
		parallel := make(chan error, 1)
		go func() { parallel <- verify(second) }()
		select {
		case err := <-parallel:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("second OAuth reader waited for the first")
		}
		entered, finished := make(chan struct{}), make(chan error, 1)
		go func() {
			finished <- runtime[2].Transaction(func(tx *gorm.DB) error {
				close(entered)
				_, err := iam.NewRepository(tx).UpdatePrincipalStatus(t.Context(), 70, iam.PrincipalStatusSuspended, nil, nil)
				return err
			})
		}()
		<-entered
		waitsForReader := func() {
			t.Helper()
			select {
			case err := <-finished:
				t.Fatalf("suspension completed while an OAuth reader held its slot: %v", err)
			case <-time.After(300 * time.Millisecond):
			}
		}
		waitsForReader()
		if err := first.Commit().Error; err != nil {
			t.Fatal(err)
		}
		waitsForReader()
		if err := second.Commit().Error; err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-finished:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("suspension did not proceed after releasing both OAuth readers")
		}
		if err := deploy.Transaction(verify); err == nil || !strings.Contains(err.Error(), "must match service principal ownership and active identity") {
			t.Fatalf("OAuth validation accepted a suspended principal: %v", err)
		}
	})

	t.Run("tenant_initialization_and_administrator_guard", func(t *testing.T) {
		if err := deploy.Exec("INSERT INTO tenants (id,code,name,description) VALUES (8,'eighth','Eighth','')").Error; err != nil {
			t.Fatal(err)
		}
		initialize := func() error {
			return deploy.Exec("UPDATE tenants SET initialized_at=CURRENT_TIMESTAMP(6), initialized_by_principal_id=10 WHERE id=8").Error
		}
		if err := initialize(); !errors.As(err, &mysqlErr) || mysqlErr.Number != 30001 {
			t.Fatalf("initialization without an administrator: %v", err)
		}
		if err := deploy.Exec("INSERT INTO tenant_memberships (tenant_id,principal_id,source_type,joined_at) VALUES (8,10,'bootstrap',CURRENT_TIMESTAMP(6))").Error; err != nil {
			t.Fatal(err)
		}
		if err := deploy.Exec("INSERT INTO role_assignments (principal_id,role_id,scope_type,tenant_id,source_type) VALUES (10,1,'tenant',8,'bootstrap')").Error; err != nil {
			t.Fatal(err)
		}
		for _, statement := range []string{
			"INSERT INTO principals (id,principal_type) VALUES (71,'service_principal')",
			`INSERT INTO service_principals (id,name,description,owner_scope,created_by_principal_id)
			 VALUES (71,'addp-transfer-continuous-worker','','platform',10)`,
			`INSERT INTO roles (id,role_key,name_i18n_key,description_i18n_key,role_type,allowed_scope_types,allowed_principal_types,immutable)
			 VALUES (2,'tenant.transfer_continuous_worker_runtime','test.name','test.description','tenant_builtin',JSON_ARRAY('tenant'),JSON_ARRAY('service_principal'),1),
			        (3,'tenant.transfer_runtime','test.name','test.description','tenant_builtin',JSON_ARRAY('tenant'),JSON_ARRAY('service_principal'),1)`,
		} {
			if err := deploy.Exec(statement).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := runtime[1].Transaction(func(tx *gorm.DB) error {
			var membershipID int64
			return tx.Raw("CALL system.create_iam_initial_membership(8,71,'bootstrap',CURRENT_TIMESTAMP(6),10)").Row().Scan(&membershipID)
		}); err != nil {
			t.Fatal(err)
		}
		assignRuntimeRole := func(roleID int64) error {
			return runtime[1].Transaction(func(tx *gorm.DB) error {
				var assignmentID int64
				return tx.Raw(`CALL system.create_iam_tenant_role_assignment(
					8,71,?,'bootstrap',CURRENT_TIMESTAMP(6),NULL,NULL,'built-in service runtime')`, roleID).Row().Scan(&assignmentID)
			})
		}
		if err := assignRuntimeRole(3); !errors.As(err, &mysqlErr) || mysqlErr.Number != 30002 {
			t.Fatalf("initialization accepted an unrelated runtime role: %v", err)
		}
		if err := assignRuntimeRole(2); err != nil {
			t.Fatalf("initialization rejected the continuous Transfer worker runtime role: %v", err)
		}
		if err := initialize(); err != nil {
			t.Fatal(err)
		}
		var generation int
		if err := runtime[1].Raw("SELECT generation FROM iam_tenant_administration_guard WHERE tenant_id=8").Row().Scan(&generation); err != nil || generation != 2 {
			t.Fatalf("tenant generation: %d, %v", generation, err)
		}
		if err := deploy.Exec("UPDATE roles SET status='disabled' WHERE id=1").Error; !errors.As(err, &mysqlErr) || mysqlErr.Number != 30001 {
			t.Fatalf("role loss bypassed the last-admin guard: %v", err)
		}
	})

	t.Run("membership_and_principal_lifecycle", func(t *testing.T) {
		mutateMembership := func(db *gorm.DB, id int64, status iam.TenantMembershipStatus) error {
			var endedAt *time.Time
			if status == iam.TenantMembershipStatusEnded {
				endedAt = &revocationTime
			}
			return iam.NewRepository(db).UpdateTenantMembershipLifecycle(t.Context(), id, status, endedAt, nil)
		}
		suspendPrincipal := func(db *gorm.DB, id int64) error {
			_, err := iam.NewRepository(db).UpdatePrincipalStatus(t.Context(), id, iam.PrincipalStatusSuspended, nil, nil)
			return err
		}
		assertLastAdministrator := func(err error) {
			t.Helper()
			if !errors.Is(err, commonapi.ErrBadRequest) || !strings.Contains(err.Error(), "tenant must retain an effective tenant administrator") {
				t.Fatalf("expected last-administrator denial: %v", err)
			}
		}
		if err := runtime[0].Transaction(func(tx *gorm.DB) error {
			return tx.Exec("CALL system.set_tenant_membership_lifecycle(7, 'suspended', 'ended', ?, NULL)", revocationTime).Error
		}); !errors.As(err, &mysqlErr) || mysqlErr.Number != 30002 {
			t.Fatalf("stale expected membership status: %v", err)
		}
		if err := runtime[0].Transaction(func(tx *gorm.DB) error {
			return tx.Exec("CALL system.set_iam_principal_status(40, 'suspended', 'suspended', NULL)").Error
		}); !errors.As(err, &mysqlErr) || mysqlErr.Number != 30002 {
			t.Fatalf("stale expected principal status: %v", err)
		}
		first := runtime[0].Begin()
		if first.Error != nil {
			t.Fatal(first.Error)
		}
		defer first.Rollback()
		if err := mutateMembership(first, 7, iam.TenantMembershipStatusSuspended); err != nil {
			t.Fatal(err)
		}
		entered, result := make(chan struct{}), make(chan error, 1)
		go func() {
			result <- runtime[1].Transaction(func(tx *gorm.DB) error {
				close(entered)
				return suspendPrincipal(tx, 41)
			})
		}()
		<-entered
		select {
		case err := <-result:
			t.Fatalf("competing principal suspension returned before membership commit: %v", err)
		case <-time.After(300 * time.Millisecond):
		}
		if err := runtime[2].Transaction(func(tx *gorm.DB) error {
			return mutateMembership(tx, 9, iam.TenantMembershipStatusEnded)
		}); err != nil {
			t.Fatalf("termination in unrelated tenant: %v", err)
		}
		if err := first.Commit().Error; err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-result:
			assertLastAdministrator(err)
		case <-time.After(8 * time.Second):
			t.Fatal("principal suspension did not complete after membership commit")
		}
		assertLastAdministrator(runtime[1].Transaction(func(tx *gorm.DB) error {
			return mutateMembership(tx, 10, iam.TenantMembershipStatusEnded)
		}))
		assertLastAdministrator(runtime[1].Transaction(func(tx *gorm.DB) error { return suspendPrincipal(tx, 60) }))

		var unchanged string
		if err := runtime[2].Raw(`SELECT CONCAT(p.status,'/',p.authorization_version,'/',g.generation)
			FROM principals p JOIN iam_tenant_administration_guard g ON g.tenant_id=6 WHERE p.id=60`).Row().Scan(&unchanged); err != nil || unchanged != "active/1/1" {
			t.Fatalf("cross-tenant rejection changed principal or earlier tenant version: %q, %v", unchanged, err)
		}
		if err := runtime[2].Transaction(func(tx *gorm.DB) error {
			return mutateMembership(tx, 14, iam.TenantMembershipStatusActive)
		}); err != nil {
			t.Fatal(err)
		}
		if err := runtime[1].Transaction(func(tx *gorm.DB) error { return suspendPrincipal(tx, 60) }); err != nil {
			t.Fatalf("suspension with an alternate administrator in every tenant: %v", err)
		}
		for _, outcome := range []struct {
			id    int
			state string
		}{{7, "suspended/2"}, {8, "active/1"}, {9, "ended/2"}, {10, "active/1"}, {11, "active/2"}} {
			var actual string
			if err := runtime[0].Raw(`SELECT CONCAT(m.status,'/',p.authorization_version) FROM tenant_memberships m
				JOIN principals p ON p.id=m.principal_id WHERE m.id=?`, outcome.id).Row().Scan(&actual); err != nil || actual != outcome.state {
				t.Fatalf("membership %d lifecycle state: %q want %q, error=%v", outcome.id, actual, outcome.state, err)
			}
		}
		if err := runtime[2].Raw(`SELECT CONCAT(p.status,'/',p.authorization_version,'/',g.generation)
			FROM principals p JOIN iam_tenant_administration_guard g ON g.tenant_id=7 WHERE p.id=60`).Row().Scan(&state); err != nil || state != "suspended/2/3" {
			t.Fatalf("cross-tenant suspension state: %q, %v", state, err)
		}
	})
}
