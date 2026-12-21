package engineaccess

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestTableWriteScope(t *testing.T) {
	for _, pair := range [][2]string{{"postgresql", "schema"}, {"mysql", "database"}} {
		p := plugin.TabularItemPath(12, pair[1], "sales", "orders")
		b, err := authorizationfacts.NativeCandidateBinding(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"insert", "update", "delete", "overwrite", "alter_schema", "drop", "create"} {
			for depth := 1; depth <= 3; depth++ {
				target := p
				target.Segments = target.Segments[:depth]
				recursive := true
				cmd := CreateIndependentGrantInput{RequestID: uuid.New(), EngineID: 12, RecipientType: "user", RecipientID: 2, CatalogPath: target, Action: action, ExpiryMode: "until_revoked", Reason: "write test", NodeRecursive: &recursive}
				if depth == 3 {
					cmd.NodeRecursive = nil
					cmd.ItemFingerprint = b.ItemFingerprint
					cmd.ExpectedBoundaryHash = b.BoundaryHash
				}
				if !validWritePath(pair[0], target) || validWritePath("mongodb", target) {
					t.Fatalf("wrong engine: %+v", target)
				}
				for _, recipient := range []string{"user", "department", "project_group"} {
					cmd.RecipientType = recipient
					cmd.ConfirmDropGrant = action == "drop"
					want := action != "create" || depth < 3
					if want {
						wrong := cmd
						wrong.ConfirmDropGrant = !cmd.ConfirmDropGrant
						if _, err := prepareIndependentGrant(wrong); err == nil {
							t.Fatalf("invalid confirmation %s %s", action, recipient)
						}
					}
					_, err := prepareIndependentGrant(cmd)
					if (err == nil) != want {
						t.Fatalf("%s %d %s %s: %v", pair[0], depth, action, recipient, err)
					}
				}
				recursive = false
				cmd.RecipientType = "user"
				if depth < 3 {
					if _, err := prepareIndependentGrant(cmd); err == nil {
						t.Fatal("noncanonical scope")
					}
				}
			}
		}
	}
	for _, p := range []plugin.EngineCatalogPath{plugin.FileDirectoryPath(12, "folder"), plugin.TabularNamespacePath(12, "schema", "pg_catalog"), plugin.TabularNamespacePath(12, "schema", "addp_transfer"), plugin.TabularNamespacePath(12, "database", "information_schema"), plugin.TabularItemPath(12, "database", "sales", "_addp_transfer_cdc_approvals")} {
		if validWritePath("postgresql", p) || validWritePath("mysql", p) {
			t.Fatalf("not a business target: %+v", p)
		}
	}
}

type writeProof struct {
	independentVerifierFunc
	hash string
}

func (v *writeProof) VerifyTableWriteTarget(c context.Context, tenant int64, p plugin.EngineCatalogPath, _ string) (int64, string, error) {
	version, err := v.independentVerifierFunc(c, tenant, p)
	return version, v.hash, err
}

func exerciseTableWrites(t *testing.T, db *gorm.DB, roleService *iam.TenantRoleService, admin int64, ordinary Actor, user userProvenance, department int64, groupMember *iam.ManagedOrganizationMembership) {
	t.Helper()
	ctx := t.Context()
	// Root grants appear in all descendant history. Keep them off the read fixture engine.
	tenant := uint(ordinary.TenantID)
	engine := models.Engine{Name: "Table write fixture", EngineType: "postgresql", TenantID: &tenant, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": "write.invalid", "database": "fixture", "port": 5432, "user": "writer"}, IdentityKey: models.JSONString(`{"host":"write.invalid","port":"5432","database":"fixture"}`)}
	if err := db.Table("system.engines").Create(&engine).Error; err != nil {
		t.Fatal(err)
	}
	now := testDatabaseClock(t, db)()
	if err := db.Create(&Delegation{TenantID: ordinary.TenantID, EngineID: int64(engine.ID), TenantMembershipID: ordinary.MembershipID, Status: "active", Version: 1, GrantedByPrincipalID: admin, GrantedAt: now, ExpiresAt: now.Add(15 * time.Minute), GrantReason: "Write fixture only"}).Error; err != nil {
		t.Fatal(err)
	}
	path := plugin.TabularItemPath(engine.ID, "schema", "sales", "orders")
	binding, err := authorizationfacts.NativeCandidateBinding(path)
	if err != nil {
		t.Fatal(err)
	}
	reader := testMetaFacts{paths: []plugin.EngineCatalogPath{path}}
	cmd := CreateIndependentGrantInput{EngineID: int64(engine.ID), Actor: ordinary, CatalogPath: path, ItemFingerprint: binding.ItemFingerprint, ExpectedBoundaryHash: binding.BoundaryHash, RecipientType: "user", ExpiryMode: "until_revoked", Reason: "Write fixture"}
	kind := path.Segments[1].Term
	other := plugin.TabularItemPath(path.EngineID, kind, path.Segments[1].Name+"2", "other")
	future := plugin.TabularItemPath(path.EngineID, kind, path.Segments[1].Name, "new_table")
	reader.paths = append(reader.paths, other, future)
	proof := &writeProof{hash: strings.Repeat("a", 64)}
	service := NewService(NewRepository(db), func(*models.Engine) bool { return true }).WithAuthorizationFactsReader(reader).WithIndependentTargetVerifier(proof)
	service.WithNodeIdentityReader(nodeIdentityReaderFunc(func(c context.Context, tenant uint, q authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, error) {
		return &authorizationfacts.NodeIdentity{TenantID: tenant, Target: q.Target, Exists: true}, nil
	}))
	cmd.RecipientID = user.PrincipalID
	cmd.RequestID = uuid.New()
	cmd.Action = "insert"
	if _, err := service.CreateIndependentGrant(ctx, cmd); !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("read issuer gained write: %v", err)
	}
	approver, err := roleService.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: ordinary.TenantID, RoleKey: "custom.write_approver", Name: "Write approver", PermissionKeys: []string{"system.engine_access_grant.approve"}, ActorPrincipalID: admin})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roleService.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: ordinary.TenantID, MembershipID: ordinary.MembershipID, RoleIDs: []int64{approver.ID}, ActorPrincipalID: admin, Reason: "explicit write approval"}); err != nil {
		t.Fatal(err)
	}
	principal, err := iam.NewRepository(db).GetPrincipal(ctx, ordinary.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	ordinary.AuthorizationVersion = principal.AuthorizationVersion
	cmd.Actor = ordinary
	proof.independentVerifierFunc = func(ctx context.Context, tenant int64, p plugin.EngineCatalogPath) (int64, error) {
		e, err := service.repository.engine(ctx, tenant, int64(p.EngineID), false)
		if err != nil {
			return 0, err
		}
		return e.Version, nil
	}
	exact, err := service.CreateIndependentGrant(ctx, cmd)
	if err != nil || exact.BoundaryHash != proof.hash {
		t.Fatalf("exact: %+v %v", exact, err)
	}
	issue := func(depth int, recipient string, id int64, expires *time.Time) CreateIndependentGrantInput {
		c := cmd
		c.RequestID = uuid.New()
		c.CatalogPath.Segments = path.Segments[:depth]
		recursive := true
		c.NodeRecursive = &recursive
		c.ExpectedBoundaryHash = ""
		c.ItemFingerprint = ""
		c.RecipientType, c.RecipientID = recipient, id
		if expires != nil {
			c.ExpiryMode = "at_time"
			c.ExpiresAt = expires
		}
		if _, err := service.CreateIndependentGrant(ctx, c); err != nil {
			t.Fatalf("issue %d: %v", depth, err)
		}
		return c
	}
	root := issue(1, "project_group", groupMember.OrganizationID, nil)
	schema := issue(2, "department", department, nil)
	observe := func(p plugin.EngineCatalogPath, want int) {
		t.Helper()
		filter := SourceGrantFilter{EffectiveWrite: true, CatalogPath: &p, RecipientType: "user", RecipientID: user.PrincipalID}
		rows, total, err := service.ListSourceGrantRelations(ctx, ordinary, cmd.EngineID, 1, 20, filter)
		if err != nil || total != int64(len(rows)) || (want == 0 && len(rows) != 0) || (want > 0 && (len(rows) != 1 || rows[0].Action != "insert" || !rows[0].Inspection.RuleCovered || len(rows[0].Inspection.Sources) != want)) {
			t.Fatalf("want %d: %+v %v", want, rows, err)
		}
	}
	observe(path, 3)
	listed, total, err := service.ListSourceGrantRelations(ctx, ordinary, cmd.EngineID, 1, 20, SourceGrantFilter{RecipientType: "user", RecipientID: user.PrincipalID})
	if err != nil || total != 3 {
		t.Fatalf("account sources: %d %v", total, err)
	}
	for _, record := range listed {
		if record.Inspection == nil || record.Inspection.RuleCovered || record.Inspection.Reason != "write_unverified" {
			t.Fatalf("offline list supplied write verdict: %+v", record)
		}
	}
	foreign := ordinary
	foreign.TenantID++
	if _, _, err := service.ListSourceGrantRelations(ctx, foreign, cmd.EngineID, 1, 10, SourceGrantFilter{RecipientType: "user", RecipientID: user.PrincipalID, CatalogPath: &path, EffectiveWrite: true}); err == nil {
		t.Fatal("cross-tenant observation")
	}

	observe(other, 1)
	observe(future, 2)
	observe(schema.CatalogPath, 2)
	rules, err := service.repository.readCurrentSourceRules(ctx, sourceReadRequest{TenantID: ordinary.TenantID, Source: user, Action: "read", Targets: []plugin.EngineCatalogPath{path}, Bindings: testReadBindings(path)})
	if err != nil || rules.Covered {
		t.Fatalf("write implies read: %+v %v", rules, err)
	}
	proof.hash = strings.Repeat("b", 64)
	observe(path, 2)
	retry, err := service.CreateIndependentGrant(ctx, cmd)
	if err != nil || retry.BoundaryHash != exact.BoundaryHash {
		t.Fatalf("replay rebound object: %v", err)
	}
	proof.hash = exact.BoundaryHash
	for i, c := range []CreateIndependentGrantInput{root, cmd, schema} {
		rev := RevokeGrantInput{Actor: ordinary, EngineID: c.EngineID, RequestID: c.RequestID, Reason: "remove one source"}
		for range 2 {
			if _, err := service.RevokeGrant(ctx, rev); err != nil {
				t.Fatal(err)
			}
		}
		observe(path, 2-i)
	}
	retry, err = service.CreateIndependentGrant(ctx, cmd)
	if err != nil || retry.Revocation == nil {
		t.Fatalf("lost withdrawal: %v", err)
	}
	observe(path, 0)
	// A different user's existing table can be managed through a department's
	// schema grant. Neither a similar schema name nor data writes imply drop.
	checkActions := func(target plugin.EngineCatalogPath, want ...string) {
		t.Helper()
		rows, total, err := service.ListSourceGrantRelations(ctx, ordinary, cmd.EngineID, 1, 20, SourceGrantFilter{EffectiveWrite: true, CatalogPath: &target, RecipientType: "user", RecipientID: user.PrincipalID})
		if err != nil || total != int64(len(want)) || len(rows) != len(want) {
			t.Fatalf("expected %v, got %+v %v", want, rows, err)
		}
		for i, row := range rows {
			if row.Action != want[i] || len(row.Inspection.Sources) != 1 {
				t.Fatalf("unexpected action %s, want %s", row.Action, want[i])
			}
		}
	}
	var revoke []CreateIndependentGrantInput
	for _, action := range []string{"insert", "update", "delete", "overwrite", "create", "alter_schema", "drop"} {
		c := schema
		c.RequestID = uuid.New()
		c.Action = action
		if action == "drop" {
			if _, err := service.CreateIndependentGrant(ctx, c); !errors.Is(err, commonapi.ErrBadRequest) {
				t.Fatalf("missing confirmation: %v", err)
			}
			c.ConfirmDropGrant = true
		}
		for range 2 {
			if _, err := service.CreateIndependentGrant(ctx, c); err != nil {
				t.Fatalf("department %s: %v", action, err)
			}
		}
		revoke = append(revoke, c)
		if action == "overwrite" {
			checkActions(path, "delete", "insert", "overwrite", "update")
		}
	}
	checkActions(path, "alter_schema", "delete", "drop", "insert", "overwrite", "update")
	checkActions(future, "alter_schema", "delete", "drop", "insert", "overwrite", "update")
	checkActions(other)
	checkActions(schema.CatalogPath, "alter_schema", "create", "delete", "drop", "insert", "overwrite", "update")
	for _, c := range revoke {
		if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: ordinary, EngineID: c.EngineID, RequestID: c.RequestID, Reason: "remove schema grant"}); err != nil {
			t.Fatal(err)
		}
		if c.Action == "drop" {
			var count int64
			if err := db.Table("system.audit_logs").Where("entity_id=? AND details->>'action'='drop' AND (event_name='system.engine_access_grant.revoked' OR (event_name='system.engine_access_grant.issued' AND details->>'confirm_drop_grant'='true'))", c.RequestID.String()).Count(&count).Error; err != nil || count != 2 {
				t.Fatalf("drop grant audits: %d %v", count, err)
			}
		}
	}
	observe(path, 0)
	// A live organization Grant cannot outlast the user's active membership.
	issue(1, "project_group", groupMember.OrganizationID, nil)
	observe(path, 1)
	organizations := iam.NewOrganizationService(iam.NewRepository(db), testDatabaseClock(t, db))
	if _, err := organizations.CloseProjectGroupMembership(ctx, iam.CloseOrganizationMembershipInput{
		TenantID: ordinary.TenantID, OrganizationID: groupMember.OrganizationID, MembershipID: groupMember.ID,
		Version: groupMember.Version, ActorPrincipalID: admin, Reason: "remove write membership",
	}); err != nil {
		t.Fatal(err)
	}
	observe(path, 0)

	// A qualified operator may approve their own parent-scope creation right.
	create := schema
	create.RequestID = uuid.New()
	create.Action = "create"
	create.RecipientType, create.RecipientID = "user", ordinary.PrincipalID
	if _, err := service.CreateIndependentGrant(ctx, create); err != nil {
		t.Fatal(err)
	}
	filter := SourceGrantFilter{EffectiveWrite: true, RecipientType: "user", RecipientID: ordinary.PrincipalID, CatalogPath: &create.CatalogPath}
	granted, _, err := service.ListSourceGrantRelations(ctx, ordinary, cmd.EngineID, 1, 20, filter)
	if err != nil || len(granted) != 1 || granted[0].Action != "create" || granted[0].Inspection.Sources[0].RequestID != create.RequestID {
		t.Fatalf("parent creation: %+v %v", granted, err)
	}
	filter.CatalogPath = &path
	if _, total, err := service.ListSourceGrantRelations(ctx, ordinary, cmd.EngineID, 1, 20, filter); err != nil || total != 0 {
		t.Fatalf("create applied to existing table: %d %v", total, err)
	}
	expiry := testDatabaseClock(t, db)().Add(2 * time.Second)
	issue(1, "user", user.PrincipalID, &expiry)
	observe(path, 1)
	for testDatabaseClock(t, db)().Before(expiry) {
		time.Sleep(25 * time.Millisecond)
	}
	observe(path, 0)
}
