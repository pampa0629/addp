package migration

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"

	commonauth "github.com/addp/common/authorization"
	"github.com/addp/system/internal/iam"
	"gorm.io/gorm"
)

func prepareMySQLBrowserOrganization(t *testing.T, db *gorm.DB, member iam.TenantMembership) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if err := db.Exec(query, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO departments (id,tenant_id,code,name) VALUES (601,?,'root','Root')", member.TenantID)
	exec("INSERT INTO departments (id,tenant_id,parent_id,code,name) VALUES (602,?,601,'middle','Middle')", member.TenantID)
	exec("INSERT INTO departments (id,tenant_id,parent_id,code,name) VALUES (603,?,602,'leaf','Leaf')", member.TenantID)
	if err := db.Exec("UPDATE departments SET parent_id=603 WHERE id=601").Error; err == nil {
		t.Fatal("accepted a department cycle")
	}
	if err := db.Exec("INSERT INTO departments (id,tenant_id,parent_id,code,name) VALUES (604,?,604,'self','Self')", member.TenantID).Error; err == nil {
		t.Fatal("accepted a department as its own parent")
	}
	exec("INSERT INTO project_groups (id,tenant_id,code,name) VALUES (601,?,'team','Team')", member.TenantID)
	exec("INSERT INTO department_memberships (tenant_id,department_id,tenant_membership_id,membership_type) VALUES (?,603,?,'primary')", member.TenantID, member.ID)
	if err := db.Exec("INSERT INTO department_memberships (tenant_id,department_id,tenant_membership_id,membership_type) VALUES (?,601,?,'primary')", member.TenantID, member.ID).Error; err == nil {
		t.Fatal("accepted two active primary departments")
	}
	exec("INSERT INTO department_memberships (tenant_id,department_id,tenant_membership_id,membership_type) VALUES (?,601,?,'additional')", member.TenantID, member.ID)
	exec("INSERT INTO project_group_memberships (tenant_id,project_group_id,tenant_membership_id,relation_role) VALUES (?,601,?,'coordinator')", member.TenantID, member.ID)
	exec(`INSERT INTO roles (id,role_key,role_type,name_i18n_key,description_i18n_key,immutable,allowed_scope_types,allowed_principal_types)
		  VALUES (601,'tenant.browser_reader','tenant_builtin','name','description',1,JSON_ARRAY('tenant'),JSON_ARRAY('user'))`)
	exec(`INSERT INTO permissions (id,permission_key,owner_module,action,risk_level,allowed_scope_types,name_i18n_key,description_i18n_key)
		  VALUES (601,'sample.browser.read','sample','read','low',JSON_ARRAY('tenant'),'name','description')`)
	exec("INSERT INTO role_permissions (role_id,permission_id,source_type) VALUES (601,601,'product')")
	exec("INSERT INTO role_assignments (principal_id,role_id,scope_type,tenant_id,source_type) VALUES (?,601,'tenant',?,'bootstrap')", member.PrincipalID, member.TenantID)

}

func verifyMySQLBrowserOrganization(t *testing.T, db *gorm.DB, member iam.TenantMembership, token string) {
	t.Helper()
	ctx := context.Background()
	repo := iam.NewRepository(db)
	departments, total, err := repo.ListDepartments(ctx, member.TenantID, 1, 3, "", nil)
	if err != nil || total != 3 || len(departments) != 3 || departments[0].ID != 601 || departments[1].ID != 602 || departments[2].ID != 603 {
		t.Fatalf("department hierarchy order: rows=%v total=%d error=%v", departments, total, err)
	}
	for _, tc := range []struct {
		name   string
		list   func(context.Context, int64, string, int, int) ([]iam.CatalogReferenceCandidate, int64, error)
		search string
		id     int64
	}{
		{"department", repo.ListCatalogDepartmentCandidates, " iDd ", 602},
		{"project group", repo.ListCatalogProjectGroupCandidates, "eAm", 601},
		{"user", repo.ListCatalogUserCandidates, "oThEr Us", member.PrincipalID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, total, err := tc.list(ctx, member.TenantID, tc.search, 1, 1)
			if err != nil || total != 1 || len(rows) != 1 || rows[0].ID != tc.id {
				t.Fatalf("search: rows=%v total=%d error=%v", rows, total, err)
			}
			rows, total, err = tc.list(ctx, member.TenantID, tc.search, 2, 1)
			if err != nil || total != 1 || len(rows) != 0 {
				t.Fatalf("second page: rows=%v total=%d error=%v", rows, total, err)
			}
			rows, total, err = tc.list(ctx, 999999, tc.search, 1, 1)
			if err != nil || total != 0 || len(rows) != 0 {
				t.Fatalf("other tenant: rows=%v total=%d error=%v", rows, total, err)
			}
		})
	}
	resolver, err := iam.NewAuthContextService(repo)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := resolver.ResolveFirstPartyAccessToken(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	depts, groups := identity.Organization.Departments, identity.Organization.ProjectGroups
	if len(identity.Authorization.RoleAssignments) != 1 || !commonauth.HasContextPermissions(*identity, "sample.browser.read") ||
		identity.Principal.ID != strconv.FormatInt(member.PrincipalID, 10) || identity.Context.TenantID == nil ||
		*identity.Context.TenantID != strconv.FormatInt(member.TenantID, 10) || len(depts) != 2 ||
		depts[0].DepartmentID != "601" || len(depts[0].AncestorIDs) != 0 ||
		depts[1].DepartmentID != "603" || !slices.Equal(depts[1].AncestorIDs, []string{"601", "602"}) ||
		len(groups) != 1 || groups[0].ProjectGroupID != "601" || groups[0].RelationRole != "coordinator" {
		t.Fatal("browser identity, department hierarchy or project membership mismatch")
	}
	t.Run("department_tree_transaction_lock", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		for _, commit := range []bool{true, false} {
			holder := db.WithContext(ctx).Begin()
			if holder.Error != nil {
				t.Fatal(holder.Error)
			}
			defer holder.Rollback()
			if err := iam.NewRepository(holder).LockDepartmentStructure(ctx, member.TenantID); err != nil {
				t.Fatal(err)
			}

			// A second transaction must encounter the held row immediately.
			contender := db.WithContext(ctx).Begin()
			if contender.Error != nil {
				t.Fatal(contender.Error)
			}
			defer contender.Rollback()
			var id int64
			err := contender.Raw("SELECT id FROM system.tenants WHERE id = ? FOR UPDATE NOWAIT", member.TenantID).Row().Scan(&id)
			var locked *mysqlDriver.MySQLError
			if !errors.As(err, &locked) || locked.Number != 3572 {
				t.Fatalf("expected MySQL NOWAIT conflict, got %v", err)
			}
			if commit {
				err = holder.Commit().Error
			} else {
				err = holder.Rollback().Error
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := iam.NewRepository(contender).LockDepartmentStructure(ctx, member.TenantID); err != nil {
				t.Fatal(err)
			}
			if err := contender.Rollback().Error; err != nil {
				t.Fatal(err)
			}
		}
		requestID := uuid.NewString()
		principalType, contextType := iam.PrincipalTypeUser, iam.ContextTypeTenant
		service := iam.NewOrganizationService(repo, nil)
		department, err := service.CreateDepartment(ctx, iam.CreateDepartmentInput{
			TenantID: member.TenantID, ActorPrincipalID: member.PrincipalID, Code: "tree_lock_probe", Name: "Tree lock probe",
			Audit: iam.AuditMetadata{RequestID: &requestID, TenantID: &member.TenantID, PrincipalID: &member.PrincipalID,
				PrincipalType: &principalType, ContextType: &contextType},
		})
		if err != nil {
			t.Fatal(err)
		}
		if department.ID <= 0 || department.TenantID != member.TenantID || department.Version != 1 || department.Status != iam.DepartmentStatusActive {
			t.Fatalf("unexpected created department: %+v", department)
		}
		var count int
		err = db.Raw("SELECT COUNT(*) FROM system.audit_logs WHERE request_id=? AND tenant_id=? AND event_name='iam.department.created' AND entity_id=?", requestID, member.TenantID, strconv.FormatInt(department.ID, 10)).Row().Scan(&count)
		if err != nil || count != 1 {
			t.Fatalf("department creation audit: count=%d err=%v", count, err)
		}
	})
	rollback := errors.New("roll back fixture change after checking invalidation")
	err = db.Transaction(func(tx *gorm.DB) error {
		before, err := iam.NewRepository(tx).GetPrincipal(ctx, member.PrincipalID)
		if err != nil {
			return err
		}
		if err = tx.Exec("UPDATE project_groups SET status='closed' WHERE id=601").Error; err != nil {
			return err
		}
		after, err := iam.NewRepository(tx).GetPrincipal(ctx, member.PrincipalID)
		if err != nil {
			return err
		}
		if after.AuthorizationVersion != before.AuthorizationVersion+1 {
			t.Fatal("group closure failed to invalidate the holder")
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
}
