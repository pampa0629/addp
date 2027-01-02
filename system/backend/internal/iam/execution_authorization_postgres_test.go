package iam

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/testsupport"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestExecutionAuthorizationServiceAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("set ADDP_SYSTEM_POSTGRES_TEST_DSN to a disposable PostgreSQL 15+ database")
	}
	testsupport.RequireDisposablePostgresDSN(t, dsn)

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`DROP SCHEMA IF EXISTS system CASCADE; DROP SCHEMA IF EXISTS common CASCADE`).Error; err != nil {
		t.Fatalf("reset execution authorization test schema: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := migration.NewRunner(dsn).Run(ctx); err != nil {
		t.Fatalf("apply IAM migrations: %v", err)
	}
	if err := db.Exec(`
		CREATE SCHEMA common
		; CREATE TABLE common.task_executions (
			execution_id uuid PRIMARY KEY,
 execution_authorization_id bigint,
			tenant_id bigint NOT NULL,
			module text NOT NULL,
			task_type text NOT NULL DEFAULT 'query',
			trigger_type text NOT NULL DEFAULT 'manual',
            source text NOT NULL DEFAULT 'develop',
            execution_boundary text NOT NULL DEFAULT 'bounded',
            execution_config jsonb,
 metadata jsonb,
 current_step text,
 source_task_id text,
            started_at timestamptz,
			parent_execution_id uuid,
			status text NOT NULL,
			attempt integer NOT NULL DEFAULT 0,
			lease_owner text,
			lease_token uuid,
			lease_expires_at timestamptz,
			actor_principal_id bigint,
			actor_tenant_membership_id bigint,
			issued_authorization_version bigint
		)
	`).Error; err != nil {
		t.Fatalf("create execution fixture schema: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Exec(`DROP SCHEMA IF EXISTS common CASCADE`).Error; err != nil {
			t.Errorf("clean execution authorization fixture schema: %v", err)
		}
	})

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
	service, err := NewExecutionAuthorizationService(repository)
	if err != nil {
		t.Fatal(err)
	}
	identityService := NewIdentityService(repository, nil)
	membershipService := NewTenantMembershipService(repository, testFixtureDatabaseClock(t, db))
	audit := AuditMetadata{RequestID: stringPointer("execution-authorization-postgres")}
	user := createContextSelectionUser(t, ctx, identityService, "execution-authorization-user", audit)
	tenant := createContextSelectionTenant(t, ctx, membershipService, "execution-authorization", audit)
	membership := establishContextSelectionMembership(t, ctx, membershipService, tenant.ID, user.PrincipalID, audit)
	insertRoleAssignment(t, db, user.PrincipalID, "tenant.data_engineer", "tenant", &tenant.ID, nil, nil, time.Now().UTC().Add(-time.Minute), nil, "manual")

	selection, err := selectionService.BeginContextSelection(ctx, BeginContextSelectionInput{
		PrincipalID: user.PrincipalID,
		Authentication: SessionAuthentication{
			Methods: []string{"password"}, AssuranceLevel: AssuranceLevelAAL1,
			AuthenticatedAt: time.Now().UTC().Add(-time.Minute),
		},
		Audit: audit,
	})
	if err != nil || selection.Session == nil {
		t.Fatalf("issue execution source session: result=%#v error=%v", selection, err)
	}
	tenantEngineID := insertEngineFixture(t, db, tenant.ID, "Tenant Engine", "postgresql", map[string]interface{}{
		"host": "tenant-engine", "port": 5432, "database": "tenant",
	}, false)
	builtinEngineID := insertEngineFixture(t, db, nil, "Builtin Engine", "duckdb", map[string]interface{}{
		"protocol": "http", "host": "builtin-engine", "port": 18100,
	}, true)
	foreignEngineID := insertEngineFixture(t, db, tenant.ID+100, "Foreign Engine", "postgresql", map[string]interface{}{
		"host": "foreign-engine", "port": 5432, "database": "foreign",
	}, false)

	executionID := uuid.New()
	issued, err := service.Issue(ctx, IssueExecutionAuthorizationInput{
		SourceAccessToken: selection.Session.AccessToken,
		Audience:          "develop", ExecutionID: executionID,
		Accesses: executionAccessScopes([]int64{builtinEngineID, tenantEngineID}, "read"), ExpiresIn: 10 * time.Minute, Audit: audit,
	})
	if err != nil {
		logCredentialValidationBoundaries(t, err)
		t.Fatalf("issue execution authorization: %#v", err)
	}
	if issued.ID <= 0 || issued.TenantID != tenant.ID || issued.TenantMembershipID != membership.Membership.ID ||
		len(issued.Accesses) != 2 || issued.Accesses[0].EngineID != tenantEngineID || issued.Accesses[1].EngineID != builtinEngineID {
		t.Fatalf("issued execution authorization = %#v", issued)
	}
	if _, err := service.Issue(ctx, IssueExecutionAuthorizationInput{
		SourceAccessToken: selection.Session.AccessToken,
		Audience:          "develop", ExecutionID: executionID,
		Accesses: executionAccessScopes([]int64{tenantEngineID}, "read"), Audit: audit,
	}); !errors.Is(err, ErrExecutionAuthorizationConflict) {
		t.Fatalf("duplicate execution authorization error = %v", err)
	}
	if _, err := service.Issue(ctx, IssueExecutionAuthorizationInput{
		SourceAccessToken: selection.Session.AccessToken,
		Audience:          "develop", ExecutionID: uuid.New(),
		Accesses: executionAccessScopes([]int64{foreignEngineID}, "read"), Audit: audit,
	}); !errors.Is(err, commonapi.ErrBadRequest) {
		t.Fatalf("cross-tenant engine issue error = %v", err)
	}
	if _, err := service.Issue(ctx, IssueExecutionAuthorizationInput{
		SourceAccessToken: selection.Session.AccessToken,
		Audience:          "develop", ExecutionID: uuid.New(),
		Accesses: executionAccessScopes([]int64{tenantEngineID}, "ddl"), Audit: audit,
	}); !errors.Is(err, ErrExecutionAuthorizationPermissionDenied) {
		t.Fatalf("DDL permission issue error = %v", err)
	}

	var developPrincipalID int64
	if err := db.Raw(`
		SELECT service_principal.id
		FROM system.service_principals service_principal
		WHERE service_principal.name = 'addp-develop'
	`).Scan(&developPrincipalID).Error; err != nil || developPrincipalID <= 0 {
		t.Fatalf("find addp-develop principal: id=%d error=%v", developPrincipalID, err)
	}
	servicePrincipalType := PrincipalTypeServicePrincipal
	tenantContext := ContextTypeTenant
	consumeAudit := AuditMetadata{
		PrincipalID: &developPrincipalID, PrincipalType: &servicePrincipalType,
		ContextType: &tenantContext, TenantID: &tenant.ID,
		RequestID: stringPointer("execution-authorization-consume"),
	}
	authorized, err := service.AuthorizeEngineAccess(ctx, AuthorizeExecutionEngineAccessInput{
		AuthorizationID: issued.ID, ExecutionID: executionID, EngineID: tenantEngineID,
		RequiredEffects: []string{"read"}, ServicePrincipalID: developPrincipalID,
		ServiceClientID: "addp-develop", TenantID: tenant.ID, Audit: consumeAudit,
	})
	if err != nil || authorized.EngineID != tenantEngineID {
		t.Fatalf("authorize execution engine access: result=%#v error=%v", authorized, err)
	}

	testExecutionSubjectRoles(t, ctx, db, issued, consumeAudit, selection.Session.AccessToken)
	testDevelopQueryReadObservation(t, ctx, db, issued, tenantEngineID, selection.Session.AccessToken)

	parentExecutionID := uuid.New()
	childExecutionID := uuid.New()
	if err := db.Exec(`
		INSERT INTO common.task_executions (
			execution_id, tenant_id, module, task_type, status, attempt, lease_owner, lease_token, lease_expires_at, actor_principal_id,
			actor_tenant_membership_id, issued_authorization_version
		) VALUES (?, ?, 'orchestrator', 'orchestration', 'running', 1, 'orch-worker', gen_random_uuid(), statement_timestamp() + interval '1 minute', ?, ?, ?)
	`, parentExecutionID, tenant.ID, issued.ActorPrincipalID, issued.TenantMembershipID,
		issued.IssuedAuthorizationVersion).Error; err != nil {
		t.Fatalf("create parent execution provenance: %v", err)
	}
	if err := db.Exec(`
		INSERT INTO common.task_executions (
			execution_id, tenant_id, module, parent_execution_id, status,
			actor_principal_id, actor_tenant_membership_id, issued_authorization_version
		) VALUES (?, ?, 'develop', ?, 'pending', ?, ?, ?)
	`, childExecutionID, tenant.ID, parentExecutionID,
		issued.ActorPrincipalID, issued.TenantMembershipID, issued.IssuedAuthorizationVersion).Error; err != nil {
		t.Fatalf("create child execution provenance: %v", err)
	}
	issuedFromExecution, err := service.IssueFromExecution(ctx, IssueExecutionAuthorizationFromExecutionInput{
		ParentExecutionID: parentExecutionID, Audience: "develop", ExecutionID: childExecutionID,
		Accesses: executionAccessScopes([]int64{tenantEngineID}, "read"), ExpiresIn: 10 * time.Minute,
		ServicePrincipalID: developPrincipalID, ServiceClientID: "addp-develop",
		TenantID: tenant.ID, Audit: consumeAudit,
	})
	if err != nil || issuedFromExecution.ActorPrincipalID != issued.ActorPrincipalID ||
		issuedFromExecution.TenantMembershipID != issued.TenantMembershipID ||
		issuedFromExecution.IssuedAuthorizationVersion != issued.IssuedAuthorizationVersion {
		t.Fatalf("issue authorization from parent execution: result=%#v error=%v", issuedFromExecution, err)
	}

	var transferPrincipalID int64
	if err := db.Raw(`
		SELECT service_principal.id
		FROM system.service_principals service_principal
		WHERE service_principal.name = 'addp-transfer'
	`).Scan(&transferPrincipalID).Error; err != nil || transferPrincipalID <= 0 {
		t.Fatalf("find addp-transfer principal: id=%d error=%v", transferPrincipalID, err)
	}
	transferExecutionID := uuid.New()
	transferLeaseToken := uuid.New()
	if err := db.Exec(`
		INSERT INTO common.task_executions (
			execution_id, tenant_id, module, task_type, source, parent_execution_id, status, attempt, lease_token, lease_expires_at,
			actor_principal_id, actor_tenant_membership_id, issued_authorization_version
		) VALUES (?, ?, 'transfer', 'sync', 'orchestrator', ?, 'running', 2, ?, NOW() + INTERVAL '5 minutes', ?, ?, ?)
	`, transferExecutionID, tenant.ID, parentExecutionID, transferLeaseToken,
		issued.ActorPrincipalID, issued.TenantMembershipID, issued.IssuedAuthorizationVersion).Error; err != nil {
		t.Fatalf("create leased Transfer execution provenance: %v", err)
	}
	dispatch, err := executiontest.BindTransferFixture(db, parentExecutionID.String(), transferExecutionID.String(), int(tenant.ID))
	if err != nil {
		t.Fatal(err)
	}
	transferAudit := consumeAudit
	transferAudit.PrincipalID = &transferPrincipalID
	issueTransfer := IssueExecutionAuthorizationFromExecutionInput{
		ParentExecutionID: parentExecutionID, Audience: commonExecution.AudienceTransfer,
		ExecutionID: transferExecutionID, Attempt: 2, LeaseToken: transferLeaseToken,
		Accesses: []ExecutionEngineAccessScope{
			{EngineID: tenantEngineID, Effects: []string{"read"}},
			{EngineID: builtinEngineID, Effects: []string{"write"}},
		}, ExpiresIn: 10 * time.Minute,
		ServicePrincipalID: transferPrincipalID, ServiceClientID: "addp-transfer",
		TenantID: tenant.ID, Audit: transferAudit,
	}
	setParentDeadline := func(t *testing.T, deadline time.Time) {
		t.Helper()
		if err := db.Exec("UPDATE common.task_executions SET lease_expires_at=? WHERE execution_id=?", deadline, parentExecutionID).Error; err != nil {
			t.Fatal(err)
		}
	}
	clock := testFixtureDatabaseClock(t, db)
	t.Run("parent expires during remote check", func(t *testing.T) {
		defer func() { setParentDeadline(t, clock().Add(time.Minute)) }()
		in := issueTransfer
		checked := false
		in.TransferCheck = func(context.Context, uuid.UUID, int, uuid.UUID, int64, []ExecutionEngineAccessScope) (bool, error) {
			checked = true
			setParentDeadline(t, clock().Add(-time.Second))
			return false, nil
		}
		got, err := service.IssueFromExecution(ctx, in)
		if !checked || got != nil || !errors.Is(err, ErrExecutionAuthorizationUnavailable) {
			t.Fatal("parent expiry during remote check did not prevent issue", err)
		}
		var n int64
		if err := db.Model(&ExecutionAuthorization{}).Where("execution_id=?", transferExecutionID).Count(&n).Error; err != nil || n != 0 {
			t.Fatal("unexpected issuance", n, err)
		}
		if err := db.Table("system.audit_logs").Where("event_name = ? AND details->>'execution_id' = ?", "iam.execution_authorization.issued_from_execution", transferExecutionID.String()).Count(&n).Error; err != nil || n != 0 {
			t.Fatal("success audit survived declined issuance", n, err)
		}
	})
	issuedFromLease, err := service.IssueFromExecution(ctx, issueTransfer)
	if err != nil || issuedFromLease == nil || issuedFromLease.Audience != commonExecution.AudienceTransfer {
		t.Fatalf("issue authorization from current Transfer lease: result=%#v error=%v", issuedFromLease, err)
	}
	accessTransfer := AuthorizeExecutionEngineAccessInput{
		AuthorizationID: issuedFromLease.ID, ExecutionID: transferExecutionID, EngineID: builtinEngineID,
		RequiredEffects: []string{"write"}, ServicePrincipalID: transferPrincipalID,
		ServiceClientID: "addp-transfer", TenantID: tenant.ID, Audit: transferAudit,
	}
	if err := db.Exec("UPDATE common.task_executions SET execution_authorization_id=? WHERE execution_id=?", issuedFromLease.ID, transferExecutionID).Error; err != nil {
		t.Fatal(err)
	}
	rolesTransfer := ResolveExecutionSubjectRolesInput{AuthorizationID: issuedFromLease.ID, ExecutionID: transferExecutionID, Attempt: 2, LeaseToken: transferLeaseToken, ServicePrincipalID: transferPrincipalID, ServiceClientID: "addp-transfer", TenantID: tenant.ID, Audit: transferAudit}
	t.Run("Transfer parent lease bounds access and roles", func(t *testing.T) {
		deadline := clock().Add(40 * time.Second).Truncate(time.Microsecond)
		setParentDeadline(t, deadline)
		got, err := service.AuthorizeEngineAccess(ctx, accessTransfer)
		if err != nil || got == nil || !got.ExpiresAt.Equal(deadline) || !issuedFromLease.ExpiresAt.After(deadline) {
			t.Fatal("parent deadline not applied to access", err)
		}
		roles, err := service.ResolveSubjectRoles(ctx, rolesTransfer)
		if err != nil || roles == nil || !roles.ExpiresAt.Equal(deadline) {
			t.Fatal("roles not clipped to parent lease", err)
		}
		renewed := deadline.Add(time.Minute)
		setParentDeadline(t, renewed)
		roles, err = service.ResolveSubjectRoles(ctx, rolesTransfer)
		if err != nil || roles == nil || !roles.ExpiresAt.Equal(renewed) {
			t.Fatal("parent renewal lost", err)
		}
	})
	t.Run("parent and child must agree on the trigger", func(t *testing.T) {
		tx := db.Begin()
		defer tx.Rollback()
		repo := NewRepository(tx)
		if err := tx.Exec("UPDATE common.task_executions SET trigger_type='scheduled' WHERE execution_id=?", parentExecutionID).Error; err != nil {
			t.Fatal(err)
		}
		if got, err := repo.GetExecutionAuthorizationProvenance(ctx, parentExecutionID, transferExecutionID, commonExecution.AudienceTransfer, 2, transferLeaseToken); got != nil || !errors.Is(err, commonapi.ErrNotFound) {
			t.Fatal("trigger mismatch accepted", err)
		}
		if err := tx.Exec("UPDATE common.task_executions SET trigger_type='scheduled' WHERE execution_id=?", transferExecutionID).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := repo.GetExecutionAuthorizationProvenance(ctx, parentExecutionID, transferExecutionID, commonExecution.AudienceTransfer, 2, transferLeaseToken); !errors.Is(err, commonapi.ErrNotFound) {
			t.Fatal("changed trigger without matching dispatch accepted", err)
		}
		scheduled := *dispatch
		scheduled.Trigger = "scheduled"
		if err := tx.Table("common.task_executions").Where("execution_id=?", parentExecutionID).Update("metadata", executiontest.TransferStep(&scheduled, "dispatching", "")).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := repo.GetExecutionAuthorizationProvenance(ctx, parentExecutionID, transferExecutionID, commonExecution.AudienceTransfer, 2, transferLeaseToken); err != nil {
			t.Fatal("matching scheduled triggers rejected", err)
		}
	})
	for _, tc := range []struct {
		name   string
		id     uuid.UUID
		fields map[string]any
	}{
		{"previous parent attempt", parentExecutionID, map[string]any{"attempt": 2}},
		{"previous step", parentExecutionID, map[string]any{"current_step": "other"}},
		{"step terminal", parentExecutionID, map[string]any{"metadata": executiontest.TransferStep(dispatch, "terminal", "")}},
		{"different receipt", parentExecutionID, map[string]any{"metadata": executiontest.TransferStep(dispatch, "waiting", uuid.NewString())}},
		{"missing dispatch", parentExecutionID, map[string]any{"metadata": nil}},
		{"changed task", transferExecutionID, map[string]any{"source_task_id": "43"}},
		{"changed config", transferExecutionID, map[string]any{"execution_config": `{"target":"other"}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := db.Begin()
			defer tx.Rollback()
			if err := tx.Table("common.task_executions").Where("execution_id=?", tc.id).Updates(tc.fields).Error; err != nil {
				t.Fatal(err)
			}
			repo := NewRepository(tx)
			if got, err := repo.GetExecutionAuthorizationProvenance(ctx, parentExecutionID, transferExecutionID, commonExecution.AudienceTransfer, 2, transferLeaseToken); got != nil || !errors.Is(err, commonapi.ErrNotFound) {
				t.Fatal("invalid dispatch admitted", err)
			}
			grant, err := repo.GetExecutionAuthorization(ctx, issuedFromLease.ID)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := repo.ExecutionAuthorizationLeaseCurrent(ctx, grant); ok || err != nil {
				t.Fatal("stale lease", ok, err)
			}
		})
	}
	t.Run("missing parent token blocks a live child", func(t *testing.T) {
		tx := db.Begin()
		defer tx.Rollback()
		if err := tx.Exec("UPDATE common.task_executions SET lease_token=NULL WHERE execution_id=?", parentExecutionID).Error; err != nil {
			t.Fatal(err)
		}
		if got, err := NewRepository(tx).GetExecutionAuthorizationProvenance(ctx, parentExecutionID, transferExecutionID, commonExecution.AudienceTransfer, 2, transferLeaseToken); got != nil || !errors.Is(err, commonapi.ErrNotFound) {
			t.Fatal("parent without a lease token accepted", err)
		}
	})
	t.Run("expired running parent cannot reauthorize", func(t *testing.T) {
		defer func() { setParentDeadline(t, clock().Add(time.Minute)) }()
		setParentDeadline(t, clock().Add(-time.Second))
		if got, err := service.AuthorizeEngineAccess(ctx, accessTransfer); got != nil || !errors.Is(err, ErrExecutionAuthorizationUnavailable) {
			t.Error("expired parent permitted engine access", err)
		}
		if got, err := service.ResolveSubjectRoles(ctx, rolesTransfer); got != nil || !errors.Is(err, ErrExecutionAuthorizationUnavailable) {
			t.Error("expired parent permitted role resolution", err)
		}
		if got, err := service.IssueFromExecution(ctx, issueTransfer); got != nil || !errors.Is(err, ErrExecutionAuthorizationUnavailable) {
			t.Error("expired parent permitted issuance", err)
		}
	})
	t.Run("parent lease expires while waiting for the row lock", func(t *testing.T) {
		defer func() { setParentDeadline(t, clock().Add(time.Minute)) }()
		waitCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		setParentDeadline(t, clock().Add(2*time.Second))
		hold := db.WithContext(waitCtx).Begin()
		defer hold.Rollback()
		var pid int
		if err := hold.Raw("SELECT pg_backend_pid() FROM common.task_executions WHERE execution_id=? FOR UPDATE", parentExecutionID).Row().Scan(&pid); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := repository.GetExecutionAuthorizationProvenance(waitCtx, parentExecutionID, transferExecutionID, commonExecution.AudienceTransfer, 2, transferLeaseToken)
			done <- err
		}()
		for {
			var blocked, live bool
			if err := hold.Raw(`SELECT EXISTS (SELECT FROM pg_locks WHERE NOT granted AND ?=ANY(pg_blocking_pids(pid))),
 lease_expires_at>clock_timestamp() FROM common.task_executions WHERE execution_id=?`, pid, parentExecutionID).Row().Scan(&blocked, &live); err != nil {
				t.Fatal(err)
			}
			if !live {
				t.Fatal("no lock wait observed before expiry")
			}
			if blocked {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := hold.Exec("SELECT pg_sleep(greatest(0,extract(epoch FROM lease_expires_at-clock_timestamp()))) FROM common.task_executions WHERE execution_id=?", parentExecutionID).Error; err != nil {
			t.Fatal(err)
		}
		if err := hold.Rollback().Error; err != nil {
			t.Fatal(err)
		}
		if err := <-done; !errors.Is(err, commonapi.ErrNotFound) {
			t.Fatal("lease accepted after lock wait", err)
		}
	})
	t.Run("parent identity changed after issue", func(t *testing.T) {
		setVersion := func(v int64) {
			if err := db.Exec("UPDATE common.task_executions SET issued_authorization_version=? WHERE execution_id=?", v, parentExecutionID).Error; err != nil {
				t.Fatal(err)
			}
		}
		setVersion(issued.IssuedAuthorizationVersion + 1)
		defer setVersion(issued.IssuedAuthorizationVersion)
		if got, err := service.AuthorizeEngineAccess(ctx, AuthorizeExecutionEngineAccessInput{
			AuthorizationID: issuedFromLease.ID, ExecutionID: transferExecutionID, EngineID: builtinEngineID,
			RequiredEffects: []string{"write"}, ServicePrincipalID: transferPrincipalID,
			ServiceClientID: "addp-transfer", TenantID: tenant.ID, Audit: transferAudit,
		}); got != nil || !errors.Is(err, ErrExecutionAuthorizationUnavailable) {
			t.Fatal("changed parent accepted", err)
		}
	})
	for name, input := range map[string]AuthorizeExecutionEngineAccessInput{
		"source write expansion": {
			AuthorizationID: issuedFromLease.ID, ExecutionID: transferExecutionID, EngineID: tenantEngineID,
			RequiredEffects: []string{"write"}, ServicePrincipalID: transferPrincipalID,
			ServiceClientID: "addp-transfer", TenantID: tenant.ID, Audit: transferAudit,
		},
		"target read expansion": {
			AuthorizationID: issuedFromLease.ID, ExecutionID: transferExecutionID, EngineID: builtinEngineID,
			RequiredEffects: []string{"read"}, ServicePrincipalID: transferPrincipalID,
			ServiceClientID: "addp-transfer", TenantID: tenant.ID, Audit: transferAudit,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, accessErr := service.AuthorizeEngineAccess(ctx, input); !errors.Is(accessErr, ErrExecutionAuthorizationPermissionDenied) {
				t.Fatalf("error=%v, want permission denied", accessErr)
			}
		})
	}
	for name, attemptToken := range map[string]struct {
		attempt int
		token   uuid.UUID
	}{
		"wrong attempt": {attempt: 1, token: transferLeaseToken},
		"wrong token":   {attempt: 2, token: uuid.New()},
	} {
		t.Run(name, func(t *testing.T) {
			if _, issueErr := service.IssueFromExecution(ctx, IssueExecutionAuthorizationFromExecutionInput{
				ParentExecutionID: parentExecutionID, Audience: commonExecution.AudienceTransfer,
				ExecutionID: transferExecutionID, Attempt: attemptToken.attempt, LeaseToken: attemptToken.token,
				Accesses: executionAccessScopes([]int64{tenantEngineID}, "read"), ExpiresIn: time.Minute,
				ServicePrincipalID: transferPrincipalID, ServiceClientID: "addp-transfer",
				TenantID: tenant.ID, Audit: transferAudit,
			}); !errors.Is(issueErr, ErrExecutionAuthorizationUnavailable) {
				t.Fatalf("error=%v, want unavailable", issueErr)
			}
		})
	}
	transferLeaseToken3 := uuid.New()
	if err := db.Exec(`
		UPDATE common.task_executions
		SET attempt = 3, lease_token = ?, lease_expires_at = NOW() + INTERVAL '5 minutes'
		WHERE execution_id = ?
	`, transferLeaseToken3, transferExecutionID).Error; err != nil {
		t.Fatalf("advance Transfer execution attempt: %v", err)
	}
	issuedFromLease3, err := service.IssueFromExecution(ctx, IssueExecutionAuthorizationFromExecutionInput{
		ParentExecutionID: parentExecutionID, Audience: commonExecution.AudienceTransfer,
		ExecutionID: transferExecutionID, Attempt: 3, LeaseToken: transferLeaseToken3,
		Accesses: []ExecutionEngineAccessScope{
			{EngineID: tenantEngineID, Effects: []string{"read"}},
			{EngineID: builtinEngineID, Effects: []string{"write"}},
		}, ExpiresIn: 10 * time.Minute,
		ServicePrincipalID: transferPrincipalID, ServiceClientID: "addp-transfer",
		TenantID: tenant.ID, Audit: transferAudit,
	})
	if err != nil || issuedFromLease3 == nil || issuedFromLease3.ID == issuedFromLease.ID {
		t.Fatalf("issue new authorization for next Transfer attempt: result=%#v error=%v", issuedFromLease3, err)
	}
	if _, err := service.AuthorizeEngineAccess(ctx, AuthorizeExecutionEngineAccessInput{
		AuthorizationID: issuedFromLease.ID, ExecutionID: transferExecutionID, EngineID: tenantEngineID,
		RequiredEffects: []string{"read"}, ServicePrincipalID: transferPrincipalID,
		ServiceClientID: "addp-transfer", TenantID: tenant.ID, Audit: transferAudit,
	}); !errors.Is(err, ErrExecutionAuthorizationUnavailable) {
		t.Fatalf("stale Transfer attempt authorization error=%v, want unavailable", err)
	}
	if _, err := service.AuthorizeEngineAccess(ctx, AuthorizeExecutionEngineAccessInput{
		AuthorizationID: issuedFromLease3.ID, ExecutionID: transferExecutionID, EngineID: tenantEngineID,
		RequiredEffects: []string{"read"}, ServicePrincipalID: transferPrincipalID,
		ServiceClientID: "addp-transfer", TenantID: tenant.ID, Audit: transferAudit,
	}); err != nil {
		t.Fatalf("consume next Transfer attempt authorization: %v", err)
	}
	if err := db.Exec(`
		UPDATE common.task_executions SET lease_expires_at = NOW() - INTERVAL '1 second'
		WHERE execution_id = ?
	`, transferExecutionID).Error; err != nil {
		t.Fatalf("expire Transfer execution lease: %v", err)
	}
	if _, issueErr := service.IssueFromExecution(ctx, IssueExecutionAuthorizationFromExecutionInput{
		ParentExecutionID: parentExecutionID, Audience: commonExecution.AudienceTransfer,
		ExecutionID: transferExecutionID, Attempt: 3, LeaseToken: transferLeaseToken3,
		Accesses: executionAccessScopes([]int64{tenantEngineID}, "read"), ExpiresIn: time.Minute,
		ServicePrincipalID: transferPrincipalID, ServiceClientID: "addp-transfer",
		TenantID: tenant.ID, Audit: transferAudit,
	}); !errors.Is(issueErr, ErrExecutionAuthorizationUnavailable) {
		t.Fatalf("expired lease error=%v, want unavailable", issueErr)
	}
	for name, input := range map[string]AuthorizeExecutionEngineAccessInput{
		"wrong client": {
			AuthorizationID: issued.ID, ExecutionID: executionID, EngineID: tenantEngineID,
			RequiredEffects: []string{"read"}, ServicePrincipalID: developPrincipalID,
			ServiceClientID: "addp-meta", TenantID: tenant.ID, Audit: consumeAudit,
		},
		"effect expansion": {
			AuthorizationID: issued.ID, ExecutionID: executionID, EngineID: tenantEngineID,
			RequiredEffects: []string{"write"}, ServicePrincipalID: developPrincipalID,
			ServiceClientID: "addp-develop", TenantID: tenant.ID, Audit: consumeAudit,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := service.AuthorizeEngineAccess(ctx, input); !errors.Is(err, ErrExecutionAuthorizationPermissionDenied) {
				t.Fatalf("error = %v, want permission denied", err)
			}
		})
	}

	concurrentExecutionID := uuid.New()
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, issueErr := service.Issue(ctx, IssueExecutionAuthorizationInput{
				SourceAccessToken: selection.Session.AccessToken,
				Audience:          "develop", ExecutionID: concurrentExecutionID,
				Accesses: executionAccessScopes([]int64{tenantEngineID}, "read"), Audit: audit,
			})
			results <- issueErr
		}()
	}
	wait.Wait()
	close(results)
	succeeded, conflicted := 0, 0
	for issueErr := range results {
		switch {
		case issueErr == nil:
			succeeded++
		case errors.Is(issueErr, ErrExecutionAuthorizationConflict):
			conflicted++
		default:
			t.Fatalf("concurrent issue error = %v", issueErr)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("concurrent issue results succeeded=%d conflicted=%d", succeeded, conflicted)
	}

	var source AccessToken
	if err := db.Where("token_hash = ?", hashOpaqueToken(selection.Session.AccessToken)).Take(&source).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&AccessToken{}).Where("id = ?", source.ID).Update("revoked_at", time.Now().UTC()).Error; err != nil {
		t.Fatalf("revoke source access token: %v", err)
	}
	var authorizationAfterSourceRevocation ExecutionAuthorization
	if err := db.First(&authorizationAfterSourceRevocation, issued.ID).Error; err != nil ||
		authorizationAfterSourceRevocation.RevokedAt != nil || authorizationAfterSourceRevocation.RevokedReason != nil {
		t.Fatalf("execution authorization changed with source token revocation: authorization=%#v error=%v", authorizationAfterSourceRevocation, err)
	}
	if _, err := service.AuthorizeEngineAccess(ctx, AuthorizeExecutionEngineAccessInput{
		AuthorizationID: issued.ID, ExecutionID: executionID, EngineID: tenantEngineID,
		RequiredEffects: []string{"read"}, ServicePrincipalID: developPrincipalID,
		ServiceClientID: "addp-develop", TenantID: tenant.ID, Audit: consumeAudit,
	}); err != nil {
		t.Fatalf("source-token-independent execution authorization consume error = %v", err)
	}

	var issuedAuditCount, consumedAuditCount, leakedSecretCount int64
	if err := db.Table("system.audit_logs").Where("event_name = ?", "iam.execution_authorization.issued").Count(&issuedAuditCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("system.audit_logs").Where("event_name = ?", "iam.execution_authorization.consumed").Count(&consumedAuditCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("system.audit_logs").
		Where("event_name LIKE ? AND details::text LIKE ?", "iam.execution_authorization.%", "%addp_at_%").
		Count(&leakedSecretCount).Error; err != nil {
		t.Fatal(err)
	}
	if issuedAuditCount != 2 || consumedAuditCount != 4 || leakedSecretCount != 0 {
		t.Fatalf("audit issued=%d consumed=%d leaked=%d", issuedAuditCount, consumedAuditCount, leakedSecretCount)
	}
}

func executionAccessScopes(engineIDs []int64, effects ...string) []ExecutionEngineAccessScope {
	accesses := make([]ExecutionEngineAccessScope, 0, len(engineIDs))
	for _, engineID := range engineIDs {
		accesses = append(accesses, ExecutionEngineAccessScope{EngineID: engineID, Effects: append([]string(nil), effects...)})
	}
	return accesses
}
