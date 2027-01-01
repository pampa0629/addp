package iam

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	commonauth "github.com/addp/common/authorization"
	systemauthorization "github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/testsupport"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestDelegationServiceAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("set ADDP_SYSTEM_POSTGRES_TEST_DSN to a disposable PostgreSQL 15+ database")
	}
	testsupport.RequireDisposablePostgresDSN(t, dsn)

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`DROP SCHEMA IF EXISTS system CASCADE`).Error; err != nil {
		t.Fatalf("reset delegation test schema: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := migration.NewRunner(dsn).Run(ctx); err != nil {
		t.Fatalf("apply IAM migrations: %v", err)
	}

	repository := NewRepository(db)
	tokenService, err := NewTokenFamilyService(repository, BrowserSessionConfig{
		ResourceTicketOwners: []string{"manager"},
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	selectionService, err := NewContextSelectionService(repository, tokenService)
	if err != nil {
		t.Fatal(err)
	}
	delegationService, err := NewDelegationService(
		repository,
		systemauthorization.ToolAuthorizationCatalog{},
		DelegationServiceConfig{},
	)
	if err != nil {
		t.Fatal(err)
	}
	identityService := NewIdentityService(repository, nil)
	membershipService := NewTenantMembershipService(repository, testFixtureDatabaseClock(t, db))
	audit := AuditMetadata{RequestID: stringPointer("delegation-postgres")}
	user := createContextSelectionUser(t, ctx, identityService, "delegation-user", audit)
	tenant := createContextSelectionTenant(t, ctx, membershipService, "delegation", audit)
	membership := establishContextSelectionMembership(t, ctx, membershipService, tenant.ID, user.PrincipalID, audit)
	insertRoleAssignment(
		t,
		db,
		user.PrincipalID,
		"tenant.data_engineer",
		"tenant",
		&tenant.ID,
		nil,
		nil,
		time.Now().UTC().Add(-time.Minute),
		nil,
		"manual",
	)
	sessionSelection, err := selectionService.BeginContextSelection(ctx, BeginContextSelectionInput{
		PrincipalID: user.PrincipalID,
		Authentication: SessionAuthentication{
			Methods:         []string{"password"},
			AssuranceLevel:  AssuranceLevelAAL1,
			AuthenticatedAt: time.Now().UTC().Add(-time.Minute),
		},
		Audit: audit,
	})
	if err != nil || sessionSelection.Session == nil {
		t.Fatalf("issue source browser session: result=%#v error=%v", sessionSelection, err)
	}

	issued, err := delegationService.IssueDelegatedAccessToken(ctx, IssueDelegatedAccessTokenInput{
		SourceAccessToken: sessionSelection.Session.AccessToken,
		Audience:          "develop",
		Scopes:            []string{"workflow.run"},
		AgentRunID:        "run-first-party",
		ToolCallID:        "call-first-party",
		Audit:             audit,
	})
	if err != nil {
		logCredentialValidationBoundaries(t, err)
		t.Fatalf("issue first-party delegation: %#v", err)
	}
	if !strings.HasPrefix(issued.AccessToken, "addp_dat_") || issued.TokenType != "Bearer" ||
		issued.Audience != "develop" || len(issued.Scopes) != 1 || issued.Scopes[0] != "workflow.run" {
		t.Fatalf("issued delegation = %#v", issued)
	}
	var stored DelegatedAccessToken
	if err := db.Where("agent_run_id = ? AND tool_call_id = ?", "run-first-party", "call-first-party").Take(&stored).Error; err != nil {
		t.Fatalf("load stored delegation: %v", err)
	}
	if lifetime := stored.ExpiresAt.Sub(stored.CreatedAt); lifetime <= 0 || lifetime > defaultDelegatedAccessTokenTTL {
		t.Fatalf("delegated lifetime = %s, want within (0, %s]", lifetime, defaultDelegatedAccessTokenTTL)
	}
	if !issued.ExpiresAt.Equal(stored.ExpiresAt) {
		t.Fatalf("issued expiry %s differs from stored expiry %s", issued.ExpiresAt, stored.ExpiresAt)
	}
	if stored.TokenHash == issued.AccessToken || stored.TokenHash != hashOpaqueToken(issued.AccessToken) {
		t.Fatalf("delegated token was not stored as SHA-256 hash: %q", stored.TokenHash)
	}
	var source AccessToken
	if err := db.Where("token_hash = ?", hashOpaqueToken(sessionSelection.Session.AccessToken)).Take(&source).Error; err != nil {
		t.Fatal(err)
	}
	var family RefreshTokenFamily
	if err := db.First(&family, source.FamilyID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.SourceAccessTokenID != source.ID || stored.ExpiresAt.After(source.ExpiresAt) || stored.ExpiresAt.After(family.ExpiresAt) {
		t.Fatalf("stored delegation lifetime/source = token:%#v source:%#v family:%#v", stored, source, family)
	}
	resolved, err := NewAuthContextService(repository)
	if err != nil {
		t.Fatal(err)
	}
	projected, err := resolved.ResolveDelegatedAccessToken(ctx, issued.AccessToken)
	if err != nil {
		t.Fatalf("resolve issued delegation: %v", err)
	}
	if projected.Client.ClientID == nil || *projected.Client.ClientID != "addp-web" ||
		projected.Delegation == nil || projected.Delegation.AgentRunID != "run-first-party" {
		t.Fatalf("projected delegation = %#v", projected)
	}

	if _, err := delegationService.IssueDelegatedAccessToken(ctx, IssueDelegatedAccessTokenInput{
		SourceAccessToken: sessionSelection.Session.AccessToken,
		Audience:          "develop",
		Scopes:            []string{"workflow.run"},
		AgentRunID:        "run-first-party",
		ToolCallID:        "call-first-party",
		Audit:             audit,
	}); !errors.Is(err, ErrDelegationConflict) || !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("duplicate delegation error=%v", err)
	}
	if _, err := delegationService.IssueDelegatedAccessToken(ctx, IssueDelegatedAccessTokenInput{
		SourceAccessToken: sessionSelection.Session.AccessToken,
		Audience:          "system",
		Scopes:            []string{"engine.list"},
		AgentRunID:        "run-permission-denied",
		ToolCallID:        "call-permission-denied",
		Audit:             audit,
	}); !errors.Is(err, ErrDelegationPermissionDenied) || !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("Role Permission denial error=%v", err)
	}

	currentTime := testFixtureDatabaseClock(t, db)().Add(-time.Second).Truncate(time.Microsecond)
	oauthToken := "addp_at_oauth_delegation"
	insertOAuthSourceAccessToken(
		t,
		db,
		user.PrincipalID,
		membership.Membership.ID,
		uuid.NewString(),
		oauthToken,
		[]string{"workflow.run"},
		currentTime,
	)
	oauthIssued, err := delegationService.IssueDelegatedAccessToken(ctx, IssueDelegatedAccessTokenInput{
		SourceAccessToken: oauthToken,
		Audience:          "develop",
		Scopes:            []string{"workflow.run"},
		AgentRunID:        "run-oauth",
		ToolCallID:        "call-oauth",
		Audit:             audit,
	})
	if err != nil {
		t.Fatalf("issue OAuth delegation: %v", err)
	}
	oauthContext, err := resolved.ResolveDelegatedAccessToken(ctx, oauthIssued.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if oauthContext.Client.ClientID == nil || *oauthContext.Client.ClientID != "addp-cli" ||
		oauthContext.Delegation == nil || oauthContext.Delegation.DelegatedByClientID != "addp-cli" {
		t.Fatalf("OAuth delegated context = %#v", oauthContext)
	}

	narrowOAuthToken := "addp_at_oauth_scope_denied"
	insertOAuthSourceAccessToken(
		t,
		db,
		user.PrincipalID,
		membership.Membership.ID,
		uuid.NewString(),
		narrowOAuthToken,
		[]string{"workflow.validate"},
		currentTime,
	)
	if _, err := delegationService.IssueDelegatedAccessToken(ctx, IssueDelegatedAccessTokenInput{
		SourceAccessToken: narrowOAuthToken,
		Audience:          "develop",
		Scopes:            []string{"workflow.run"},
		AgentRunID:        "run-oauth-denied",
		ToolCallID:        "call-oauth-denied",
		Audit:             audit,
	}); !errors.Is(err, ErrDelegationPermissionDenied) || !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("OAuth scope expansion error=%v", err)
	}

	invalidHTTPStatus := 99
	rollbackAudit := audit
	rollbackAudit.HTTPStatus = &invalidHTTPStatus
	if _, err := delegationService.IssueDelegatedAccessToken(ctx, IssueDelegatedAccessTokenInput{
		SourceAccessToken: sessionSelection.Session.AccessToken,
		Audience:          "develop",
		Scopes:            []string{"workflow.run"},
		AgentRunID:        "run-audit-rollback",
		ToolCallID:        "call-audit-rollback",
		Audit:             rollbackAudit,
	}); err == nil {
		t.Fatal("invalid audit metadata unexpectedly succeeded")
	}
	var rollbackCount int64
	if err := db.Model(&DelegatedAccessToken{}).
		Where("agent_run_id = ? AND tool_call_id = ?", "run-audit-rollback", "call-audit-rollback").
		Count(&rollbackCount).Error; err != nil || rollbackCount != 0 {
		t.Fatalf("delegation was not rolled back with audit: count=%d error=%v", rollbackCount, err)
	}

	var auditCount int64
	if err := db.Table("system.audit_logs").Where("event_name = ?", "iam.delegation.issued").Count(&auditCount).Error; err != nil {
		t.Fatal(err)
	}
	if auditCount != 2 {
		t.Fatalf("delegation audit count=%d, want 2", auditCount)
	}
	var leakedSecretCount int64
	if err := db.Table("system.audit_logs").
		Where("event_name = ? AND details::text LIKE ?", "iam.delegation.issued", "%addp_dat_%").
		Count(&leakedSecretCount).Error; err != nil || leakedSecretCount != 0 {
		t.Fatalf("delegation audit leaked token: count=%d error=%v", leakedSecretCount, err)
	}

	// Exercise the generated production Catalog and real IAM transaction, not a
	// substitute owner-prefix or mocked Permission calculation.
	for _, missing := range []string{"none", "transfer.task.create", "meta.catalog.read", "system.engine.read"} {
		t.Run("config check missing "+missing, func(t *testing.T) {
			permissions := []string{"transfer.task.create", "meta.catalog.read", "system.engine.read"}
			keys := make([]string, 0, len(permissions))
			for _, key := range permissions {
				if key != missing && key != "system.engine.read" {
					keys = append(keys, key)
				}
			}
			suffix := strings.ReplaceAll(missing, ".", "_")
			checkUser := createContextSelectionUser(t, ctx, identityService, "precheck-"+suffix, audit)
			establishContextSelectionMembership(t, ctx, membershipService, tenant.ID, checkUser.PrincipalID, audit)
			role, err := NewTenantRoleService(repository, time.Now).CreateRole(ctx, CreateTenantRoleInput{
				TenantID: tenant.ID, RoleKey: "tenant.precheck_" + suffix, Name: "Precheck fixture",
				PermissionKeys: keys, ActorPrincipalID: checkUser.PrincipalID, Audit: audit,
			})
			if err != nil {
				t.Fatal(err)
			}
			insertRoleAssignment(t, db, checkUser.PrincipalID, role.RoleKey, "tenant", &tenant.ID, nil, nil, time.Now().UTC().Add(-time.Minute), nil, "manual")
			// engine.read is intentionally not tenant-customizable. Use its
			// existing built-in role, which supplies neither Meta nor Transfer.
			if missing != "system.engine.read" {
				insertRoleAssignment(t, db, checkUser.PrincipalID, "tenant.infrastructure_administrator", "tenant", &tenant.ID, nil, nil, time.Now().UTC().Add(-time.Minute), nil, "manual")
			}
			now, err := repository.CurrentDatabaseTime(ctx)
			if err != nil {
				t.Fatal(err)
			}
			session, err := selectionService.BeginContextSelection(ctx, BeginContextSelectionInput{
				PrincipalID:    checkUser.PrincipalID,
				Authentication: SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: AssuranceLevelAAL1, AuthenticatedAt: now.Add(-time.Second)}, Audit: audit,
			})
			if err != nil || session.Session == nil {
				t.Fatalf("issue precheck session: %v", err)
			}
			issued, err := delegationService.IssueDelegatedAccessToken(ctx, IssueDelegatedAccessTokenInput{
				SourceAccessToken: session.Session.AccessToken, Audience: "transfer", Scopes: []string{"transfer.task.config.check"},
				AgentRunID: "run-precheck-" + suffix, ToolCallID: "call-precheck", Audit: audit,
			})
			if missing != "none" {
				if !errors.Is(err, ErrDelegationPermissionDenied) {
					t.Fatalf("missing %s was not denied: %v", missing, err)
				}
				var count int64
				if err := db.Model(&DelegatedAccessToken{}).Where("agent_run_id = ?", "run-precheck-"+suffix).Count(&count).Error; err != nil || count != 0 {
					t.Fatalf("denied delegation persisted: %d %v", count, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			actual, err := resolved.ResolveDelegatedAccessToken(ctx, issued.AccessToken)
			if err != nil || !commonauth.HasContextPermissions(*actual, permissions...) ||
				len(actual.Client.Audiences) != 1 || actual.Client.Audiences[0] != "transfer" ||
				len(actual.Client.Scopes) != 1 || actual.Client.Scopes[0] != "transfer.task.config.check" {
				t.Fatalf("delegated intersection or boundary lost: %+v %v", actual, err)
			}
		})
	}

	t.Run("query draft is a single Copilot scope and follows the AI role", func(t *testing.T) {
		ai := createContextSelectionUser(t, ctx, identityService, "draft-only", audit)
		establishContextSelectionMembership(t, ctx, membershipService, tenant.ID, ai.PrincipalID, audit)
		assignment := insertRoleAssignment(t, db, ai.PrincipalID, "tenant.ai_user", "tenant", &tenant.ID, nil, nil, time.Now().UTC().Add(-time.Minute), nil, "manual")
		session, err := selectionService.BeginContextSelection(ctx, BeginContextSelectionInput{PrincipalID: ai.PrincipalID,
			Authentication: SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: AssuranceLevelAAL1, AuthenticatedAt: time.Now().UTC().Add(-time.Minute)}, Audit: audit})
		if err != nil || session.Session == nil {
			t.Fatal("AI session", err)
		}
		request := IssueDelegatedAccessTokenInput{SourceAccessToken: session.Session.AccessToken, Audience: "copilot", Scopes: []string{"query.draft.generate"}, AgentRunID: uuid.NewString(), ToolCallID: "draft", Audit: audit}
		wrong := request
		wrong.Audience = "develop"
		if _, err := delegationService.IssueDelegatedAccessToken(ctx, wrong); !errors.Is(err, commonapi.ErrBadRequest) {
			t.Fatalf("wrong draft audience: %v", err)
		}
		wrong = request
		wrong.SourceAccessToken = sessionSelection.Session.AccessToken
		if _, err := delegationService.IssueDelegatedAccessToken(ctx, wrong); !errors.Is(err, ErrDelegationPermissionDenied) {
			t.Fatalf("missing draft permission: %v", err)
		}
		issued, err := delegationService.IssueDelegatedAccessToken(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		projection, err := resolved.ResolveDelegatedAccessToken(ctx, issued.AccessToken)
		if err != nil || projection == nil || projection.Context.TenantID == nil || *projection.Context.TenantID != strconv.FormatInt(tenant.ID, 10) ||
			projection.Principal.ID != strconv.FormatInt(ai.PrincipalID, 10) || projection.Delegation == nil || projection.Delegation.ToolCallID != request.ToolCallID ||
			len(projection.Client.Audiences) != 1 || projection.Client.Audiences[0] != request.Audience || len(projection.Client.Scopes) != 1 || projection.Client.Scopes[0] != request.Scopes[0] ||
			!commonauth.HasContextPermissions(*projection, "copilot.sql.execute") {
			t.Fatal("invalid draft authorization", err)
		}
		for _, key := range []string{"manager.data_item.read", "develop.data_read.execute", "develop.data_ddl.execute", "develop.data_write.execute", "develop.task.execute"} {
			if commonauth.HasContextPermissions(*projection, key) {
				t.Fatalf("unexpected draft authority %q", key)
			}
		}
		if result := db.Exec(`UPDATE system.role_assignments SET status='revoked',revoked_reason='draft test',revoked_at=clock_timestamp(),revoked_by_principal_id=? WHERE id=?`, ai.PrincipalID, assignment); result.Error != nil || result.RowsAffected != 1 {
			t.Fatal("revoke AI role", result.Error)
		}
		if _, err := resolved.ResolveDelegatedAccessToken(ctx, issued.AccessToken); !errors.Is(err, commonapi.ErrUnauthorized) {
			t.Fatalf("revoked draft token: %v", err)
		}
		request.ToolCallID = "after-revoke"
		if _, err := delegationService.IssueDelegatedAccessToken(ctx, request); !errors.Is(err, commonapi.ErrUnauthorized) {
			t.Fatalf("reissued after revocation: %v", err)
		}
	})

	t.Run("ontology fact claim binds object and is atomic", func(t *testing.T) {
		role, err := NewTenantRoleService(repository, time.Now).CreateRole(ctx, CreateTenantRoleInput{
			TenantID: tenant.ID, RoleKey: "tenant.ontology_fixture", Name: "Ontology fixture",
			PermissionKeys: []string{"ontology.semantic.read"}, ActorPrincipalID: user.PrincipalID, Audit: audit,
		})
		if err != nil {
			t.Fatal(err)
		}
		insertRoleAssignment(t, db, user.PrincipalID, role.RoleKey, "tenant", &tenant.ID, nil, nil, time.Now().UTC().Add(-time.Minute), nil, "manual")
		insertRoleAssignment(t, db, user.PrincipalID, "tenant.data_viewer", "tenant", &tenant.ID, nil, nil, time.Now().UTC().Add(-time.Minute), nil, "manual")
		now, err := repository.CurrentDatabaseTime(ctx)
		if err != nil {
			t.Fatal(err)
		}
		session, err := selectionService.BeginContextSelection(ctx, BeginContextSelectionInput{PrincipalID: user.PrincipalID,
			Authentication: SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: AssuranceLevelAAL1, AuthenticatedAt: now.Add(-time.Second)}, Audit: audit})
		if err != nil || session.Session == nil {
			t.Fatalf("issue source session: %v", err)
		}
		binding := commonauth.OntologyRuleEvaluation{OntologyID: "outdoor", Revision: 2, Generation: uuid.NewString(), ActivationVersion: 3, RuleID: "valid_activity", ObjectID: "synthetic-sensitive-id"}
		request := IssueDelegatedAccessTokenInput{SourceAccessToken: session.Session.AccessToken, Audience: "ontology", Scopes: []string{commonauth.OntologyRuleEvaluateTool}, AgentRunID: uuid.NewString(), ToolCallID: "call-evaluation", Audit: audit}
		if _, err = delegationService.IssueDelegatedAccessToken(ctx, request); !errors.Is(err, commonapi.ErrBadRequest) {
			t.Fatalf("unbound evaluation issuance: %v", err)
		}
		request.RuleEvaluation = &binding
		if _, err = delegationService.IssueDelegatedAccessToken(ctx, request); err != nil {
			t.Fatal(err)
		}
		call := commonauth.OntologyRuleCall{AgentRunID: request.AgentRunID, ToolCallID: request.ToolCallID, PrincipalID: strconv.FormatInt(user.PrincipalID, 10), Evaluation: binding}
		wrong := call
		wrong.Evaluation.ObjectID = "another-record"
		if _, err = delegationService.ConsumeOntologyRuleEvaluation(ctx, tenant.ID, wrong, audit); !errors.Is(err, commonapi.ErrForbidden) {
			t.Fatalf("substituted object: %v", err)
		}
		if _, err = delegationService.ConsumeOntologyRuleEvaluation(ctx, tenant.ID+1, call, audit); !errors.Is(err, commonapi.ErrForbidden) {
			t.Fatalf("substituted tenant: %v", err)
		}
		results := make(chan error, 2)
		for range 2 {
			go func() {
				roles, err := delegationService.ConsumeOntologyRuleEvaluation(ctx, tenant.ID, call, audit)
				if err == nil && (roles.ActorPrincipalID != call.PrincipalID || roles.TenantID != strconv.FormatInt(tenant.ID, 10)) {
					err = errors.New("wrong subject returned")
				}
				results <- err
			}()
		}
		first, second := <-results, <-results
		if !(first == nil && errors.Is(second, commonapi.ErrConflict) || second == nil && errors.Is(first, commonapi.ErrConflict)) {
			t.Fatalf("concurrent consumption: %v, %v", first, second)
		}
		var count int64
		if err = db.Table("system.audit_logs").Where("details::text LIKE ?", "%"+binding.ObjectID+"%").Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("object leaked into audit: %d, %v", count, err)
		}
	})
}
