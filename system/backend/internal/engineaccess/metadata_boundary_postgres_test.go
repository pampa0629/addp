package engineaccess

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/addp/common/execution"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	_ "github.com/addp/common/engine/plugins/kafka"
	_ "github.com/addp/common/engine/plugins/redis"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// Included in the existing file-composition PostgreSQL gate: real Grant
// commands and current User credentials, with only Meta identity as a fixture.
func exerciseMetadataOnlyGrants(t *testing.T, db *gorm.DB, tenantID, adminID int64, roles *iam.TenantRoleService, newUser func(*testing.T, time.Duration) (userProvenance, time.Time)) {
	t.Run("metadata identity never grants content", func(t *testing.T) {
		ctx := t.Context()
		issuerRole, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenantID, RoleKey: "custom.generic_metadata_issuer", Name: "Metadata issuer", PermissionKeys: []string{"system.engine_access_delegation.create", "system.engine_access_grant.create", "system.engine_access_grant.read", "system.engine_access_grant.revoke"}, ActorPrincipalID: adminID})
		if err != nil {
			t.Fatal(err)
		}
		readerRole, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenantID, RoleKey: "custom.generic_metadata_reader", Name: "Metadata viewer", PermissionKeys: []string{MetaCatalogReadPermission, MetaLineageReadPermission, ManagerPreviewReadPermission, ManagerSearchPermission, DevelopNavigationReadPermission}, ActorPrincipalID: adminID})
		if err != nil {
			t.Fatal(err)
		}
		qualify := func(roleID int64) userProvenance {
			user, _ := newUser(t, time.Hour)
			if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: tenantID, MembershipID: user.MembershipID, RoleIDs: []int64{roleID}, ActorPrincipalID: adminID, Reason: "Explicit metadata fixture"}); err != nil {
				t.Fatal(err)
			}
			principal, err := iam.NewRepository(db).GetPrincipal(ctx, user.PrincipalID)
			if err != nil {
				t.Fatal(err)
			}
			user.AuthorizationVersion = principal.AuthorizationVersion
			return user
		}
		operator := qualify(issuerRole.ID)
		actor := Actor{TenantID: tenantID, PrincipalID: operator.PrincipalID, MembershipID: operator.MembershipID, AuthorizationVersion: operator.AuthorizationVersion, TokenExpiresAt: time.Now().Add(time.Hour)}
		checkNavigation := func(t *testing.T, svc *Service, credential string, root plugin.EngineCatalogPath, visible bool) {
			t.Helper()
			q := shared.SourceNavigationCheckRequest{Targets: []plugin.EngineCatalogPath{root}}
			got, err := svc.CheckManagerNavigation(ctx, credential, q)
			if err != nil || !got.MatchesNavigation(q) || got.Targets[0].Visible != visible {
				t.Fatalf("Manager navigation want %t, got %+v: %v", visible, got, err)
			}
		}
		for _, kind := range []string{"redis", "kafka"} {
			t.Run(kind+" exact and recursive root grants", func(t *testing.T) {
				tenant := uint(tenantID)
				engine := models.Engine{Name: kind + " source", ConnectionStatus: "online", EngineType: kind, TenantID: &tenant, Version: 1, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": kind + ".invalid"}, IdentityKey: models.JSONString(`{"host":"` + kind + `.invalid"}`)}
				if err := db.Table("system.engines").Create(&engine).Error; err != nil {
					t.Fatal(err)
				}
				target := plugin.KeyspacePath(engine.ID)
				if kind == "kafka" {
					target = plugin.TopicItemPath(engine.ID, "orders.v1")
				}
				root, ok := authorizationfacts.NavigationRoot(kind, engine.ID)
				if !ok {
					t.Fatal("missing direct item root")
				}
				facts := directReadFacts(t, target)
				svc := NewService(NewRepository(db), func(*models.Engine) bool { return true }).WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, want uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
					if want != tenant || fp != facts.ItemFingerprint {
						t.Fatal("unexpected item")
					}
					return facts, nil
				}))
				svc.WithNodeIdentityReader(nodeIdentityReaderFunc(func(_ context.Context, want uint, q authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, error) {
					if want != tenant || q.Target.EngineID != engine.ID || len(q.Target.Segments) != 1 {
						t.Fatal("wrong direct item root")
					}
					return &authorizationfacts.NodeIdentity{TenantID: tenant, Target: q.Target, Exists: true}, nil
				}))
				svc.WithIndependentTargetVerifier(independentVerifierFunc(func(_ context.Context, want int64, p plugin.EngineCatalogPath) (int64, error) {
					if want != tenantID || p.EngineID != engine.ID || !reflect.DeepEqual(target, p) {
						t.Fatal("unexpected direct item verifier path")
					}
					return engine.Version, nil
				}))
				page, err := svc.ListAuthorizationNodes(ctx, actor, int64(engine.ID), authorizationfacts.NodeIdentityPageQuery{Target: root, Page: 1, PageSize: 20})
				if err != nil || !page.Parent.Exists || page.Total != 0 {
					t.Fatalf("direct item root: %+v %v", page, err)
				}
				roleID := readerRole.ID
				if kind == "kafka" {
					kafkaRole, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{
						TenantID: tenantID, RoleKey: "custom.kafka_reader", Name: "Kafka consumer",
						PermissionKeys:   []string{MetaCatalogReadPermission, ManagerPreviewReadPermission, "transfer.task.execute"},
						ActorPrincipalID: adminID,
					})
					if err != nil {
						t.Fatal(err)
					}
					roleID = kafkaRole.ID
				}
				reader := qualify(roleID)
				token := metadataFixtureUserToken(t, db, reader)
				var workerCheck func(bool)
				if kind == "kafka" {
					workerCheck = kafkaWorkerChecks(t, db, svc, reader, target, tenantID, engine.Version)
				}
				check := func(visible, allowed bool) {
					t.Helper()
					targets := []plugin.EngineCatalogPath{target}
					if workerCheck != nil {
						result, err := svc.CheckTransferTopicRead(authenticatedManagerReadRequest(ctx, svc, token), token, SourceReadCheckRequest{Targets: targets})
						if allowed && (err != nil || result == nil) || !allowed && (result != nil || !errors.Is(err, commonapi.ErrForbidden)) {
							t.Fatalf("topic preflight %v: %+v %v", allowed, result, err)
						}
						workerCheck(allowed)
					}
					obs, err := svc.CheckMetaMetadataRead(ctx, token, shared.SourceMetadataCheckRequest{Targets: targets})
					if err != nil || len(obs.Targets) != 1 || obs.Targets[0].Visible != visible {
						t.Fatalf("metadata %v: %+v %v", visible, obs, err)
					}
					result, err := svc.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, svc, token), token, SourceReadCheckRequest{Targets: targets})
					if allowed && (err != nil || result == nil) || !allowed && (result != nil || !errors.Is(err, commonapi.ErrForbidden)) {
						t.Fatalf("read %v: %+v %v", allowed, result, err)
					}
				}
				check(false, false)
				for _, mode := range []string{"metadata_read", "read", "root"} {
					cmd := CreateIndependentGrantInput{Actor: actor, RequestID: uuid.New(), EngineID: int64(engine.ID), RecipientType: "user", RecipientID: reader.PrincipalID, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "direct item grant", Action: mode, CatalogPath: target}
					if mode == "root" {
						recursive := false
						cmd.CatalogPath, cmd.Action, cmd.NodeRecursive = root, "read", &recursive
						if _, err := svc.CreateIndependentGrant(ctx, cmd); err == nil {
							t.Fatal("nonrecursive engine grant accepted")
						}
						recursive = true
						cmd.RequestID = uuid.New()
					} else {
						cmd.ItemFingerprint, cmd.ExpectedBoundaryHash = facts.ItemFingerprint, *facts.BoundaryHash
						if mode == "read" {
							cmd.ExpectedBoundaryHash = facts.SingleRead().BoundaryHash
						}
					}
					grant, err := svc.CreateIndependentGrant(ctx, cmd)
					if err != nil {
						t.Fatalf("issue %s: %v", mode, err)
					}
					check(true, mode != "metadata_read")
					if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: cmd.EngineID, RequestID: grant.RequestID, Reason: "withdraw direct item"}); err != nil {
						t.Fatal(err)
					}
					check(false, false)
					if kind == "kafka" && mode != "metadata_read" {
						expiry := time.Now().UTC().Truncate(time.Microsecond).Add(3 * time.Second)
						cmd.RequestID, cmd.ExpiryMode, cmd.ExpiresAt = uuid.New(), shared.SharingExpiryAtTime, &expiry
						if _, err := svc.CreateIndependentGrant(ctx, cmd); err != nil {
							t.Fatal(err)
						}
						check(true, true)
						waitForSourceGrantExpiry(t, ctx, db, expiry)
						check(false, false)
					}
				}
			})

		}
		t.Run("HDFS exact file and directory grants preserve metadata", func(t *testing.T) {
			tenant := uint(tenantID)
			engine := models.Engine{Name: "HDFS single files", ConnectionStatus: "online", EngineType: "hdfs", TenantID: &tenant, Version: 1, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": "hdfs.invalid"}, IdentityKey: models.JSONString(`{"host":"hdfs.invalid"}`)}
			if err := db.Table("system.engines").Create(&engine).Error; err != nil {
				t.Fatal(err)
			}
			items := map[string]*authorizationfacts.AuthorizationFacts{}
			add := func(name, format string) plugin.EngineCatalogPath {
				target := plugin.FileItemPath(engine.ID, name)
				facts := hdfsSingleFileFacts(t, target, format)
				items[facts.ItemFingerprint] = facts
				return target
			}
			first := add("samples/orders.csv", "csv")
			outside := add("other/orders.csv", "csv")
			nested := add("samples/child/orders.parquet", "parquet")
			repo := NewRepository(db)
			svc := NewService(repo, func(*models.Engine) bool { return true }).WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, want uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
				if want != tenant || items[fp] == nil {
					t.Fatal("unexpected HDFS item")
				}
				return items[fp], nil
			}))
			svc.WithNodeIdentityReader(nodeIdentityReaderFunc(func(_ context.Context, want uint, q authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, error) {
				if want != tenant || q.Target.EngineID != engine.ID {
					t.Fatal("wrong HDFS engine")
				}
				return &authorizationfacts.NodeIdentity{TenantID: tenant, Target: q.Target, Exists: true}, nil
			}))
			svc.WithIndependentTargetVerifier(independentVerifierFunc(func(_ context.Context, want int64, p plugin.EngineCatalogPath) (int64, error) {
				if want != tenantID || p.EngineID != engine.ID || p.StringPath() != first.StringPath() {
					t.Fatal("wrong HDFS file")
				}
				return engine.Version, nil
			}))
			workflowRole, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenantID, RoleKey: "custom.hdfs_workflow", Name: "HDFS consumer", PermissionKeys: []string{MetaCatalogReadPermission, ManagerPreviewReadPermission, "develop.task.execute", "develop.data_read.execute"}, ActorPrincipalID: adminID})
			if err != nil {
				t.Fatal(err)
			}
			reader := qualify(workflowRole.ID)
			token := metadataFixtureUserToken(t, db, reader)
			executions, err := iam.NewExecutionAuthorizationService(iam.NewRepository(db))
			if err != nil {
				t.Fatal(err)
			}
			rid := "hdfs-grant-workflow"
			issued, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{SourceAccessToken: token, Audience: "develop", ExecutionID: uuid.New(), Accesses: []iam.ExecutionEngineAccessScope{{EngineID: int64(engine.ID), Effects: []string{"read"}}}, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &rid}})
			if err != nil {
				t.Fatal(err)
			}
			lease, owner := uuid.NewString(), "hdfs-test"
			run := execution.TaskExecution{ExecutionID: issued.ExecutionID.String(), TenantID: int(tenant), Module: "develop", TaskType: "workflow", Source: "develop", TriggerType: "manual", Status: "running", Attempt: 1, LeaseToken: &lease, LeaseOwner: &owner, LeaseExpiresAt: &issued.ExpiresAt, ActorPrincipalID: &reader.PrincipalID, ActorTenantMembershipID: &reader.MembershipID, IssuedAuthorizationVersion: &reader.AuthorizationVersion, ExecutionAuthorizationID: &issued.ID, AuthorizationExpiresAt: &issued.ExpiresAt, ExecutionConfig: commonmodels.JSONMap{}}
			if err := db.Create(&run).Error; err != nil {
				t.Fatal(err)
			}
			request := client.DevelopQueryReadRequest{AuthorizationID: strconv.FormatInt(issued.ID, 10), ExecutionID: run.ExecutionID, EngineID: strconv.Itoa(int(engine.ID)), EngineVersion: strconv.FormatInt(engine.Version, 10), Attempt: 1, LeaseToken: lease}
			check := func(p plugin.EngineCatalogPath, visible, allowed bool) {
				t.Helper()
				targets := []plugin.EngineCatalogPath{p}
				obs, err := svc.CheckManagerObjectPreview(ctx, token, shared.SourceMetadataCheckRequest{Targets: targets})
				if err != nil || len(obs.Targets) != 1 || obs.Targets[0].Visible != visible || obs.Targets[0].ContentReadable != allowed {
					t.Fatalf("%s visibility=%+v want %t/%t: %v", p.StringPath(), obs, visible, allowed, err)
				}
				result, err := svc.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, svc, token), token, SourceReadCheckRequest{Targets: targets})
				if allowed && (err != nil || result == nil) || !allowed && (result != nil || !errors.Is(err, commonapi.ErrForbidden)) {
					t.Fatalf("%s allowed=%v: %v", p.StringPath(), allowed, err)
				}
				request.ReadSet, err = plugin.NewQueryReadSet(p)
				if err != nil {
					t.Fatal(err)
				}
				observation, err := svc.CheckDevelopQueryRead(ctx, tenantID, request)
				if allowed && (err != nil || observation == nil) || !allowed && (observation != nil || !errors.Is(err, commonapi.ErrForbidden)) {
					t.Fatalf("workflow %s allowed=%t: %v", p.StringPath(), allowed, err)
				}

			}
			input := CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID), RecipientType: "user", RecipientID: reader.PrincipalID, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Isolated HDFS Grant"}
			issue := func(p plugin.EngineCatalogPath, action string, recursive *bool) uuid.UUID {
				t.Helper()
				cmd := input
				cmd.RequestID, cmd.Action, cmd.CatalogPath, cmd.NodeRecursive = uuid.New(), action, p, recursive
				if recursive == nil {
					cmd.ItemFingerprint = commonmodels.GenerateItemFingerprint(engine.ID, p.StringPath())
					facts := items[cmd.ItemFingerprint]
					cmd.ExpectedBoundaryHash = *facts.BoundaryHash
					if action == "read" {
						cmd.ExpectedBoundaryHash = facts.SingleFileRead.BoundaryHash
					}
				}
				grant, err := svc.CreateIndependentGrant(ctx, cmd)
				if err != nil {
					t.Fatal(err)
				}
				return grant.RequestID
			}
			revoke := func(id uuid.UUID) {
				t.Helper()
				if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: id, Reason: "Withdraw HDFS Grant"}); err != nil {
					t.Fatal(err)
				}
			}
			engineRoot := plugin.EngineCatalogRootPath(plugin.FileCatalogModel(), engine.ID)
			metadata := issue(first, "metadata_read", nil)
			check(first, true, false)
			checkNavigation(t, svc, token, engineRoot, true)
			exact := issue(first, "read", nil)
			check(first, true, true)
			stale := request
			stale.Attempt++
			if got, err := svc.CheckDevelopQueryRead(ctx, tenantID, stale); got != nil || err == nil {
				t.Fatal("stale attempt accepted")
			}

			revoke(metadata)
			check(first, true, true)
			checkNavigation(t, svc, token, engineRoot, true)
			revoke(exact)
			check(first, false, false)
			checkNavigation(t, svc, token, engineRoot, false)
			directory := plugin.FileDirectoryPath(engine.ID, "samples")
			recursive := false
			direct := issue(directory, "read", &recursive)
			future := add("samples/new.json", "json")
			check(first, true, true)
			check(future, true, true)
			check(outside, false, false)
			check(nested, false, false)
			request.ReadSet, err = plugin.NewQueryReadSet(first, outside)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := svc.CheckDevelopQueryRead(ctx, tenantID, request); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatalf("mixed HDFS sources: %v", err)
			}

			revoke(direct)
			check(future, false, false)
			recursive = true
			tree := issue(directory, "read", &recursive)
			check(nested, true, true)
			check(outside, false, false)
			revoke(tree)
			check(nested, false, false)
			now, err := repo.wallClock(ctx)
			if err != nil {
				t.Fatal(err)
			}
			expires := now.Add(2 * time.Second)
			input.ExpiryMode, input.ExpiresAt = shared.SharingExpiryAtTime, &expires
			root := issue(plugin.EngineCatalogRootPath(plugin.FileCatalogModel(), engine.ID), "read", &recursive)
			check(outside, true, true)
			later := add("订单 100%.csv", "csv")
			check(later, true, true)
			deadline := time.Now().Add(4 * time.Second)
			for now.Before(expires) {
				time.Sleep(20 * time.Millisecond)
				now, err = repo.wallClock(ctx)
				if err != nil || time.Now().After(deadline) {
					t.Fatal("HDFS expiry clock", err)
				}
			}
			check(outside, false, false)
			check(later, false, false)
			if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: root, Reason: "Verify natural expiry"}); !errors.Is(err, ErrGrantRevocationExpired) {
				t.Fatal(err)
			}
		})
		for _, task := range []string{"query", "workflow"} {
			t.Run("Elasticsearch exact index and recursive service grants "+task, func(t *testing.T) {
				tenant := uint(tenantID)
				engine := models.Engine{Name: "Elasticsearch indices " + task, ConnectionStatus: "online", EngineType: "elasticsearch", TenantID: &tenant, Version: 1, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": "elasticsearch-" + task + ".invalid"}, IdentityKey: models.JSONString(`{"host":"elasticsearch-` + task + `.invalid"}`)}
				if err := db.Table("system.engines").Create(&engine).Error; err != nil {
					t.Fatal(err)
				}
				items := map[string]*authorizationfacts.AuthorizationFacts{}
				add := func(name string) plugin.EngineCatalogPath {
					target := plugin.IndexItemPath(engine.ID, name)
					facts := indexReadFacts(t, target)
					items[facts.ItemFingerprint] = facts
					return target
				}
				first := add("orders.v1")
				outside := add("orders.v2")

				repo := NewRepository(db)
				svc := NewService(repo, func(*models.Engine) bool { return true }).WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, want uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
					if want != tenant || items[fp] == nil {
						t.Fatal("unexpected Elasticsearch item")
					}
					return items[fp], nil
				}))
				svc.WithNodeIdentityReader(nodeIdentityReaderFunc(func(_ context.Context, want uint, q authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, error) {
					if want != tenant || q.Target.EngineID != engine.ID {
						t.Fatal("wrong Elasticsearch engine")
					}
					return &authorizationfacts.NodeIdentity{TenantID: tenant, Target: q.Target, Exists: true}, nil
				}))
				svc.WithIndependentTargetVerifier(independentVerifierFunc(func(_ context.Context, want int64, p plugin.EngineCatalogPath) (int64, error) {
					if want != tenantID || p.EngineID != engine.ID || p.StringPath() != first.StringPath() {
						t.Fatal("wrong Elasticsearch index")
					}
					return engine.Version, nil
				}))
				workflowRole, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenantID, RoleKey: "custom.elasticsearch_" + task, Name: "Elasticsearch consumer " + task, PermissionKeys: []string{MetaCatalogReadPermission, ManagerPreviewReadPermission, "develop.task.execute", "develop.data_read.execute"}, ActorPrincipalID: adminID})
				if err != nil {
					t.Fatal(err)
				}
				reader := qualify(workflowRole.ID)
				token := metadataFixtureUserToken(t, db, reader)
				executions, err := iam.NewExecutionAuthorizationService(iam.NewRepository(db))
				if err != nil {
					t.Fatal(err)
				}
				rid := "elasticsearch-grant-" + task
				issued, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{SourceAccessToken: token, Audience: "develop", ExecutionID: uuid.New(), Accesses: []iam.ExecutionEngineAccessScope{{EngineID: int64(engine.ID), Effects: []string{"read"}}}, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &rid}})
				if err != nil {
					t.Fatal(err)
				}
				sample, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{SourceAccessToken: token, Audience: "develop", ExecutionID: uuid.New(), Accesses: []iam.ExecutionEngineAccessScope{{EngineID: int64(engine.ID), Effects: []string{"read"}}}, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &rid}})
				if err != nil {
					t.Fatal(err)
				}
				lease, owner := uuid.NewString(), "elasticsearch-test"
				run := execution.TaskExecution{ExecutionID: issued.ExecutionID.String(), TenantID: int(tenant), Module: "develop", TaskType: task, Source: "develop", TriggerType: "manual", Status: "running", Attempt: 1, LeaseToken: &lease, LeaseOwner: &owner, LeaseExpiresAt: &issued.ExpiresAt, ActorPrincipalID: &reader.PrincipalID, ActorTenantMembershipID: &reader.MembershipID, IssuedAuthorizationVersion: &reader.AuthorizationVersion, ExecutionAuthorizationID: &issued.ID, AuthorizationExpiresAt: &issued.ExpiresAt, ExecutionConfig: commonmodels.JSONMap{}}
				if err := db.Create(&run).Error; err != nil {
					t.Fatal(err)
				}
				request := client.DevelopQueryReadRequest{AuthorizationID: strconv.FormatInt(issued.ID, 10), ExecutionID: run.ExecutionID, EngineID: strconv.Itoa(int(engine.ID)), EngineVersion: strconv.FormatInt(engine.Version, 10), Attempt: 1, LeaseToken: lease}
				check := func(p plugin.EngineCatalogPath, visible, allowed bool) {
					t.Helper()
					targets := []plugin.EngineCatalogPath{p}
					obs, err := svc.CheckManagerObjectPreview(ctx, token, shared.SourceMetadataCheckRequest{Targets: targets})
					if err != nil || len(obs.Targets) != 1 || obs.Targets[0].Visible != visible || obs.Targets[0].ContentReadable != allowed {
						t.Fatalf("%s visibility=%+v want %t/%t: %v", p.StringPath(), obs, visible, allowed, err)
					}
					result, err := svc.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, svc, token), token, SourceReadCheckRequest{Targets: targets})
					if allowed && (err != nil || result == nil) || !allowed && (result != nil || !errors.Is(err, commonapi.ErrForbidden)) {
						t.Fatalf("%s allowed=%v: %v", p.StringPath(), allowed, err)
					}
					request.ReadSet, err = plugin.NewQueryReadSet(p)
					if err != nil {
						t.Fatal(err)
					}
					observation, err := svc.CheckDevelopQueryRead(ctx, tenantID, request)
					if allowed && (err != nil || observation == nil) || !allowed && (observation != nil || !errors.Is(err, commonapi.ErrForbidden)) {
						t.Fatalf("%s %s allowed=%t: %v", task, p.StringPath(), allowed, err)
					}
					trial := request
					trial.Attempt, trial.LeaseToken, trial.SampleCredential = 0, "", token
					trial.AuthorizationID, trial.ExecutionID = strconv.FormatInt(sample.ID, 10), sample.ExecutionID.String()
					observation, err = svc.CheckDevelopQueryRead(ctx, tenantID, trial)
					if allowed && (err != nil || observation == nil) || !allowed && (observation != nil || !errors.Is(err, commonapi.ErrForbidden)) {
						t.Fatalf("sample %s allowed=%t: %v", p.StringPath(), allowed, err)
					}
				}
				input := CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID), RecipientType: "user", RecipientID: reader.PrincipalID, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Isolated Elasticsearch Grant"}
				issue := func(p plugin.EngineCatalogPath, action string, recursive *bool) uuid.UUID {
					t.Helper()
					cmd := input
					cmd.RequestID, cmd.Action, cmd.CatalogPath, cmd.NodeRecursive = uuid.New(), action, p, recursive
					if recursive == nil {
						cmd.ItemFingerprint = commonmodels.GenerateItemFingerprint(engine.ID, p.StringPath())
						facts := items[cmd.ItemFingerprint]
						cmd.ExpectedBoundaryHash = *facts.BoundaryHash
						if action == "read" {
							cmd.ExpectedBoundaryHash = facts.IndexRead.BoundaryHash
						}
					}
					grant, err := svc.CreateIndependentGrant(ctx, cmd)
					if err != nil {
						t.Fatal(err)
					}
					return grant.RequestID
				}
				revoke := func(id uuid.UUID) {
					t.Helper()
					if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: id, Reason: "Withdraw Elasticsearch Grant"}); err != nil {
						t.Fatal(err)
					}
				}
				metadata := issue(first, "metadata_read", nil)
				check(first, true, false)
				exact := issue(first, "read", nil)
				check(first, true, true)
				stale := request
				stale.Attempt++
				if got, err := svc.CheckDevelopQueryRead(ctx, tenantID, stale); got != nil || err == nil {
					t.Fatal("stale attempt accepted")
				}

				impostor := request
				impostor.Attempt, impostor.LeaseToken, impostor.SampleCredential = 0, "", token
				if got, err := svc.CheckDevelopQueryRead(ctx, tenantID, impostor); got != nil || err == nil {
					t.Fatal("sample must not replace an execution lease")
				}
				check(outside, false, false)
				if task == "workflow" {
					request.ReadSet, err = plugin.NewQueryReadSet(first, outside)
					if err != nil {
						t.Fatal(err)
					}
					if got, err := svc.CheckDevelopQueryRead(ctx, tenantID, request); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
						t.Fatalf("mixed Elasticsearch sources: %v", err)
					}

				}
				revoke(exact)
				check(first, true, false)
				revoke(metadata)
				check(first, false, false)
				rootPath := first
				rootPath.Segments = rootPath.Segments[:1]
				recursive := true
				all := issue(rootPath, "read", &recursive)
				later := add("new.index")
				check(later, true, true)
				check(outside, true, true)
				revoke(all)
				check(later, false, false)
				now, err := repo.wallClock(ctx)
				if err != nil {
					t.Fatal(err)
				}
				expires := now.Add(2 * time.Second)
				input.ExpiryMode, input.ExpiresAt = shared.SharingExpiryAtTime, &expires
				root := issue(rootPath, "read", &recursive)
				check(outside, true, true)
				later = add("later.v2")
				check(later, true, true)
				deadline := time.Now().Add(4 * time.Second)
				for now.Before(expires) {
					time.Sleep(20 * time.Millisecond)
					now, err = repo.wallClock(ctx)
					if err != nil || time.Now().After(deadline) {
						t.Fatal("Elasticsearch expiry clock", err)
					}
				}
				check(outside, false, false)
				check(later, false, false)
				if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: root, Reason: "Verify natural expiry"}); !errors.Is(err, ErrGrantRevocationExpired) {
					t.Fatal(err)
				}
			})
		}
		t.Run("SDX PostgreSQL table uses existing exact and node Grants", func(t *testing.T) {
			tenant := uint(tenantID)
			engine := models.Engine{Name: "Isolated SDX authorization", EngineType: "postgresql", TenantID: &tenant,
				Version: 1, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": "sdx-grant.invalid"},
				IdentityKey: models.JSONString(`{"host":"sdx-grant.invalid"}`)}
			if err := db.Table("system.engines").Create(&engine).Error; err != nil {
				t.Fatal(err)
			}
			root := plugin.EngineCatalogRootPath(plugin.TabularCatalogModel("schema"), engine.ID)
			namespace := plugin.TabularNamespacePath(engine.ID, "schema", "sdx")
			dataset := plugin.TabularItemPath(engine.ID, "schema", "sdx", "roads")
			outside := plugin.TabularItemPath(engine.ID, "schema", "public", "roads")
			future := plugin.TabularItemPath(engine.ID, "schema", "sdx", "future")
			futureNamespace := plugin.TabularItemPath(engine.ID, "schema", "future_schema", "roads")
			facts := &testMetaFacts{paths: []plugin.EngineCatalogPath{dataset, outside}}
			repo := NewRepository(db)
			svc := NewService(repo, func(*models.Engine) bool { return true }).WithAuthorizationFactsReader(facts)
			svc.WithNodeIdentityReader(nodeIdentityReaderFunc(func(_ context.Context, actualTenant uint, q authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, error) {
				if actualTenant != tenant || q.Target.EngineID != engine.ID {
					t.Fatal("node identity left the fixture tenant or engine")
				}
				return &authorizationfacts.NodeIdentity{TenantID: tenant, Target: q.Target, Exists: true}, nil
			}))
			svc.WithIndependentTargetVerifier(independentVerifierFunc(func(_ context.Context, wantTenant int64, target plugin.EngineCatalogPath) (int64, error) {
				if wantTenant != tenantID || target.StringPath() != dataset.StringPath() || target.EngineID != engine.ID {
					t.Fatal("exact dataset verification left the proven target")
				}
				return engine.Version, nil
			}))
			reader := qualify(readerRole.ID)
			token := metadataFixtureUserToken(t, db, reader)
			check := func(target plugin.EngineCatalogPath, allow bool) {
				t.Helper()
				result, err := svc.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, svc, token), token, SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{target}})
				if (allow && (err != nil || result == nil)) || (!allow && (result != nil || !errors.Is(err, commonapi.ErrForbidden))) {
					t.Fatalf("%s: allow=%v, result=%+v, err=%v", target.StringPath(), allow, result, err)
				}
			}
			revoke := func(id uuid.UUID) {
				t.Helper()
				if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: id, Reason: "Withdraw SDX test Grant"}); err != nil {
					t.Fatal(err)
				}
			}
			check(dataset, false)
			binding := testReadBindings(dataset)[0]
			grantInput := CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: uuid.New(),
				CatalogPath: dataset, ItemFingerprint: binding.ItemFingerprint, ExpectedBoundaryHash: binding.BoundaryHash,
				RecipientType: "user", RecipientID: reader.PrincipalID, Action: shared.SourceAccessRead,
				ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "SDX authorization fixture"}
			grant, err := svc.CreateIndependentGrant(ctx, grantInput)
			if err != nil {
				t.Fatal(err)
			}
			check(dataset, true)
			check(outside, false)
			revoke(grant.RequestID)
			check(dataset, false)

			recursive := false
			grantInput.RequestID, grantInput.CatalogPath = uuid.New(), namespace
			grantInput.ItemFingerprint, grantInput.ExpectedBoundaryHash, grantInput.NodeRecursive = "", "", &recursive
			grant, err = svc.CreateIndependentGrant(ctx, grantInput)
			if err != nil {
				t.Fatal(err)
			}
			facts.paths = append(facts.paths, future)
			check(dataset, true)
			check(future, true)
			check(outside, false)
			revoke(grant.RequestID)
			check(future, false)

			now, err := repo.wallClock(ctx)
			if err != nil {
				t.Fatal(err)
			}
			expires := now.Add(2 * time.Second)
			recursive = true
			grantInput.RequestID, grantInput.CatalogPath, grantInput.ExpiryMode, grantInput.ExpiresAt = uuid.New(), root, shared.SharingExpiryAtTime, &expires
			grant, err = svc.CreateIndependentGrant(ctx, grantInput)
			if err != nil {
				t.Fatal(err)
			}
			facts.paths = append(facts.paths, futureNamespace)
			check(dataset, true)
			check(futureNamespace, true)
			deadline := time.Now().Add(4 * time.Second)
			for {
				now, err := repo.wallClock(ctx)
				if err != nil || time.Now().After(deadline) {
					t.Fatalf("database clock did not reach the fixture expiry: %v", err)
				}
				if !now.Before(expires) {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			check(dataset, false)
			check(futureNamespace, false)
			if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grant.RequestID, Reason: "Close expired SDX test Grant"}); !errors.Is(err, ErrGrantRevocationExpired) {
				t.Fatalf("naturally expired Grant must be terminal: %v", err)
			}
		})
		t.Run("native dataset grant stays distinct from ordinary table", func(t *testing.T) {
			tenant := uint(tenantID)
			engine := models.Engine{Name: "Native dataset", EngineType: "postgresql", TenantID: &tenant, Version: 1, LifecycleState: "active",
				ConnectionInfo: models.ConnectionInfo{"host": "native-dataset.invalid"}, IdentityKey: models.JSONString(`{"host":"native-dataset.invalid"}`)}
			if err := db.Table("system.engines").Create(&engine).Error; err != nil {
				t.Fatal(err)
			}
			root := plugin.TabularItemPath(engine.ID, "schema", "survey", "routes")
			single, err := authorizationfacts.NativeCandidateBinding(root)
			if err != nil {
				t.Fatal(err)
			}
			fp := single.ItemFingerprint
			facts := authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: engine.ID,
				ItemFingerprint: fp, ItemType: "table", FullName: "survey.routes", BasisState: authorizationfacts.AuthorizationBasisComplete, ObservedAt: time.Now(),
				Boundary: &authorizationfacts.AuthorizationBoundary{Layout: "single", NativeTarget: root}, BoundaryHash: &single.BoundaryHash}
			svc := NewService(NewRepository(db), func(*models.Engine) bool { return true }).
				WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, tid uint, key string) (*authorizationfacts.AuthorizationFacts, error) {
					if tid != tenant || key != fp {
						t.Fatal("unexpected extra target")
					}
					return &facts, nil
				})).WithIndependentTargetVerifier(independentVerifierFunc(func(context.Context, int64, plugin.EngineCatalogPath) (int64, error) { return engine.Version, nil }))
			reader := qualify(readerRole.ID)
			credential := metadataFixtureUserToken(t, db, reader)
			targets := []plugin.EngineCatalogPath{root}
			check := func(visible, readable bool) {
				t.Helper()
				meta, err := svc.CheckMetaMetadataRead(ctx, credential, shared.SourceMetadataCheckRequest{Targets: targets})
				if err != nil || len(meta.Targets) != 1 || meta.Targets[0].Visible != visible {
					t.Fatalf("metadata want %v got %+v %v", visible, meta, err)
				}
				got, err := svc.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, svc, credential), credential, SourceReadCheckRequest{Targets: targets})
				if readable && (err != nil || got == nil) || !readable && !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatalf("read want %v got %+v %v", readable, got, err)
				}
			}
			cmd := CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID), CatalogPath: root, ItemFingerprint: fp,
				ExpectedBoundaryHash: single.BoundaryHash, RecipientType: "user", RecipientID: reader.PrincipalID, Action: shared.SourceAccessRead,
				ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Native dataset test"}
			issue := func() *SourceGrantView {
				t.Helper()
				cmd.RequestID = uuid.New()
				g, err := svc.CreateIndependentGrant(ctx, cmd)
				if err != nil {
					t.Fatal(err)
				}
				return g
			}
			revoke := func(g *SourceGrantView) {
				t.Helper()
				if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: g.RequestID, Reason: "Withdraw grant"}); err != nil {
					t.Fatal(err)
				}
			}
			old := issue()
			check(true, true)
			facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "whole", Scope: &authorizationfacts.ScopeBoundary{Format: datatype.NativeDatasetScope, RuleVersion: 1, Root: root}}
			hash, err := facts.ComputeBoundaryHash()
			if err != nil {
				t.Fatal(err)
			}
			facts.BoundaryHash = &hash
			datasetRead := client.ManagerPGReadCheckRequest{UserCredential: credential, Sources: []authorizationfacts.Binding{{ItemFingerprint: fp, BoundaryHash: hash, Scope: facts.Boundary.Scope}}}
			checkPage := func(allow bool) {
				t.Helper()
				got, err := svc.CheckManagerPGRead(ctx, tenantID, datasetRead, true)
				if allow && (err != nil || got == nil) || !allow && !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatalf("network preview: want %v got %+v err=%v", allow, got, err)
				}
			}
			checkPage(false)
			check(false, false)
			cmd.RequestID = uuid.New()
			if _, err := svc.CreateIndependentGrant(ctx, cmd); !errors.Is(err, ErrAuthorizationBoundaryChanged) {
				t.Fatalf("stale single digest accepted: %v", err)
			}
			revoke(old)
			cmd.ExpectedBoundaryHash = hash
			cmd.Action = shared.SourceAccessMetadataRead
			metaGrant := issue()
			checkPage(false)
			check(true, false)
			revoke(metaGrant)
			cmd.Action = shared.SourceAccessRead
			whole := issue()
			checkPage(true)
			if _, err := svc.CheckManagerPGRead(ctx, tenantID, datasetRead, false); !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatalf("dataset used in profile: %v", err)
			}

			if len(whole.ScopeBoundary) == 0 || whole.BoundaryHash != hash {
				t.Fatal("missing dataset scope")
			}
			check(true, true)
			if _, err := svc.resolveReadBindings(ctx, tenantID, targets); !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatalf("dataset used in raw native read: %v", err)
			}
			revoke(whole)
			checkPage(false)
			check(false, false)
			// Exercise the database guard independently of the Go wire validator.
			var row sourceGrant
			if err := db.Take(&row, "request_id = ?", whole.RequestID).Error; err != nil {
				t.Fatal(err)
			}
			for _, mutation := range []string{`{"rule_version":2}`, `{"members":[]}`, `{"root":{}}`} {
				row.RequestID = uuid.New()
				if err := db.Raw("SELECT ?::jsonb || ?::jsonb", string(whole.ScopeBoundary), mutation).Row().Scan(&row.ScopeBoundary); err != nil {
					t.Fatal(err)
				}
				var pgErr *pgconn.PgError
				if err := db.Create(&row).Error; !errors.As(err, &pgErr) || pgErr.ConstraintName != "source_grant_whole_scope" {
					t.Fatalf("invalid scope %s: %v", mutation, err)
				}
			}
			expiry := time.Now().UTC().Truncate(time.Microsecond).Add(3 * time.Second)
			cmd.ExpiryMode, cmd.ExpiresAt = shared.SharingExpiryAtTime, &expiry
			issue()
			check(true, true)
			checkPage(true)
			waitForSourceGrantExpiry(t, ctx, db, expiry)
			checkPage(false)
			check(false, false)
		})
		t.Run("exact MinIO Parquet dataset read and revocation", func(t *testing.T) {
			tenant := uint(tenantID)
			engine := models.Engine{Name: "MinIO whole Parquet", EngineType: "minio", TenantID: &tenant, Version: 1,
				LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": "dataset.invalid"}, IdentityKey: models.JSONString(`{"host":"dataset.invalid"}`)}
			if err := db.Table("system.engines").Create(&engine).Error; err != nil {
				t.Fatal(err)
			}
			root := plugin.ObjectDirectoryPath(engine.ID, "test-bucket", "dataset")
			fp := commonmodels.GenerateItemFingerprint(engine.ID, root.StringPath())
			scope := &authorizationfacts.ScopeBoundary{Format: "parquet", RuleVersion: 1, Root: root}
			facts := authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: engine.ID,
				ItemFingerprint: fp, ItemType: "object", FullName: root.StringPath(), BasisState: authorizationfacts.AuthorizationBasisComplete, ObservedAt: time.Now(),
				Boundary: &authorizationfacts.AuthorizationBoundary{Layout: "whole", Scope: scope}}
			hash, err := facts.ComputeBoundaryHash()
			if err != nil {
				t.Fatal(err)
			}
			facts.WholeTableRead = &authorizationfacts.Binding{ItemFingerprint: fp, BoundaryHash: hash, Scope: scope}
			facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "whole", MetadataTarget: &authorizationfacts.MetadataBoundary{
				Target: root, Layout: "whole", DataType: "table", Format: "parquet", CompositionDigest: strings.Repeat("a", 64)}}
			metaHash, err := facts.ComputeBoundaryHash()
			if err != nil {
				t.Fatal(err)
			}
			facts.BoundaryHash = &metaHash
			svc := NewService(NewRepository(db), func(*models.Engine) bool { return true }).
				WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, tenantID uint, fingerprint string) (*authorizationfacts.AuthorizationFacts, error) {
					if tenantID != tenant || fingerprint != fp {
						t.Fatal("wrong dataset tenant or fingerprint")
					}
					return &facts, nil
				})).WithIndependentTargetVerifier(independentVerifierFunc(func(context.Context, int64, plugin.EngineCatalogPath) (int64, error) {
				return engine.Version, nil
			}))
			reader := qualify(readerRole.ID)
			credential := metadataFixtureUserToken(t, db, reader)
			paths := []plugin.EngineCatalogPath{root}
			check := func(want bool) {
				t.Helper()
				checkNavigation(t, svc, credential, plugin.EngineCatalogRootPath(plugin.ObjectCatalogModel(), engine.ID), want)
				metadata, err := svc.CheckMetaMetadataRead(ctx, credential, shared.SourceMetadataCheckRequest{Targets: paths})
				if err != nil || metadata.Targets[0].Visible != want {
					t.Fatalf("dataset metadata visible=%v: %v, %v", want, metadata, err)
				}
				seen, err := svc.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, svc, credential), credential, SourceReadCheckRequest{Targets: paths})
				if want && (err != nil || seen == nil) || !want && !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatalf("dataset readable=%v: %v, %v", want, seen, err)
				}
			}
			check(false)
			command := CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: uuid.New(), CatalogPath: root,
				ItemFingerprint: fp, ExpectedBoundaryHash: metaHash, RecipientType: "user", RecipientID: reader.PrincipalID,
				Action: shared.SourceAccessRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Parquet dataset preview"}
			if _, err := svc.CreateIndependentGrant(ctx, command); !errors.Is(err, ErrAuthorizationBoundaryChanged) {
				t.Fatalf("metadata hash admitted as whole-table read: %v", err)
			}
			command.ExpectedBoundaryHash = hash
			grant, err := svc.CreateIndependentGrant(ctx, command)
			if err != nil || len(grant.ScopeBoundary) == 0 || grant.ItemFingerprint != fp {
				t.Fatalf("dataset Grant = %+v, %v", grant, err)
			}
			check(true)
			if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grant.RequestID, Reason: "Withdraw dataset read"}); err != nil {
				t.Fatal(err)
			}
			check(false)
		})
		for _, kind := range []string{"nfs", "ftp", "minio", "ftp-whitespace", "minio-whitespace", "nfs-whole", "minio-whole", "postgresql", "mysql", "mongodb", "elasticsearch", "redis", "neo4j", "kafka"} {
			t.Run(kind, func(t *testing.T) {
				tenant := uint(tenantID)
				engineType := strings.TrimSuffix(strings.TrimSuffix(kind, "-whole"), "-whitespace")
				engine := models.Engine{Name: "Metadata identity " + kind, EngineType: engineType, TenantID: &tenant, Version: 1, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": "metadata-" + kind + ".invalid"}, IdentityKey: models.JSONString(`{"host":"metadata-` + kind + `.invalid"}`)}
				if err := db.Table("system.engines").Create(&engine).Error; err != nil {
					t.Fatal(err)
				}
				target := plugin.FileItemPath(engine.ID, "outputs/nodes.gpkg")
				switch kind {
				case "mysql":
					target = plugin.TabularItemPath(engine.ID, "database", "a.b", "c")
				case "mongodb":
					target = plugin.EngineCatalogBranchLeafPath(plugin.DynamicSchemaCatalogModel(), engine.ID, "database", "a.b", "collection", "collection", "c")
				case "postgresql":
					target = plugin.TabularItemPath(engine.ID, "schema", "a.b", "view.c")
					target.Segments[len(target.Segments)-1].Kind = "view"
				case "minio":
					target = plugin.ObjectItemPath(engine.ID, "outputs", "nodes.gpkg")
				case "elasticsearch", "redis", "neo4j", "kafka":
					root, leaf := "service", "index"
					if kind == "redis" {
						root, leaf = "server", "keyspace"
					}
					if kind == "neo4j" {
						root, leaf = "server", "graph"
					}
					if kind == "kafka" {
						leaf = "topic"
					}
					target = plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: engine.ID, Segments: []plugin.EngineCatalogSegment{{Term: root, Kind: root, Name: ""}, {Term: leaf, Kind: leaf, Name: "a.b / 空格"}}}
				}
				if kind == "neo4j" {
					target.Segments = append(target.Segments[:1], plugin.EngineCatalogSegment{Term: "database", Kind: "namespace", Name: "neo4j"}, target.Segments[1])
				}
				if strings.HasSuffix(kind, "-whitespace") {
					target = plugin.FileItemPath(engine.ID, "outputs/ ")
					if engineType == "minio" {
						target = plugin.ObjectItemPath(engine.ID, "outputs", " ")
					}
					if target.Segments[len(target.Segments)-1].Name != " " {
						t.Fatal("physical whitespace identity changed")
					}
				}
				layout := "single"
				if strings.HasSuffix(kind, "-whole") {
					layout = "whole"
					target = plugin.FileDirectoryPath(engine.ID, "outputs/scene")
					if engineType == "minio" {
						target = plugin.ObjectDirectoryPath(engine.ID, "outputs", "scene")
					}
				}
				itemType, fullName, err := authorizationfacts.MetadataTargetIdentity(target)
				if err != nil {
					t.Fatal(err)
				}
				facts := authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: engine.ID, ItemType: itemType, FullName: fullName, ItemFingerprint: commonmodels.GenerateItemFingerprint(engine.ID, fullName), ObservedAt: time.Now(), BasisState: authorizationfacts.AuthorizationBasisComplete, Boundary: &authorizationfacts.AuthorizationBoundary{Layout: layout, MetadataTarget: &authorizationfacts.MetadataBoundary{Target: target, Layout: layout, DataType: "container", Format: "geopackage", CompositionDigest: strings.Repeat("a", 64)}}}
				native := kind == "mysql" || kind == "mongodb"
				metaRaw, _ := json.Marshal(facts.Boundary.MetadataTarget)
				pathRaw, _ := json.Marshal(target)
				var sqlValid bool
				if err := db.Raw("SELECT system.valid_source_metadata_target(?::jsonb,?::jsonb,?,?)", string(metaRaw), string(pathRaw), engine.ID, facts.ItemFingerprint).Scan(&sqlValid).Error; err != nil || !sqlValid {
					t.Fatal("valid SQL metadata identity rejected", err)
				}
				for _, key := range []string{"layout", "data_type", "format", "composition_digest"} {
					var malformed map[string]any
					if err := json.Unmarshal(metaRaw, &malformed); err != nil {
						t.Fatal(err)
					}
					malformed[key] = nil
					invalidRaw, _ := json.Marshal(malformed)
					sqlValid = true
					if err := db.Raw("SELECT system.valid_source_metadata_target(?::jsonb,?::jsonb,?,?)", string(invalidRaw), string(pathRaw), engine.ID, facts.ItemFingerprint).Scan(&sqlValid).Error; err != nil || sqlValid {
						t.Fatal("SQL accepted null metadata identity", key, err)
					}
				}
				if native {
					facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "single", NativeTarget: target}
				}
				hash, err := facts.ComputeBoundaryHash()
				if err != nil {
					t.Fatal(err)
				}
				facts.BoundaryHash = &hash
				missingTarget := target
				missingTarget.Segments = append([]plugin.EngineCatalogSegment(nil), target.Segments...)
				missingTarget.Segments[len(missingTarget.Segments)-1].Name = "missing"
				missingFP, _ := authorizationfacts.PrimaryCandidateFingerprint(missingTarget)
				offline := false
				verifierCalls := 0
				repo := NewRepository(db)
				service := NewService(repo, func(*models.Engine) bool { return true }).WithAuthorizationFactsReader(bindingFactsReaderFunc(func(c context.Context, wanted uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
					if fp == missingFP {
						return nil, &client.TenantAPIError{StatusCode: http.StatusNotFound}
					}
					if wanted != tenant || fp != facts.ItemFingerprint {
						t.Fatal("wrong trusted Meta scope")
					}
					if offline {
						return nil, errors.New("private Meta failure")
					}
					copy := facts
					return &copy, nil
				})).WithIndependentTargetVerifier(independentVerifierFunc(func(context.Context, int64, plugin.EngineCatalogPath) (int64, error) {
					verifierCalls++
					return 0, ErrIndependentGrantSourceUnavailable
				}))
				reader := qualify(readerRole.ID)
				credential := metadataFixtureUserToken(t, db, reader)
				request := shared.SourceMetadataCheckRequest{Targets: []plugin.EngineCatalogPath{target}}
				check := func(want bool) {
					t.Helper()
					for _, fn := range []func(context.Context, string, shared.SourceMetadataCheckRequest) (*shared.SourceMetadataCheck, error){service.CheckMetaMetadataRead, service.CheckMetaLineageRead} {
						result, err := fn(ctx, credential, request)
						if err != nil || !result.Matches(request) || result.Targets[0].Visible != want {
							t.Fatalf("visible=%v result=%+v err=%v", want, result, err)
						}
					}
					root := plugin.EngineCatalogPath{Version: target.Version, EngineID: target.EngineID, Segments: append([]plugin.EngineCatalogSegment(nil), target.Segments[:1]...)}
					navigation := shared.SourceNavigationCheckRequest{Targets: []plugin.EngineCatalogPath{root}}
					visible, err := service.CheckDevelopNavigation(ctx, credential, navigation)
					if err != nil || !visible.MatchesNavigation(navigation) || visible.Targets[0].Visible != want {
						t.Fatalf("Develop engine root visible=%v result=%+v err=%v", want, visible, err)
					}
					visible, err = service.CheckManagerNavigation(ctx, credential, navigation)
					if err != nil || !visible.MatchesNavigation(navigation) || visible.Targets[0].Visible != want {
						t.Fatalf("engine root visible=%v result=%+v err=%v", want, visible, err)
					}
				}
				check(false)
				command := CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: uuid.New(), CatalogPath: target, ItemFingerprint: facts.ItemFingerprint, ExpectedBoundaryHash: hash, RecipientType: "user", RecipientID: reader.PrincipalID, Action: shared.SourceAccessMetadataRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "View metadata only"}
				grant, err := service.CreateIndependentGrant(ctx, command)
				if err != nil {
					t.Fatal(err)
				}
				if ((!native && len(grant.MetadataTarget) == 0) || (native && len(grant.MetadataTarget) != 0)) || len(grant.FileComposition) > 0 || grant.Action != "metadata_read" || verifierCalls != 0 {
					t.Fatal("metadata Grant lost its exclusive boundary")
				}
				check(true)
				configureSearchObservationFixture(t, service)
				searchRequest := shared.SourceSearchCheckRequest{Targets: request.Targets, QueryNonce: "0123456789abcdef0123456789abcdef"}
				search, err := service.CheckManagerSearchRead(ctx, credential, searchRequest)
				if err != nil || !search.Matches(searchRequest) || !search.Targets[0].Visible || search.Targets[0].ContentReadable {
					t.Fatalf("metadata-only Grant reached content search: %+v %v", search, err)
				}
				mixed := shared.SourceMetadataCheckRequest{Targets: []plugin.EngineCatalogPath{missingTarget, target}}
				mixedCtx, mixedTiming := ObserveMetaLineageTiming(ctx)
				mixedResult, err := service.CheckMetaLineageRead(mixedCtx, credential, mixed)
				if err != nil || !mixedResult.Matches(mixed) || mixedResult.Targets[0].Visible || !mixedResult.Targets[1].Visible {
					t.Fatal("missing target poisoned a visible target or disclosed existence", err)
				}
				assertMetadataTiming(t, mixedTiming(), "meta_lineage", 1)
				absent := shared.SourceMetadataCheckRequest{Targets: []plugin.EngineCatalogPath{missingTarget}}
				absentCtx, absentTiming := ObserveMetaLineageTiming(ctx)
				missingResult, err := service.CheckMetaLineageRead(absentCtx, credential, absent)
				if err != nil || !missingResult.Matches(absent) || missingResult.Targets[0].Visible {
					t.Fatal("missing target was not independently invisible", err)
				}
				assertMetadataTiming(t, absentTiming(), "meta_lineage", 0)
				for _, tc := range []struct {
					request shared.SourceMetadataCheckRequest
					queries int64
				}{{mixed, 1}, {absent, 0}} {
					queryCtx, report := ObserveMetaQueryTiming(ctx)
					got, err := service.CheckMetaMetadataRead(queryCtx, credential, tc.request)
					if err != nil || !got.Matches(tc.request) || got.Targets[0].Visible || (tc.queries == 1 && !got.Targets[1].Visible) {
						t.Fatal("timed metadata visibility changed", err)
					}
					event := report()
					assertMetadataTiming(t, event, "meta_query", tc.queries)
					phases := metadataTimingFields(event.Value)
					if phases["engine_action_ns"].Int64() <= 0 || phases["metadata_binding_ns"].Int64() < phases["meta_facts_ns"].Int64() || phases["rule_observation_ns"].Int64() < metadataTimingFields(phases["final_auth"])["wall_ns"].Int64() {
						t.Fatal("incomplete metadata query phases")
					}
				}
				rows, total, err := repo.listAccountGrantRelations(ctx, tenantID, int64(engine.ID), reader.PrincipalID, 1, 100, SourceGrantFilter{})
				if err != nil || total != 1 || len(rows) != 1 || rows[0].Inspection == nil || !rows[0].Inspection.RuleCovered {
					t.Fatalf("metadata relation: %+v %d %v", rows, total, err)
				}
				binding, err := facts.MetadataBinding()
				if err != nil {
					t.Fatal(err)
				}
				if !native {
					if _, err := bindSourceReadTargets(request.Targets, []authorizationfacts.Binding{binding}, "read", nil); err == nil {
						t.Fatal("metadata identity encoded as content authorization")
					}
					if _, err := service.resolveReadBindings(ctx, tenantID, request.Targets); !errors.Is(err, ErrAuthorizationBoundaryChanged) {
						t.Fatal("content proof accepted metadata", err)
					}
				}
				if result, err := service.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, service, credential), credential, SourceReadCheckRequest{Targets: request.Targets}); result != nil || err == nil {
					t.Fatal("metadata Grant allowed preview", err)
				}
				readCommand := command
				readCommand.RequestID = uuid.New()
				readCommand.Action = "read"
				if _, err := service.CreateIndependentGrant(ctx, readCommand); err == nil {
					t.Fatal("unsupported content profile issued a read Grant")
				}
				if !native {
					stored, err := repo.findSourceGrant(ctx, grant.RequestID)
					if err != nil {
						t.Fatal(err)
					}
					invalid := *stored
					invalid.RequestID = uuid.New()
					invalid.Action = "read"
					if err := db.Create(&invalid).Error; err == nil {
						t.Fatal("SQL accepted metadata boundary for read")
					}
					original := *facts.Boundary.MetadataTarget
					changed := original
					changed.CompositionDigest = strings.Repeat("b", 64)
					facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: layout, MetadataTarget: &changed}
					next, err := facts.ComputeBoundaryHash()
					if err != nil {
						t.Fatal(err)
					}
					facts.BoundaryHash = &next
					check(false)
					facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: layout, MetadataTarget: &original}
					facts.BoundaryHash = &hash
					check(true)
				}
				offline = true
				if result, err := service.CheckMetaLineageRead(ctx, credential, request); result != nil || !errors.Is(err, ErrAuthorizationFactsUnavailable) {
					t.Fatal("Meta outage reused Allow", err)
				}
				offline = false
				if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grant.RequestID, Reason: "Withdraw metadata"}); err != nil {
					t.Fatal(err)
				}
				check(false)
				if kind == "nfs" {
					var expires time.Time
					if err := db.Raw("SELECT clock_timestamp()+interval '2 seconds'").Scan(&expires).Error; err != nil {
						t.Fatal(err)
					}
					command.RequestID = uuid.New()
					command.ExpiryMode = shared.SharingExpiryAtTime
					command.ExpiresAt = &expires
					if _, err := service.CreateIndependentGrant(ctx, command); err != nil {
						t.Fatal(err)
					}
					check(true)
					if err := db.Exec("SELECT pg_sleep(GREATEST(0,EXTRACT(EPOCH FROM (?::timestamptz-clock_timestamp())))+0.03)", expires).Error; err != nil {
						t.Fatal(err)
					}
					check(false)
				}
			})
		}
	})
}

func metadataFixtureUserToken(t *testing.T, db *gorm.DB, user userProvenance) string {
	t.Helper()
	ctx := t.Context()
	repo := iam.NewRepository(db)
	tokens, err := iam.NewTokenFamilyService(repo, iam.BrowserSessionConfig{AccessTokenTTL: time.Hour, ResourceTicketOwners: []string{"manager"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := iam.NewContextSelectionService(repo, tokens)
	if err != nil {
		t.Fatal(err)
	}
	var now time.Time
	if err := db.Raw("SELECT clock_timestamp()").Scan(&now).Error; err != nil {
		t.Fatal(err)
	}
	login, err := selection.BeginContextSelection(ctx, iam.BeginContextSelectionInput{PrincipalID: user.PrincipalID, Authentication: iam.SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: iam.AssuranceLevelAAL1, AuthenticatedAt: now}})
	if err != nil {
		t.Fatal(err)
	}
	session := login.Session
	if login.Challenge != nil {
		session, err = selection.ConsumeContextSelection(ctx, iam.ConsumeContextSelectionInput{SelectionTicket: login.Challenge.SelectionTicket, Choice: iam.ContextSelectionChoice{Type: iam.ContextTypeTenant, TenantMembershipID: &user.MembershipID}})
	}
	if err != nil || session == nil {
		t.Fatal("User session missing", err)
	}
	return session.AccessToken
}

func assertMetadataTiming(t *testing.T, observed slog.Attr, group string, wantQueries int64) {
	t.Helper()
	fields := metadataTimingFields(observed.Value)
	if observed.Key != group || fields["rule_query_count"].Int64() != wantQueries ||
		(fields["rule_sql_ns"].Int64() > 0) != (wantQueries > 0) || fields["meta_facts_ns"].Int64() <= 0 {
		t.Fatalf("invalid metadata query timing: %v", observed)
	}
	for _, phase := range []string{"pre_meta_auth", "final_auth"} {
		phaseFields := metadataTimingFields(fields[phase])
		begin, wall := phaseFields["outer_transaction_begin_ns"].Int64(), phaseFields["wall_ns"].Int64()
		if begin <= 0 || wall <= begin {
			t.Fatalf("invalid outer transaction timing in %s: %v", phase, fields[phase])
		}
		iamStages := metadataTimingFields(phaseFields["iam_ns"])
		if len(iamStages) != 6 {
			t.Fatalf("expected only six IAM phases in %s: %v", phase, iamStages)
		}
		for _, stage := range []string{"session_snapshot", "organization", "role_permissions"} {
			if duration := iamStages[stage].Int64(); duration <= 0 || duration >= wall {
				t.Fatalf("invalid IAM phase %s in %s: %v", stage, phase, iamStages)
			}
		}
	}
}

func metadataTimingFields(value slog.Value) map[string]slog.Value {
	fields := make(map[string]slog.Value)
	for _, field := range value.Group() {
		fields[field.Key] = field.Value
	}
	return fields
}

func hdfsSingleFileFacts(t *testing.T, target plugin.EngineCatalogPath, format string) *authorizationfacts.AuthorizationFacts {
	t.Helper()
	name := target.StringPath()
	fp := commonmodels.GenerateItemFingerprint(target.EngineID, name)
	m := &authorizationfacts.MetadataBoundary{Target: target, DataType: "table", Layout: "single", Format: format, CompositionDigest: strings.Repeat("a", 64)}
	facts := &authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: target.EngineID, ItemType: "file", FullName: name, ItemFingerprint: fp, ObservedAt: time.Now(), BasisState: authorizationfacts.AuthorizationBasisComplete, Boundary: &authorizationfacts.AuthorizationBoundary{Layout: "single", MetadataTarget: m}}
	hash, err := facts.ComputeBoundaryHash()
	if err != nil {
		t.Fatal(err)
	}
	facts.BoundaryHash = &hash
	content := *facts
	composition, err := authorizationfacts.NewFileCompositionBoundary(format, []authorizationfacts.FileCompositionRef{{Target: target, Role: "main", Required: true, Primary: true}})
	if err != nil {
		t.Fatal(err)
	}
	content.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "single", FileComposition: composition}
	digest, err := content.ComputeBoundaryHash()
	if err != nil {
		t.Fatal(err)
	}
	facts.SingleFileRead = &authorizationfacts.Binding{ItemFingerprint: fp, BoundaryHash: digest, FileComposition: composition}
	if err := facts.Validate(); err != nil {
		t.Fatal(err)
	}
	return facts
}

func indexReadFacts(t *testing.T, target plugin.EngineCatalogPath) *authorizationfacts.AuthorizationFacts {
	t.Helper()
	b, err := authorizationfacts.NativeCandidateBinding(target)
	if err != nil {
		t.Fatal(err)
	}
	m := &authorizationfacts.MetadataBoundary{Target: target, DataType: "table", Layout: "single", CompositionDigest: strings.Repeat("a", 64)}
	f := &authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: target.EngineID, ItemType: "index", FullName: target.StringPath(), ItemFingerprint: b.ItemFingerprint, ObservedAt: time.Now(), BasisState: authorizationfacts.AuthorizationBasisComplete, Boundary: &authorizationfacts.AuthorizationBoundary{Layout: "single", MetadataTarget: m}, IndexRead: &b}
	hash, err := f.ComputeBoundaryHash()
	if err != nil {
		t.Fatal(err)
	}
	f.BoundaryHash = &hash
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	return f
}

func directReadFacts(t *testing.T, target plugin.EngineCatalogPath) *authorizationfacts.AuthorizationFacts {
	t.Helper()
	b, err := authorizationfacts.NativeCandidateBinding(target)
	if err != nil {
		t.Fatal(err)
	}
	m := &authorizationfacts.MetadataBoundary{Target: target, DataType: "key_value", Layout: "single", CompositionDigest: strings.Repeat("a", 64)}
	f := &authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: target.EngineID, ItemType: target.Segments[1].Term, FullName: target.StringPath(), ItemFingerprint: b.ItemFingerprint, ObservedAt: time.Now(), BasisState: authorizationfacts.AuthorizationBasisComplete, Boundary: &authorizationfacts.AuthorizationBoundary{Layout: "single", MetadataTarget: m}, KeyspaceRead: &b}
	if plugin.IsExactTopicPath(target) {
		m.DataType = "unknown"
		f.TopicRead = &b
		f.KeyspaceRead = nil
	}
	hash, err := f.ComputeBoundaryHash()
	if err != nil {
		t.Fatal(err)
	}
	f.BoundaryHash = &hash
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	return f
}
