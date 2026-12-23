package engineaccess

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/doris"
	"github.com/addp/common/engine/plugins/postgresql"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func exerciseDevelopQueryReadGrants(t *testing.T, db *gorm.DB, path plugin.EngineCatalogPath, tenant, admin int64, roles *iam.TenantRoleService,
	newUser func(*testing.T, time.Duration) (userProvenance, time.Time), grant func(*testing.T, string, int64, *time.Time) uuid.UUID, revoke func(*testing.T, uuid.UUID), actor Actor, credential func(*testing.T, userProvenance) string) {
	t.Run("Notebook ordinary user PostgreSQL grants", func(t *testing.T) {
		ctx := t.Context()
		engine := db.Table("system.engines").Where("id=?", path.EngineID)
		var initialStatus string
		if err := engine.Select("connection_status").Scan(&initialStatus).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Table("system.engines").Where("id=?", path.EngineID).Update("connection_status", "online").Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Table("system.engines").Where("id=?", path.EngineID).Update("connection_status", initialStatus).Error; err != nil {
				t.Error(err)
			}
		})
		user, _ := newUser(t, time.Hour)
		role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenant, RoleKey: "custom.notebook_source_read", Name: "Notebook source reader", PermissionKeys: []string{"develop.task.read", "develop.task.execute", "develop.notebook.update", "develop.data_read.execute"}, ActorPrincipalID: admin})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: tenant, MembershipID: user.MembershipID, RoleIDs: []int64{role.ID}, ActorPrincipalID: admin, Reason: "Notebook source fixture"}); err != nil {
			t.Fatal(err)
		}
		sessions, err := iam.NewNotebookSessionAuthorizationService(iam.NewRepository(db))
		if err != nil {
			t.Fatal(err)
		}
		id := uuid.New()
		trace := "notebook-grants"
		issued, err := sessions.Issue(ctx, iam.IssueNotebookSessionAuthorizationInput{SourceAccessToken: credential(t, user), SessionID: id, TaskID: 41, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &trace}})
		if err != nil {
			t.Fatal(err)
		}
		var serviceID int64
		if err = db.Table("system.service_principals").Select("id").Where("name=?", "addp-develop").Scan(&serviceID).Error; err != nil {
			t.Fatal(err)
		}
		typ, contextType := iam.PrincipalTypeServicePrincipal, iam.ContextTypeTenant
		audit := iam.AuditMetadata{RequestID: &trace, PrincipalID: &serviceID, PrincipalType: &typ, ContextType: &contextType, TenantID: &tenant}
		input := iam.AuthorizeNotebookEngineCatalogInput{SessionID: id, AuthorizationID: issued.ID, ServicePrincipalID: serviceID, ServiceClientID: "addp-develop", TenantID: tenant, Audit: audit}
		session, err := sessions.ReviewNavigation(ctx, input, false)
		if err != nil || session.CanBrowseOtherEngines {
			t.Fatalf("unexpected management access: %+v %v", session, err)
		}
		derived, err := sessions.DeriveExecutionEngineAccess(ctx, iam.DeriveNotebookExecutionEngineAccessInput{SessionID: id, AuthorizationID: issued.ID, EngineID: int64(path.EngineID), ExecutionID: uuid.New(), ServicePrincipalID: serviceID, ServiceClientID: "addp-develop", TenantID: tenant, ExpiresIn: time.Minute, Audit: audit})
		if err != nil {
			t.Fatal(err)
		}
		var version int64
		if err = db.Table("system.engines").Select("version").Where("id=?", path.EngineID).Scan(&version).Error; err != nil {
			t.Fatal(err)
		}
		other := plugin.TabularItemPath(path.EngineID, "schema", "public", "ungranted_notebook")
		svc := NewService(NewRepository(db), nil).WithAuthorizationFactsReader(testMetaFacts{paths: []plugin.EngineCatalogPath{path, other}})
		request := client.DevelopQueryReadRequest{NotebookSessionID: id.String(), AuthorizationID: strconv.FormatInt(derived.AuthorizationID, 10), ExecutionID: derived.ExecutionID.String(), EngineID: strconv.Itoa(int(path.EngineID)), EngineVersion: strconv.FormatInt(version, 10)}
		check := func(want bool, paths ...plugin.EngineCatalogPath) {
			t.Helper()
			request.ReadSet, err = plugin.NewQueryReadSet(paths...)
			if err != nil {
				t.Fatal(err)
			}
			result, err := svc.CheckDevelopQueryRead(ctx, tenant, request)
			if want && (err != nil || result == nil) || !want && (!errors.Is(err, commonapi.ErrForbidden) || result != nil) {
				t.Fatalf("expected source access %t, got %+v %v", want, result, err)
			}
		}
		visibility := func(want bool) {
			t.Helper()
			targets := []plugin.EngineCatalogPath{path, other}
			visible, err := svc.CheckNotebookTableVisibility(ctx, session, targets)
			if err != nil || len(visible) != 2 || visible[0] != want || visible[1] {
				t.Fatal("table visibility", visible, err)
			}
			q := shared.SourceNavigationCheckRequest{Targets: []plugin.EngineCatalogPath{plugin.EngineCatalogRootPath(plugin.TabularCatalogModel("schema"), path.EngineID)}}
			v, err := svc.CheckNotebookNavigation(ctx, session, q)
			if err != nil || !v.MatchesNavigation(q) || v.Targets[0].Visible != want {
				t.Fatal("engine visibility", v, err)
			}
		}
		visibility(false)
		check(false, path)
		g := grant(t, "user", user.PrincipalID, nil)
		visibility(true)
		check(true, path)
		check(false, other)
		check(false, path, other)
		request.NotebookSessionID = uuid.NewString()
		check(false, path)
		request.NotebookSessionID = id.String()
		revoke(t, g)
		visibility(false)
		check(false, path)
		t.Run("existing MongoDB reader without data Grant", func(t *testing.T) {
			tenantID := uint(tenant)
			mongo := models.Engine{Name: "Notebook MongoDB access fixture", EngineType: "mongodb", TenantID: &tenantID,
				LifecycleState: "active", ConnectionStatus: "online", ConnectionInfo: models.ConnectionInfo{}, IdentityKey: models.JSONString(`{"host":"notebook.invalid","database":"fixture"}`)}
			if err := db.Table("system.engines").Create(&mongo).Error; err != nil {
				t.Fatal(err)
			}
			accessInput := iam.DeriveNotebookExecutionEngineAccessInput{SessionID: id, AuthorizationID: issued.ID, EngineID: int64(mongo.ID), ExecutionID: uuid.New(), ServicePrincipalID: serviceID, ServiceClientID: "addp-develop", TenantID: tenant, ExpiresIn: time.Minute, Audit: audit}
			if _, err := sessions.DeriveExecutionEngineAccess(ctx, accessInput); !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatalf("unexpected ordinary MongoDB derivation: %v", err)
			}
			reader, _ := newUser(t, time.Hour)
			readerRole, err := iam.NewRepository(db).GetActiveBuiltinRoleByKey(ctx, "tenant.engine_management_reader")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: tenant, MembershipID: reader.MembershipID, RoleIDs: []int64{role.ID, readerRole.ID}, ActorPrincipalID: admin, Reason: "Existing Notebook account"}); err != nil {
				t.Fatal(err)
			}
			readerID := uuid.New()
			original, err := sessions.Issue(ctx, iam.IssueNotebookSessionAuthorizationInput{SourceAccessToken: credential(t, reader), SessionID: readerID, TaskID: 42, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &trace}})
			if err != nil {
				t.Fatal(err)
			}
			input.SessionID, input.AuthorizationID = readerID, original.ID
			if scope, err := sessions.Authorize(ctx, input); err != nil || !scope.CanBrowseOtherEngines {
				t.Fatalf("MongoDB catalog unavailable: %v", err)
			}
			accessInput.SessionID, accessInput.AuthorizationID = readerID, original.ID
			access, err := sessions.DeriveExecutionEngineAccess(ctx, accessInput)
			if err != nil {
				t.Fatal(err)
			}
			executions, err := iam.NewExecutionAuthorizationService(iam.NewRepository(db))
			if err != nil {
				t.Fatal(err)
			}
			_, err = executions.AuthorizeEngineAccess(ctx, iam.AuthorizeExecutionEngineAccessInput{AuthorizationID: access.AuthorizationID, ExecutionID: access.ExecutionID, EngineID: int64(mongo.ID), RequiredEffects: []string{"read"}, ServicePrincipalID: serviceID, ServiceClientID: "addp-develop", TenantID: tenant, Audit: audit})
			if err != nil {
				t.Fatalf("MongoDB read execution access: %v", err)
			}
		})
	})
	t.Run("Develop query current Grants and final Meta recheck", func(t *testing.T) {
		// The physical source probe gets its own clock before the existing cases.
		t.Run("Develop native PostgreSQL source table scans", func(t *testing.T) {
			exercisePostgreSQLSourceScans(t, db, tenant, admin, roles, newUser, credential)
		})
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		user, _ := newUser(t, time.Hour)
		role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenant, RoleKey: "custom.query_source_read", Name: "Query source read fixture", PermissionKeys: []string{"develop.task.execute", "develop.data_read.execute"}, ActorPrincipalID: admin})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: tenant, MembershipID: user.MembershipID, RoleIDs: []int64{role.ID}, ActorPrincipalID: admin, Reason: "Query source fixture"}); err != nil {
			t.Fatal(err)
		}
		token := credential(t, user)
		executions, err := iam.NewExecutionAuthorizationService(iam.NewRepository(db))
		if err != nil {
			t.Fatal(err)
		}
		requestID := "develop-query-source"
		issued, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{SourceAccessToken: token, Audience: "develop", ExecutionID: uuid.New(), Accesses: []iam.ExecutionEngineAccessScope{{EngineID: int64(path.EngineID), Effects: []string{"read"}}}, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &requestID}})
		if err != nil {
			t.Fatal(err)
		}
		var version int64
		if err := db.Table("system.engines").Select("version").Where("id=?", path.EngineID).Scan(&version).Error; err != nil {
			t.Fatal(err)
		}
		set, _ := plugin.NewQueryReadSet(path)
		request := client.DevelopQueryReadRequest{AuthorizationID: strconv.FormatInt(issued.ID, 10), ExecutionID: issued.ExecutionID.String(), EngineID: strconv.FormatUint(uint64(path.EngineID), 10), EngineVersion: strconv.FormatInt(version, 10), ReadSet: set, SampleCredential: token}
		metaCalls := 0
		var afterMeta func()
		other := plugin.TabularItemPath(path.EngineID, "schema", "public", "ungranted_query_join")
		service := NewService(NewRepository(db), nil).WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, actualTenant uint, fingerprint string) (*authorizationfacts.AuthorizationFacts, error) {
			metaCalls++
			if actualTenant != uint(tenant) {
				t.Fatal("wrong Meta tenant")
			}
			if afterMeta != nil {
				afterMeta()
			}
			for _, target := range []plugin.EngineCatalogPath{path, other} {
				facts := testBindingFacts(target)
				if facts.ItemFingerprint == fingerprint {
					return &facts, nil
				}
			}
			t.Fatalf("unexpected query source fingerprint %q", fingerprint)
			return nil, nil
		}))
		check := func(allowed bool) {
			t.Helper()
			result, err := service.CheckDevelopQueryRead(ctx, tenant, request)
			if allowed {
				if err != nil || result == nil || !result.ExpiresAt.After(result.ObservedAt) {
					t.Fatalf("source observation=%+v err=%v", result, err)
				}
			} else if result != nil || !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatalf("uncovered source admitted: %+v %v", result, err)
			}
		}
		check(false)
		id := grant(t, "user", user.PrincipalID, nil)
		check(true)
		t.Run("pool edits preserve only valid source versions", func(t *testing.T) {
			engine := db.Table("system.engines").Where("id=?", path.EngineID)
			if err := engine.Updates(map[string]any{"version": version + 2, "pool_only_since_version": version}).Error; err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := engine.Updates(map[string]any{"version": version, "pool_only_since_version": nil}).Error; err != nil {
					t.Error(err)
				}
				request.EngineVersion = strconv.FormatInt(version, 10)
			}()
			for _, v := range []int64{version, version + 1, version + 2, version + 3} {
				request.EngineVersion = strconv.FormatInt(v, 10)
				check(v <= version+2)
			}
			request.EngineVersion = strconv.FormatInt(version, 10)
			if err := engine.Updates(map[string]any{"version": version + 3, "pool_only_since_version": nil}).Error; err != nil {
				t.Fatal(err)
			}
			check(false)
		})
		request.ReadSet, err = plugin.NewQueryReadSet(path, other)
		if err != nil {
			t.Fatal(err)
		}
		check(false)
		request.ReadSet = set
		revoke(t, id)
		check(false)
		id = grant(t, "user", user.PrincipalID, nil)
		afterMeta = func() { revoke(t, id) }
		check(false) // Meta preparation must not preserve the earlier Grant.
		afterMeta = nil
		before := metaCalls
		request.ReadSet, _ = plugin.NewQueryReadSet()
		check(true)
		if metaCalls != before {
			t.Fatal("proven empty source enumerated Meta")
		}
		for _, engineType := range []string{"mysql", "tidb", "oceanbase", "starrocks", "doris", "clickhouse", "oracle", "highgo", "opengauss", "dameng"} {
			namespace, otherNamespace := plugin.EngineCatalogTermDatabase, plugin.EngineCatalogTermSchema
			if engineType == "oracle" || engineType == "highgo" || engineType == "opengauss" || engineType == "dameng" {
				namespace, otherNamespace = otherNamespace, namespace
			}
			t.Run(engineType+" "+namespace+" paths and current Grants", func(t *testing.T) {
				tenantID := uint(tenant)
				nativeEngine := models.Engine{Name: "Develop " + engineType + " source authorization fixture", EngineType: engineType, TenantID: &tenantID, Version: 1, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{}, IdentityKey: models.JSONString(`{"host":"develop-` + engineType + `-grant.invalid","database":"fixture"}`)}
				if engineType == "doris" {
					nativeEngine.ConnectionInfo = models.ConnectionInfo{"host": "develop-doris-grant.invalid", "port": 9030, "user": "owner", "database": "fixture"}
				}
				if err := db.WithContext(ctx).Table("system.engines").Create(&nativeEngine).Error; err != nil {
					t.Fatal(err)
				}
				issued, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{SourceAccessToken: token, Audience: "develop", ExecutionID: uuid.New(), Accesses: []iam.ExecutionEngineAccessScope{{EngineID: int64(nativeEngine.ID), Effects: []string{"read"}}}, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &requestID}})
				if err != nil {
					t.Fatal(err)
				}
				first := plugin.TabularItemPath(nativeEngine.ID, namespace, "fixture", "authorized")
				second := plugin.TabularItemPath(nativeEngine.ID, namespace, "fixture", "ungranted")
				service := NewService(NewRepository(db), nil).WithAuthorizationFactsReader(testMetaFacts{paths: []plugin.EngineCatalogPath{first, second}})
				request := client.DevelopQueryReadRequest{AuthorizationID: strconv.FormatInt(issued.ID, 10), ExecutionID: issued.ExecutionID.String(), EngineID: strconv.FormatUint(uint64(nativeEngine.ID), 10), EngineVersion: strconv.FormatInt(nativeEngine.Version, 10), SampleCredential: token}
				check := func(allowed bool, paths ...plugin.EngineCatalogPath) {
					t.Helper()
					var err error
					request.ReadSet, err = plugin.NewQueryReadSet(paths...)
					if err != nil {
						t.Fatal(err)
					}
					observation, err := service.CheckDevelopQueryRead(ctx, tenant, request)
					if allowed {
						if err != nil || observation == nil || !observation.ExpiresAt.After(observation.ObservedAt) {
							t.Fatalf("qualified observation=%+v err=%v", observation, err)
						}
					} else if observation != nil || !errors.Is(err, commonapi.ErrForbidden) {
						t.Fatalf("uncovered observation=%+v err=%v", observation, err)
					}
				}
				var verifyReplica func(bool)
				if engineType == "doris" {
					sourceID := request.EngineID
					replica := models.Engine{Name: "sealed Doris", EngineType: "doris", TenantID: &tenantID, Version: 1, LifecycleState: "active",
						ConnectionInfo: models.ConnectionInfo{"host": "copy.invalid", "database": "fixture", "user": "reader", doris.ReplicaSourceKey: sourceID},
						IdentityKey:    models.JSONString(`{"host":"copy.invalid","port":"9030","database":"fixture"}`)}
					cluster := models.Engine{Name: "Doris Trino", EngineType: "trino", TenantID: &tenantID, Version: 1, LifecycleState: "active",
						ConnectionInfo: models.ConnectionInfo{}, IdentityKey: models.JSONString(`{"host":"doris-trino.invalid","port":"8443"}`)}
					for _, e := range []*models.Engine{&replica, &cluster} {
						if err := db.WithContext(ctx).Table("system.engines").Create(e).Error; err != nil {
							t.Fatal(err)
						}
					}
					// There is intentionally no execution scope or grant for the replica.
					issued, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{SourceAccessToken: token, Audience: "trino", ExecutionID: uuid.New(), Accesses: []iam.ExecutionEngineAccessScope{
						{EngineID: int64(cluster.ID), Effects: []string{"read"}}, {EngineID: int64(nativeEngine.ID), Effects: []string{"read"}}},
						ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &requestID}})
					if err != nil {
						t.Fatal(err)
					}
					copy := client.TrinoDorisReplica{EngineID: strconv.Itoa(int(replica.ID)), Version: "1", Host: "copy.invalid", Port: 9030, User: "reader"}
					trino := client.DevelopQueryReadRequest{AuthorizationID: strconv.FormatInt(issued.ID, 10), ExecutionID: issued.ExecutionID.String(), EngineID: strconv.Itoa(int(cluster.ID)), EngineVersion: "1", SampleCredential: token, SourceVersions: map[string]string{sourceID: "1"},
						TrinoSources: map[string]client.TrinoCatalogSource{sourceID: {Catalog: "doris_source", EngineType: "doris", Host: "develop-doris-grant.invalid", Port: 9030, User: "owner", Database: "fixture", Replica: &copy}}}
					trino.ReadSet, err = plugin.NewQueryReadSet(first)
					if err != nil {
						t.Fatal(err)
					}
					verifyReplica = func(want bool) {
						t.Helper()
						observation, err := service.CheckDevelopQueryRead(ctx, tenant, trino)
						if want && (err != nil || observation == nil) || !want && (!errors.Is(err, commonapi.ErrForbidden) || observation != nil) {
							t.Fatalf("Doris original permission want=%t got=%v err=%v", want, observation, err)
						}
					}
					verifyReplica(false)
				}
				check(true) // A proven empty source still needs the actual engine and EA.
				check(false, first)
				binding := testReadBindings(first)[0]
				input := CreateIndependentGrantInput{Actor: actor, EngineID: int64(nativeEngine.ID), RequestID: uuid.New(), CatalogPath: first, ItemFingerprint: binding.ItemFingerprint, ExpectedBoundaryHash: binding.BoundaryHash, RecipientType: "user", RecipientID: user.PrincipalID, Action: "read", ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Native query source fixture"}
				grant, err := prepareIndependentGrant(input)
				if err != nil {
					t.Fatal(err)
				}
				if err := NewRepository(db).insertSourceGrant(ctx, grant); err != nil {
					t.Fatal(err)
				}
				check(true, first)
				if verifyReplica != nil {
					verifyReplica(true)
				}
				check(false, first, second)
				check(false, plugin.TabularItemPath(nativeEngine.ID, otherNamespace, "fixture", "authorized"))
				row := GrantRevocation{RequestID: grant.RequestID, RevokedByPrincipalID: actor.PrincipalID, RevokedByMembershipID: actor.MembershipID, Reason: "Withdraw native source fixture", RevokedRequestIDs: []uuid.UUID{grant.RequestID}}
				if err := db.WithContext(ctx).Create(&row).Error; err != nil {
					t.Fatal(err)
				}
				check(false, first)
				if verifyReplica != nil {
					verifyReplica(false)
				}
				now, err := NewRepository(db).wallClock(ctx)
				if err != nil {
					t.Fatal(err)
				}
				expiry := now.Add(time.Second)
				input.RequestID, input.ExpiryMode, input.ExpiresAt = uuid.New(), shared.SharingExpiryAtTime, &expiry
				temporary, err := prepareIndependentGrant(input)
				if err != nil {
					t.Fatal(err)
				}
				if err := NewRepository(db).insertSourceGrant(ctx, temporary); err != nil {
					t.Fatal(err)
				}
				check(true, first)
				if verifyReplica != nil {
					verifyReplica(true)
				}
				waitForSourceGrantExpiry(t, ctx, db, expiry)
				if verifyReplica != nil {
					verifyReplica(false)
				}
				check(false, first)
			})
		}
		t.Run("DuckDB runtime checks its original user's PG sources without an external target", func(t *testing.T) {
			duck, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{SourceAccessToken: token, Audience: "duckdb", ExecutionID: uuid.New(), Accesses: []iam.ExecutionEngineAccessScope{{EngineID: int64(path.EngineID), Effects: []string{"read"}}}, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &requestID}})
			if err != nil {
				t.Fatal(err)
			}
			original := request
			defer func() { request = original }()
			request.EngineID, request.EngineVersion = "", ""
			request.SourceVersions = map[string]string{original.EngineID: original.EngineVersion}
			request.ReadSet = set
			read := grant(t, "user", user.PrincipalID, nil)
			check(false) // A native execution cannot claim to be the source-only runtime.
			request.AuthorizationID, request.ExecutionID = strconv.FormatInt(duck.ID, 10), duck.ExecutionID.String()
			check(true)
			request.ReadSet, _ = plugin.NewQueryReadSet(path, other)
			check(false)
			request.ReadSet = set
			revoke(t, read)
			check(false)

			t.Run("expires before the next read", func(t *testing.T) {
				until := time.Now().UTC().Add(time.Second).Truncate(time.Microsecond)
				grant(t, "user", user.PrincipalID, &until)
				observation, err := service.CheckDevelopQueryRead(ctx, tenant, request)
				if err != nil || observation == nil || !observation.ExpiresAt.Equal(until) {
					t.Fatalf("expected source grant deadline %s, got %+v, err=%v", until, observation, err)
				}
				time.Sleep(time.Until(until))
				check(false)
			})
		})
		for _, target := range []string{"spark", "trino"} {
			t.Run(target+" authorizes all actual sources and observes revocation", func(t *testing.T) {
				// These scenarios do not share the native readers' ten sequential
				// real-clock expiry waits. Keep the same deadline per federation.
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				tenantID := uint(tenant)
				cluster := models.Engine{Name: target + " query source fixture", EngineType: target, TenantID: &tenantID, Version: 2, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{}, IdentityKey: models.JSONString(`{"host":"` + target + `-query-grant.invalid","port":7077}`)}
				mysql := models.Engine{Name: target + " MySQL source fixture", EngineType: "mysql", TenantID: &tenantID, Version: 3, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": target + "-mysql-grant.invalid", "port": 3306, "database": "fixture", "user": "reader"}, IdentityKey: models.JSONString(`{"host":"` + target + `-mysql-grant.invalid","port":"3306","database":"fixture"}`)}
				for _, engine := range []*models.Engine{&cluster, &mysql} {
					if err := db.WithContext(ctx).Table("system.engines").Create(engine).Error; err != nil {
						t.Fatal(err)
					}
				}
				accesses := []iam.ExecutionEngineAccessScope{
					{EngineID: int64(cluster.ID), Effects: []string{"read"}},
					{EngineID: int64(path.EngineID), Effects: []string{"read"}},
					{EngineID: int64(mysql.ID), Effects: []string{"read"}},
				}
				issued, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{SourceAccessToken: token, Audience: target, ExecutionID: uuid.New(), Accesses: accesses, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &requestID}})
				if err != nil {
					t.Fatal(err)
				}
				if target == "trino" {
					var serviceID int64
					if err := db.Raw("SELECT id FROM system.service_principals WHERE name='addp-develop'").Scan(&serviceID).Error; err != nil || serviceID <= 0 {
						t.Fatalf("Develop principal: %v", err)
					}
					principalType, contextType := iam.PrincipalTypeServicePrincipal, iam.ContextTypeTenant
					result, err := executions.AuthorizeEngineAccess(ctx, iam.AuthorizeExecutionEngineAccessInput{
						AuthorizationID: issued.ID, ExecutionID: issued.ExecutionID, EngineID: int64(mysql.ID), RequiredEffects: []string{"read"},
						ServicePrincipalID: serviceID, ServiceClientID: "addp-develop", TenantID: tenant,
						Audit: iam.AuditMetadata{PrincipalID: &serviceID, PrincipalType: &principalType, ContextType: &contextType, TenantID: &tenant, RequestID: &requestID},
					})
					if result != nil || !errors.Is(err, iam.ErrExecutionAuthorizationPermissionDenied) {
						t.Fatalf("raw source connection: %+v %v", result, err)
					}
				}
				second := plugin.TabularItemPath(mysql.ID, "database", "fixture", "joined_source")
				service := NewService(NewRepository(db), nil).WithAuthorizationFactsReader(testMetaFacts{paths: []plugin.EngineCatalogPath{path, second}})
				set, err := plugin.NewQueryReadSet(path, second)
				if err != nil {
					t.Fatal(err)
				}
				mysqlID := strconv.FormatUint(uint64(mysql.ID), 10)
				request := client.DevelopQueryReadRequest{AuthorizationID: strconv.FormatInt(issued.ID, 10), ExecutionID: issued.ExecutionID.String(), EngineID: strconv.FormatUint(uint64(cluster.ID), 10), EngineVersion: "2", SampleCredential: token, ReadSet: set,
					SourceVersions: map[string]string{strconv.FormatUint(uint64(path.EngineID), 10): strconv.FormatInt(version, 10), mysqlID: "3"}}
				if target == "trino" {
					request.TrinoSources = map[string]client.TrinoCatalogSource{
						strconv.FormatUint(uint64(path.EngineID), 10): {Catalog: "pg_source", EngineType: "postgresql", Host: "fulfillment.invalid", Port: 5432, Database: "fixture", User: "reader"},
						mysqlID: {Catalog: "mysql_source", EngineType: "mysql", Host: "trino-mysql-grant.invalid", Port: 3306, Database: "fixture", User: "reader"},
					}
				}
				check := func(allowed bool) {
					t.Helper()
					result, err := service.CheckDevelopQueryRead(ctx, tenant, request)
					if allowed {
						if err != nil || result == nil || !result.ExpiresAt.After(result.ObservedAt) {
							t.Fatalf("observation=%+v err=%v", result, err)
						}
					} else if err == nil || result != nil {
						t.Fatalf("uncovered source admitted: %+v %v", result, err)
					}
				}
				pgGrant := grant(t, "user", user.PrincipalID, nil)
				defer revoke(t, pgGrant)
				check(false)
				binding := testReadBindings(second)[0]
				read, err := prepareIndependentGrant(CreateIndependentGrantInput{Actor: actor, EngineID: int64(mysql.ID), RequestID: uuid.New(), CatalogPath: second, ItemFingerprint: binding.ItemFingerprint, ExpectedBoundaryHash: binding.BoundaryHash, RecipientType: "user", RecipientID: user.PrincipalID, Action: "read", ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Joined source fixture"})
				if err != nil {
					t.Fatal(err)
				}
				if err := NewRepository(db).insertSourceGrant(ctx, read); err != nil {
					t.Fatal(err)
				}
				check(true)
				if target == "trino" {
					original := request.TrinoSources
					request.TrinoSources = nil
					check(false)
					request.TrinoSources = original
					verified := original[mysqlID]
					for _, change := range []func(*client.TrinoCatalogSource){
						func(b *client.TrinoCatalogSource) { b.Database = "other_database" },
						func(b *client.TrinoCatalogSource) { b.Host = "other-instance.invalid" },
						func(b *client.TrinoCatalogSource) { b.Port++ },
						func(b *client.TrinoCatalogSource) { b.User = "other_reader" },
						func(b *client.TrinoCatalogSource) { b.EngineType = "postgresql" },
					} {
						changed := verified
						change(&changed)
						original[mysqlID] = changed
						check(false)
					}
					original[mysqlID] = verified
					check(true)
				}
				// The target is bound to the issued audience even when all table grants remain valid.
				other := "spark"
				if target == other {
					other = "trino"
				}
				mismatched, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{
					SourceAccessToken: token, Audience: other, ExecutionID: uuid.New(), Accesses: accesses,
					ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &requestID},
				})
				if err != nil {
					t.Fatal(err)
				}
				request.AuthorizationID, request.ExecutionID = strconv.FormatInt(mismatched.ID, 10), mismatched.ExecutionID.String()
				check(false)
				request.AuthorizationID, request.ExecutionID = strconv.FormatInt(issued.ID, 10), issued.ExecutionID.String()
				request.SourceVersions[mysqlID] = "2"
				check(false)
				request.SourceVersions[mysqlID] = "3"
				row := GrantRevocation{RequestID: read.RequestID, RevokedByPrincipalID: actor.PrincipalID, RevokedByMembershipID: actor.MembershipID, Reason: "Withdraw joined source", RevokedRequestIDs: []uuid.UUID{read.RequestID}}
				if err := db.WithContext(ctx).Create(&row).Error; err != nil {
					t.Fatal(err)
				}
				check(false)
			})
		}
	})
}

func exercisePostgreSQLSourceScans(t *testing.T, db *gorm.DB, tenantID, adminID int64, roles *iam.TenantRoleService,
	newUser func(*testing.T, time.Duration) (userProvenance, time.Time), credential func(*testing.T, userProvenance) string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	user, _ := newUser(t, time.Hour)
	role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{
		TenantID: tenantID, RoleKey: "custom.native_pg_query_reader", Name: "Native PG query reader",
		PermissionKeys: []string{"develop.task.execute", "develop.data_read.execute"}, ActorPrincipalID: adminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
		TenantID: tenantID, MembershipID: user.MembershipID, RoleIDs: []int64{role.ID}, ActorPrincipalID: adminID, Reason: "Native guarded source fixture",
	}); err != nil {
		t.Fatal(err)
	}
	token := credential(t, user)
	executions, err := iam.NewExecutionAuthorizationService(iam.NewRepository(db))
	if err != nil {
		t.Fatal(err)
	}
	requestID := "develop-native-pg-source-scans"
	name := "source_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	password := strings.ReplaceAll(uuid.NewString(), "-", "")
	reader := name + "_reader"
	firstTable, secondTable := name+".roads", name+".ungranted"
	exec := func(statement string) {
		t.Helper()
		if err := db.WithContext(ctx).Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, statement := range []string{"DROP SCHEMA IF EXISTS " + name + " CASCADE", "DROP ROLE IF EXISTS " + reader} {
			if err := db.Exec(statement).Error; err != nil {
				t.Error(err)
			}
		}
		var leftovers int
		if err := db.Raw("SELECT (SELECT count(*) FROM pg_namespace WHERE nspname = ?) + (SELECT count(*) FROM pg_roles WHERE rolname = ?)", name, reader).Scan(&leftovers).Error; err != nil || leftovers != 0 {
			t.Errorf("isolated source cleanup: leftovers=%d, error=%v", leftovers, err)
		}
	})
	exec("CREATE SCHEMA " + name)
	exec("CREATE TABLE " + firstTable + " (id bigint NOT NULL)")
	exec("CREATE TABLE " + secondTable + " (id bigint NOT NULL)")
	exec("INSERT INTO " + firstTable + " VALUES (42)")
	exec("INSERT INTO " + secondTable + " VALUES (42)")
	exec("CREATE ROLE " + reader + " LOGIN PASSWORD '" + password + "'")
	exec("GRANT USAGE ON SCHEMA " + name + " TO " + reader)
	exec("GRANT SELECT ON " + firstTable + ", " + secondTable + " TO " + reader)

	dsn, err := url.Parse(os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN"))
	if err != nil || dsn.Hostname() == "" || dsn.Port() == "" {
		t.Fatal("the PostgreSQL gate must identify the fixture source")
	}
	connection := plugin.ConnectionInfo{"host": dsn.Hostname(), "port": dsn.Port(), "database": strings.TrimPrefix(dsn.Path, "/"),
		"sslmode": dsn.Query().Get("sslmode"), "user": reader, "password": password}
	tenant := uint(tenantID)
	engine := models.Engine{Name: "Native PostgreSQL guarded source fixture", EngineType: "postgresql", TenantID: &tenant,
		Version: 1, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": "readonly-source.invalid"},
		IdentityKey: models.JSONString(fmt.Sprintf(`{"host":"%s.invalid"}`, name))}
	if err := db.WithContext(ctx).Table("system.engines").Create(&engine).Error; err != nil {
		t.Fatal(err)
	}
	first := plugin.TabularItemPath(engine.ID, "schema", name, "roads")
	second := plugin.TabularItemPath(engine.ID, "schema", name, "ungranted")
	repo := NewRepository(db)
	svc := NewService(repo, func(*models.Engine) bool { return true }).
		WithAuthorizationFactsReader(testMetaFacts{paths: []plugin.EngineCatalogPath{first, second}}).
		WithIndependentTargetVerifier(independentVerifierFunc(func(_ context.Context, ownTenant int64, target plugin.EngineCatalogPath) (int64, error) {
			if ownTenant != tenantID || target.EngineID != engine.ID || target.StringPath() != first.StringPath() {
				t.Fatal("source Grant left the isolated first table")
			}
			return engine.Version, nil
		}))
	operator, _ := newUser(t, time.Hour)
	operatorRole, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenantID, RoleKey: "custom.native_pg_grant_operator",
		Name: "Native PG test Grant administrator", PermissionKeys: []string{"system.engine_access_delegation.create", "system.engine_access_grant.create", "system.engine_access_grant.revoke"}, ActorPrincipalID: adminID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: tenantID, MembershipID: operator.MembershipID,
		RoleIDs: []int64{operatorRole.ID}, ActorPrincipalID: adminID, Reason: "Isolated PostgreSQL source Grant fixture"}); err != nil {
		t.Fatal(err)
	}
	principal, err := repo.identity().GetPrincipal(ctx, operator.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	actor := Actor{TenantID: tenantID, PrincipalID: operator.PrincipalID, MembershipID: operator.MembershipID,
		AuthorizationVersion: principal.AuthorizationVersion, TokenExpiresAt: time.Now().Add(time.Minute)}
	binding := testReadBindings(first)[0]
	grant, err := svc.CreateIndependentGrant(ctx, CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID),
		RequestID: uuid.New(), CatalogPath: first, ItemFingerprint: binding.ItemFingerprint, ExpectedBoundaryHash: binding.BoundaryHash,
		RecipientType: "user", RecipientID: user.PrincipalID, Action: shared.SourceAccessRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Native guarded source fixture"})
	if err != nil {
		t.Fatal(err)
	}
	// Neither fixture table has indexes. A cursor reading their tuples records a
	// sequential scan; native directory queries and relation locks do not.
	scans := func() int64 {
		t.Helper()
		var count int64
		if err := db.WithContext(ctx).Raw("SELECT COALESCE(sum(seq_scan),0) FROM pg_stat_user_tables WHERE schemaname=?", name).Scan(&count).Error; err != nil {
			t.Fatal(err)
		}
		return count
	}
	provider := &postgresql.PostgreSQLPlugin{}
	execute := func(label, query string, allowed bool) {
		t.Helper()
		before := scans()
		id := uuid.New()
		issued, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{SourceAccessToken: token, Audience: "develop", ExecutionID: id,
			Accesses: []iam.ExecutionEngineAccessScope{{EngineID: int64(engine.ID), Effects: []string{"read"}}}, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &requestID}})
		if err != nil {
			t.Fatal(err)
		}
		prepared, err := provider.PrepareQuery(ctx, connection, plugin.QueryRequest{EngineID: engine.ID, Language: "sql", Query: query, Options: plugin.QueryOptions{ReadOnly: true}})
		if err != nil {
			t.Fatal(err)
		}
		checked := false
		session, err := provider.OpenGuardedQueryReadSession(ctx, prepared, func(ctx context.Context, set *plugin.QueryReadSet) error {
			checked = true
			_, err := svc.CheckDevelopQueryRead(ctx, tenantID, client.DevelopQueryReadRequest{
				AuthorizationID: strconv.FormatInt(issued.ID, 10), ExecutionID: id.String(),
				EngineID: strconv.Itoa(int(engine.ID)), EngineVersion: strconv.FormatInt(engine.Version, 10), ReadSet: set, SampleCredential: token,
			})
			return err
		})
		want := int64(0)
		if allowed {
			want = 1
			if err != nil || session == nil || !checked {
				t.Fatalf("%s: allowed source session=%v, err=%v", label, session, err)
			}
			batch, err := session.ReadBatch(ctx, 1)
			closeErr := session.Close(ctx)
			if err != nil || closeErr != nil || batch == nil || len(batch.Rows) != 1 || fmt.Sprint(batch.Rows[0]["id"]) != "42" {
				t.Fatalf("%s: expected source row and closed session, read error=%v, close error=%v", label, err, closeErr)
			}
		} else if !checked || session != nil || !errors.Is(err, commonapi.ErrForbidden) {
			if session != nil {
				_ = session.Close(ctx)
			}
			t.Fatalf("%s: denied source session=%v, err=%v", label, session, err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for observed := scans() - before; ; observed = scans() - before {
			if observed == want {
				t.Logf("%s execution=%s PostgreSQL business table scans=%d", label, id, observed)
				break
			}
			if observed > want || time.Now().After(deadline) {
				t.Fatalf("%s execution=%s PostgreSQL business table scans=%d, want %d", label, id, observed, want)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	single := "SELECT id FROM " + firstTable
	execute("authorized", single, true)
	execute("ungranted join", "SELECT a.id FROM "+firstTable+" a JOIN "+secondTable+" b ON a.id=b.id", false)
	if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grant.RequestID, Reason: "Withdraw before rerun"}); err != nil {
		t.Fatal(err)
	}
	execute("revoked", single, false)
}
