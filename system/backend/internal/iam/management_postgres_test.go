package iam

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/testsupport"
	passwordutils "github.com/addp/system/pkg/utils"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestIAMManagementServicesAgainstPostgres(t *testing.T) {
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
		t.Fatalf("reset IAM management test schema: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := migration.NewRunner(dsn).Run(ctx); err != nil {
		t.Fatalf("apply IAM migrations: %v", err)
	}

	repository := NewRepository(db)
	currentTime := time.Now().UTC().Truncate(time.Microsecond)
	now := func() time.Time { return currentTime }
	identityService := NewIdentityService(repository, testDatabaseTime(now))
	userService := NewPlatformUserService(repository, identityService, now)
	tenantService := NewPlatformTenantService(repository, now)
	membershipService := NewTenantMembershipService(repository, now)
	auditService := NewAuditQueryService(repository)
	privilegedChangeService := NewAdministratorChangeService(repository)
	platformContext := ContextTypePlatform
	platformAudit := AuditMetadata{ContextType: &platformContext, RequestID: stringPointer("iam-management-platform")}

	createdUser, err := userService.Create(ctx, CreateManagedLocalUserInput{
		Username: "managed-user", Password: "managed-password", DisplayName: "Managed User", Audit: platformAudit,
	})
	if err != nil {
		t.Fatalf("create managed user: %v", err)
	}
	if createdUser.Status != PrincipalStatusActive || createdUser.Username == nil || *createdUser.Username != "managed-user" {
		t.Fatalf("created managed user = %#v", createdUser)
	}
	users, total, err := userService.List(ctx, 1, 20, "Managed", nil)
	if err != nil || total != 1 || len(users) != 1 {
		t.Fatalf("managed user list = %#v total=%d err=%v", users, total, err)
	}
	email := "managed@example.com"
	updatedUser, err := userService.Update(ctx, UpdateManagedUserInput{
		UserID: createdUser.ID, DisplayName: "Managed User Updated", PrimaryEmail: &email, Audit: platformAudit,
	})
	if err != nil || updatedUser.PrimaryEmail == nil || *updatedUser.PrimaryEmail != email {
		t.Fatalf("updated managed user = %#v err=%v", updatedUser, err)
	}

	currentTime = currentTime.Add(time.Second)
	passwordReset, err := userService.ResetLocalAccountPassword(ctx, ResetManagedLocalAccountPasswordInput{
		UserID: createdUser.ID, NewPassword: "managed-password-reset", Reason: "user lost password",
		Audit: platformAudit,
	})
	if err != nil || passwordReset.RevokedFamilyCount != 0 ||
		passwordReset.AuthorizationVersion <= createdUser.AuthorizationVersion {
		t.Fatalf("managed local account password reset = %#v err=%v", passwordReset, err)
	}
	loginAudit := AuditMetadata{RequestID: stringPointer("managed-user-password-login")}
	if _, err := identityService.AuthenticateLocalAccount(ctx, "managed-user", "managed-password", loginAudit); err == nil {
		t.Fatal("old password authenticated after managed reset")
	}
	if _, err := identityService.AuthenticateLocalAccount(ctx, "managed-user", "managed-password-reset", loginAudit); err != nil {
		t.Fatalf("new password did not authenticate after managed reset: %v", err)
	}
	t.Run("concurrent suspension leaves no usable login", func(t *testing.T) {
		concurrentUser, err := userService.Create(ctx, CreateManagedLocalUserInput{
			Username: "concurrent-disabled", Password: "concurrent-password", DisplayName: "Concurrent Disabled", Audit: platformAudit,
		})
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		results := make(chan error, 17)
		var wait sync.WaitGroup
		for i := 0; i < 16; i++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				_, loginErr := identityService.AuthenticateLocalAccount(ctx, "concurrent-disabled", "concurrent-password", loginAudit)
				results <- loginErr
			}()
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			_, suspendErr := userService.Suspend(ctx, ChangeManagedUserStatusInput{
				UserID: concurrentUser.ID, Reason: "concurrent security disable", Audit: platformAudit,
			})
			results <- suspendErr
		}()
		close(start)
		wait.Wait()
		close(results)
		for resultErr := range results {
			if resultErr != nil && !errors.Is(resultErr, commonapi.ErrUnauthorized) {
				t.Fatalf("concurrent operation returned %v", resultErr)
			}
		}
		if _, err := identityService.AuthenticateLocalAccount(ctx, "concurrent-disabled", "concurrent-password", loginAudit); !errors.Is(err, commonapi.ErrUnauthorized) {
			t.Fatalf("disabled account authenticated = %v", err)
		}
	})
	assertIAMServiceAuditCount(t, db, "iam.local_account.password_reset", AuditResultSucceeded, 1)

	createManagementMFACredential(t, ctx, repository, createdUser.ID)
	projectedWithMFA, err := userService.Get(ctx, createdUser.ID)
	if err != nil || !projectedWithMFA.TOTPEnrolled {
		t.Fatalf("managed user MFA projection = %#v err=%v", projectedWithMFA, err)
	}
	currentTime = currentTime.Add(time.Second)
	mfaReset, err := userService.ResetMFACredential(ctx, ResetManagedMFACredentialInput{
		UserID: createdUser.ID, Reason: "user lost authenticator", Audit: platformAudit,
	})
	if err != nil || mfaReset.RevokedFamilyCount != 0 ||
		mfaReset.AuthorizationVersion <= passwordReset.AuthorizationVersion {
		t.Fatalf("managed MFA credential reset = %#v err=%v", mfaReset, err)
	}
	if active, err := repository.HasActiveMFACredential(ctx, createdUser.ID); err != nil || active {
		t.Fatalf("active MFA after reset = %t err=%v", active, err)
	}
	if _, err := userService.ResetMFACredential(ctx, ResetManagedMFACredentialInput{
		UserID: createdUser.ID, Reason: "duplicate reset", Audit: platformAudit,
	}); !errors.Is(err, ErrMFAResetNotAvailable) {
		t.Fatalf("duplicate MFA reset error = %v", err)
	}
	if _, err := identityService.AuthenticateLocalAccount(ctx, "managed-user", "managed-password-reset", loginAudit); err != nil {
		t.Fatalf("MFA reset changed local password: %v", err)
	}
	assertIAMServiceAuditCount(t, db, "iam.mfa.credential_reset", AuditResultSucceeded, 1)

	rollbackUser, err := userService.Create(ctx, CreateManagedLocalUserInput{
		Username: "password-rollback", Password: "password-before-rollback",
		DisplayName: "Password Rollback", Audit: platformAudit,
	})
	if err != nil {
		t.Fatalf("create password rollback user: %v", err)
	}
	invalidAudit := platformAudit
	invalidTenantID := int64(999999)
	invalidAudit.TenantID = &invalidTenantID
	if _, err := userService.ResetLocalAccountPassword(ctx, ResetManagedLocalAccountPasswordInput{
		UserID: rollbackUser.ID, NewPassword: "password-after-rollback", Reason: "force audit failure",
		Audit: invalidAudit,
	}); err == nil {
		t.Fatal("password reset with invalid audit metadata unexpectedly succeeded")
	}
	rollbackAccount, err := repository.GetLocalAccountByUserID(ctx, rollbackUser.ID)
	if err != nil {
		t.Fatalf("read rollback local account: %v", err)
	}
	if !passwordutils.CheckPassword("password-before-rollback", rollbackAccount.PasswordHash) ||
		passwordutils.CheckPassword("password-after-rollback", rollbackAccount.PasswordHash) {
		t.Fatal("password reset was not rolled back with rejected audit")
	}
	createManagementMFACredential(t, ctx, repository, rollbackUser.ID)
	if _, err := userService.ResetMFACredential(ctx, ResetManagedMFACredentialInput{
		UserID: rollbackUser.ID, Reason: "force audit failure", Audit: invalidAudit,
	}); err == nil {
		t.Fatal("MFA reset with invalid audit metadata unexpectedly succeeded")
	}
	if active, err := repository.HasActiveMFACredential(ctx, rollbackUser.ID); err != nil || !active {
		t.Fatalf("MFA reset was not rolled back: active=%t err=%v", active, err)
	}

	currentTime = currentTime.Add(time.Second)
	suspendedUser, err := userService.Suspend(ctx, ChangeManagedUserStatusInput{
		UserID: createdUser.ID, Reason: "security review", Audit: platformAudit,
	})
	if err != nil || suspendedUser.User.Status != PrincipalStatusSuspended {
		t.Fatalf("suspended managed user = %#v err=%v", suspendedUser, err)
	}
	currentTime = currentTime.Add(time.Second)
	reactivatedUser, err := userService.Reactivate(ctx, ChangeManagedUserStatusInput{
		UserID: createdUser.ID, Reason: "review completed", Audit: platformAudit,
	})
	if err != nil || reactivatedUser.User.Status != PrincipalStatusActive {
		t.Fatalf("reactivated managed user = %#v err=%v", reactivatedUser, err)
	}

	target := createGovernedManagementUser(t, ctx, identityService, "audit-target", "platform.audit_administrator", platformAudit, db)
	requester := createGovernedManagementUser(t, ctx, identityService, "security-requester", "platform.security_administrator", platformAudit, db)
	reviewer := createGovernedManagementUser(t, ctx, identityService, "system-reviewer", "platform.system_administrator", platformAudit, db)
	// These fixtures use PostgreSQL now() for assignment validity. Password
	// hashing (especially under -race) can outlive the earlier simulated clock.
	// Align the injected service clock with the just-committed DB facts instead
	// of treating an already active platform assignment as scheduled.
	currentTime, err = repository.CurrentDatabaseTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	requesterAudit := platformAudit
	requesterType := PrincipalTypeUser
	requesterAudit.PrincipalID = &requester.PrincipalID
	requesterAudit.PrincipalType = &requesterType
	reviewerAudit := platformAudit
	reviewerAudit.PrincipalID = &reviewer.PrincipalID
	reviewerAudit.PrincipalType = &requesterType
	governedTarget, err := userService.Get(ctx, target.PrincipalID)
	if err != nil || !governedTarget.HasEffectivePlatformRole {
		t.Fatalf("governed target projection = %#v err=%v", governedTarget, err)
	}
	if _, err := userService.ResetLocalAccountPassword(ctx, ResetManagedLocalAccountPasswordInput{
		UserID: target.PrincipalID, NewPassword: "forbidden-platform-reset", Reason: "must be governed",
		Audit: requesterAudit,
	}); err == nil {
		t.Fatal("platform role holder password reset unexpectedly succeeded")
	}
	createManagementMFACredential(t, ctx, repository, target.PrincipalID)
	if _, err := userService.ResetMFACredential(ctx, ResetManagedMFACredentialInput{
		UserID: target.PrincipalID, Reason: "must use administrator recovery", Audit: requesterAudit,
	}); err == nil {
		t.Fatal("platform role holder MFA reset unexpectedly succeeded")
	}
	if active, err := repository.HasActiveMFACredential(ctx, target.PrincipalID); err != nil || !active {
		t.Fatalf("platform role holder MFA changed: active=%t err=%v", active, err)
	}
	targetAccount, err := repository.GetLocalAccountByUserID(ctx, target.PrincipalID)
	if err != nil || !passwordutils.CheckPassword("governed-password", targetAccount.PasswordHash) {
		t.Fatalf("platform role holder password changed: account=%#v err=%v", targetAccount, err)
	}
	membershipUser, err := userService.Create(ctx, CreateManagedLocalUserInput{
		Username: "membership-user", Password: "membership-password", DisplayName: "Membership User", Audit: platformAudit,
	})
	if err != nil {
		t.Fatalf("create membership lifecycle user: %v", err)
	}

	currentTime = currentTime.Add(time.Second)
	suspendRequest, err := privilegedChangeService.Create(ctx, CreateAdministratorChangeInput{
		ChangeType: PrivilegedChangePlatformIdentitySuspend, TargetPrincipalID: target.PrincipalID,
		Reason: "governed suspension", RequestedByPrincipalID: requester.PrincipalID, Audit: requesterAudit,
	})
	if err != nil {
		t.Fatalf("create governed suspension request: %v", err)
	}
	currentTime = currentTime.Add(time.Second)
	suspendRequest, err = privilegedChangeService.Approve(ctx, ReviewAdministratorChangeInput{
		RequestID: suspendRequest.ID, Version: suspendRequest.Version, ReviewerPrincipalID: reviewer.PrincipalID,
		Reason: "approved by separate administrator", Audit: reviewerAudit,
	})
	if err != nil || suspendRequest.Status != PrivilegedChangeStatusApplied {
		t.Fatalf("approved suspension request = %#v err=%v", suspendRequest, err)
	}
	currentTime = currentTime.Add(time.Second)
	governedSuspension, err := userService.Get(ctx, target.PrincipalID)
	if err != nil || governedSuspension.Status != PrincipalStatusSuspended {
		t.Fatalf("approval did not suspend target: %v", err)
	}
	appliedSuspend, err := privilegedChangeService.Get(ctx, suspendRequest.ID)
	if err != nil || appliedSuspend.Status != PrivilegedChangeStatusApplied {
		t.Fatalf("applied suspension request = %#v err=%v", appliedSuspend, err)
	}

	currentTime = currentTime.Add(time.Second)
	reactivateRequest, err := privilegedChangeService.Create(ctx, CreateAdministratorChangeInput{
		ChangeType: PrivilegedChangePlatformIdentityReactivate, TargetPrincipalID: target.PrincipalID,
		Reason: "governed reactivation", RequestedByPrincipalID: requester.PrincipalID, Audit: requesterAudit,
	})
	if err != nil {
		t.Fatalf("create governed reactivation request: %v", err)
	}
	currentTime = currentTime.Add(time.Second)
	reactivateRequest, err = privilegedChangeService.Approve(ctx, ReviewAdministratorChangeInput{
		RequestID: reactivateRequest.ID, Version: reactivateRequest.Version, ReviewerPrincipalID: reviewer.PrincipalID,
		Reason: "approved reactivation", Audit: reviewerAudit,
	})
	if err != nil || reactivateRequest.Status != PrivilegedChangeStatusApplied {
		t.Fatalf("approved reactivation request = %#v err=%v", reactivateRequest, err)
	}
	currentTime = currentTime.Add(time.Second)
	governedReactivation, err := userService.Get(ctx, target.PrincipalID)
	if err != nil || governedReactivation.Status != PrincipalStatusActive {
		t.Fatalf("approval did not restore target: %v", err)
	}
	appliedReactivate, err := privilegedChangeService.Get(ctx, reactivateRequest.ID)
	if err != nil || appliedReactivate.Status != PrivilegedChangeStatusApplied {
		t.Fatalf("applied reactivation request = %#v err=%v", appliedReactivate, err)
	}

	tenant, err := tenantService.Create(ctx, CreateTenantInput{
		Code: "management-test", Name: "Management Test", Description: "IAM management",
		InitialAdministratorPrincipalID: createdUser.ID, ActorPrincipalID: reviewer.PrincipalID, Audit: platformAudit,
	})
	if err != nil {
		t.Fatalf("create managed tenant: %v", err)
	}
	currentTime = currentTime.Add(time.Second)
	tenantContext := ContextTypeTenant
	tenantAudit := AuditMetadata{
		ContextType: &tenantContext, TenantID: &tenant.ID, PrincipalID: &createdUser.ID,
		PrincipalType: &requesterType, RequestID: stringPointer("iam-management-tenant"),
	}
	membership, err := membershipService.EstablishMembership(ctx, EstablishTenantMembershipInput{
		TenantID: tenant.ID, PrincipalID: membershipUser.ID, SourceType: TenantMembershipSourceManual,
		CreatedByPrincipalID: &createdUser.ID, Audit: tenantAudit,
	})
	if err != nil {
		t.Fatalf("establish managed membership: %v", err)
	}
	memberships, membershipTotal, err := membershipService.ListManagedMemberships(
		ctx, tenant.ID, TenantMembershipFilter{Search: "Membership", PrincipalType: &requesterType}, 1, 20,
	)
	if err != nil || membershipTotal != 1 || len(memberships) != 1 || memberships[0].ID != membership.Membership.ID {
		t.Fatalf("managed membership list = %#v total=%d err=%v", memberships, membershipTotal, err)
	}
	servicePrincipalType := PrincipalTypeServicePrincipal
	serviceMemberships, serviceMembershipTotal, err := membershipService.ListManagedMemberships(
		ctx, tenant.ID, TenantMembershipFilter{PrincipalType: &servicePrincipalType}, 1, 100,
	)
	if err != nil || serviceMembershipTotal == 0 || len(serviceMemberships) == 0 {
		t.Fatalf("managed service memberships = %#v total=%d err=%v", serviceMemberships, serviceMembershipTotal, err)
	}
	for _, managedMembership := range serviceMemberships {
		if managedMembership.PrincipalType != PrincipalTypeServicePrincipal {
			t.Fatalf("managed service membership principal type = %q", managedMembership.PrincipalType)
		}
	}
	expiresAt := currentTime.Add(24 * time.Hour)
	if _, err := membershipService.UpdateManagedMembership(ctx, UpdateTenantMembershipInput{
		TenantID: tenant.ID, MembershipID: membership.Membership.ID, ExpiresAt: &expiresAt, Audit: tenantAudit,
	}); err != nil {
		t.Fatalf("update managed membership: %v", err)
	}
	currentTime = currentTime.Add(time.Second)
	if _, err := membershipService.SuspendMembership(ctx, ChangeTenantMembershipInput{
		TenantID: tenant.ID, PrincipalID: membershipUser.ID, Reason: "temporary leave", Audit: tenantAudit,
	}); err != nil {
		t.Fatalf("suspend managed membership: %v", err)
	}
	currentTime = currentTime.Add(time.Second)
	if _, err := membershipService.RestoreMembership(ctx, ChangeTenantMembershipInput{
		TenantID: tenant.ID, PrincipalID: membershipUser.ID, ExpiresAt: &expiresAt,
		Reason: "returned", Audit: tenantAudit,
	}); err != nil {
		t.Fatalf("restore managed membership: %v", err)
	}
	currentTime = currentTime.Add(time.Second)
	if _, err := membershipService.EndMembership(ctx, ChangeTenantMembershipInput{
		TenantID: tenant.ID, PrincipalID: membershipUser.ID, Reason: "membership completed", Audit: tenantAudit,
	}); err != nil {
		t.Fatalf("close managed membership: %v", err)
	}

	currentTime = currentTime.Add(time.Second)
	if _, err := tenantService.Suspend(ctx, ChangeTenantStatusInput{
		TenantID: tenant.ID, Reason: "maintenance", Audit: platformAudit,
	}); err != nil {
		t.Fatalf("suspend managed tenant: %v", err)
	}
	currentTime = currentTime.Add(time.Second)
	if _, err := tenantService.Restore(ctx, ChangeTenantStatusInput{
		TenantID: tenant.ID, Reason: "maintenance completed", Audit: platformAudit,
	}); err != nil {
		t.Fatalf("restore managed tenant: %v", err)
	}
	currentTime = currentTime.Add(time.Second)
	closedTenant, err := tenantService.Close(ctx, ChangeTenantStatusInput{
		TenantID: tenant.ID, Reason: "tenant retired", Audit: platformAudit,
	})
	if err != nil || closedTenant.Tenant.Status != TenantStatusClosed {
		t.Fatalf("closed managed tenant = %#v err=%v", closedTenant, err)
	}

	allLogs, allTotal, err := auditService.List(ctx, AuditQuery{}, 1, 100)
	if err != nil || allTotal == 0 || len(allLogs) == 0 {
		t.Fatalf("platform audit list total=%d logs=%d err=%v", allTotal, len(allLogs), err)
	}
	tenantLogs, tenantTotal, err := auditService.List(ctx, AuditQuery{TenantID: &tenant.ID}, 1, 100)
	if err != nil || tenantTotal < 4 || len(tenantLogs) != int(tenantTotal) {
		t.Fatalf("tenant audit list total=%d logs=%d err=%v", tenantTotal, len(tenantLogs), err)
	}
	for _, auditLog := range tenantLogs {
		if auditLog.TenantID == nil || *auditLog.TenantID != tenant.ID {
			t.Fatalf("tenant audit escaped scope: %#v", auditLog)
		}
	}
	userTenantLogs, userTenantTotal, err := auditService.List(ctx, AuditQuery{
		TenantID: &tenant.ID, PrincipalType: &requesterType,
	}, 1, 100)
	if err != nil || userTenantTotal == 0 || len(userTenantLogs) != int(userTenantTotal) {
		t.Fatalf("user tenant audit list total=%d logs=%d err=%v", userTenantTotal, len(userTenantLogs), err)
	}
	for _, auditLog := range userTenantLogs {
		if auditLog.PrincipalType == nil || *auditLog.PrincipalType != PrincipalTypeUser {
			t.Fatalf("tenant audit principal type escaped filter: %#v", auditLog)
		}
	}
	var entityLog *AuditLog
	for index := range tenantLogs {
		if tenantLogs[index].EntityType != nil && tenantLogs[index].EntityID != nil {
			entityLog = &tenantLogs[index]
			break
		}
	}
	if entityLog == nil {
		t.Fatal("tenant audit list has no entity-bound event")
	}
	entityLogs, entityTotal, err := auditService.List(ctx, AuditQuery{
		TenantID: &tenant.ID, EntityType: *entityLog.EntityType, EntityID: *entityLog.EntityID,
	}, 1, 100)
	if err != nil || entityTotal == 0 || len(entityLogs) != int(entityTotal) {
		t.Fatalf("entity audit list total=%d logs=%d err=%v", entityTotal, len(entityLogs), err)
	}
	for _, auditLog := range entityLogs {
		if auditLog.EntityType == nil || *auditLog.EntityType != *entityLog.EntityType ||
			auditLog.EntityID == nil || *auditLog.EntityID != *entityLog.EntityID {
			t.Fatalf("entity audit filter escaped scope: %#v", auditLog)
		}
	}
	summary, err := auditService.Summary(ctx, AuditQuery{TenantID: &tenant.ID})
	if err != nil || summary.Total != tenantTotal {
		t.Fatalf("tenant audit summary = %#v err=%v", summary, err)
	}
	var exportedTenantLogs []AuditLog
	exportBatchCount := 0
	exportedTotal, err := auditService.Export(ctx, AuditQuery{TenantID: &tenant.ID}, 2, func(batch []AuditLog) error {
		exportBatchCount++
		if len(batch) > 2 {
			t.Fatalf("tenant audit export batch size = %d, want at most 2", len(batch))
		}
		exportedTenantLogs = append(exportedTenantLogs, batch...)
		return nil
	})
	if err != nil || exportedTotal != tenantTotal || int64(len(exportedTenantLogs)) != tenantTotal || exportBatchCount < 2 {
		t.Fatalf("tenant audit export total=%d logs=%d batches=%d want=%d err=%v", exportedTotal, len(exportedTenantLogs), exportBatchCount, tenantTotal, err)
	}
	for index := 1; index < len(exportedTenantLogs); index++ {
		previous := exportedTenantLogs[index-1]
		current := exportedTenantLogs[index]
		if current.CreatedAt.After(previous.CreatedAt) ||
			(current.CreatedAt.Equal(previous.CreatedAt) && current.ID >= previous.ID) {
			t.Fatalf("tenant audit export order escaped stable descending order at %d: previous=%#v current=%#v", index, previous, current)
		}
	}
	t.Run("security_lock_across_tenants", func(t *testing.T) {
		checkUserSecurityLock(t, ctx, db, repository, requester.PrincipalID, reviewer.PrincipalID, target.PrincipalID)
	})
}

func checkUserSecurityLock(t *testing.T, ctx context.Context, db *gorm.DB, repo *Repository, securityID, systemID, auditID int64) {
	t.Helper()
	identity := NewIdentityService(repo, nil)
	users := NewPlatformUserService(repo, identity, nil)
	members := NewTenantMembershipService(repo, nil)
	tokens, err := NewTokenFamilyService(repo, BrowserSessionConfig{ResourceTicketOwners: []string{"manager"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := NewContextSelectionService(repo, tokens)
	if err != nil {
		t.Fatal(err)
	}
	audit := AuditMetadata{RequestID: stringPointer("security-lock-test")}
	auth := SessionAuthentication{Methods: []string{"password", "totp"}, AssuranceLevel: AssuranceLevelAAL2, AuthenticatedAt: time.Now().UTC().Add(-time.Minute)}
	issueAdmin := func(id int64) string {
		t.Helper()
		session, err := selection.BeginContextSelection(ctx, BeginContextSelectionInput{PrincipalID: id, Authentication: auth, Audit: audit})
		if err != nil || session.Session == nil {
			t.Fatalf("administrator session: %v", err)
		}
		return session.Session.AccessToken
	}
	security := issueAdmin(securityID)
	user := createContextSelectionUser(t, ctx, identity, "lock-subject", audit)
	id := user.PrincipalID
	var memberships []int64
	for _, code := range []string{"lock-alpha", "lock-beta"} {
		tenant := createContextSelectionTenant(t, ctx, members, code, audit)
		member := establishContextSelectionMembership(t, ctx, members, tenant.ID, id, audit)
		memberships = append(memberships, member.Membership.ID)
	}
	var sessions []*IssuedBrowserSession
	for _, member := range memberships {
		challenge := beginMultiContextSelection(t, ctx, selection, id, auth, audit)
		session, err := selection.ConsumeContextSelection(ctx, ConsumeContextSelectionInput{
			SelectionTicket: challenge.Challenge.SelectionTicket, Choice: ContextSelectionChoice{Type: ContextTypeTenant, TenantMembershipID: &member}, Audit: audit})
		if err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, session)
	}
	pending := beginMultiContextSelection(t, ctx, selection, id, auth, audit).Challenge.SelectionTicket
	login := func(password string) (*AuthenticatedLocalUser, error) {
		return identity.AuthenticateLocalAccount(ctx, "lock-subject", password, audit)
	}
	const password = "context-selection-password"
	proof, err := login(password)
	if err != nil {
		t.Fatal(err)
	}
	mfa, err := NewMFAService(repo, createManagementMFACredential(t, ctx, repo, id), MFAServiceConfig{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	challenge, err := mfa.BeginChallenge(ctx, proof, audit)
	if err != nil {
		t.Fatal(err)
	}
	checkChallenge := func(consumed bool) {
		t.Helper()
		stored, err := repo.GetMFAChallengeByHash(ctx, hashOpaqueToken(challenge.ChallengeToken))
		if err != nil || (stored.ConsumedAt != nil) != consumed {
			t.Fatalf("MFA challenge should be consumed=%t: %v", consumed, err)
		}
	}
	read := func() ManagedUser {
		t.Helper()
		u, err := users.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return *u
	}
	initial := read()
	request := ChangeUserSecurityLockInput{AccessToken: security, UserID: id, ExpectedVersion: initial.AuthorizationVersion, Locked: true, Reason: "incident review", Audit: audit}
	denied := func(input ChangeUserSecurityLockInput, want error) {
		t.Helper()
		if result, err := users.ChangeSecurityLock(ctx, input); result != nil || !errors.Is(err, want) {
			t.Fatalf("unexpected security decision: %v", err)
		}
	}
	for _, token := range []string{issueAdmin(systemID), issueAdmin(auditID), sessions[0].AccessToken} {
		other := request
		other.AccessToken = token
		denied(other, commonapi.ErrForbidden)
	}
	for _, admin := range []int64{securityID, systemID, auditID} {
		protected := request
		protected.UserID = admin
		denied(protected, commonapi.ErrForbidden)
	}
	blank := request
	blank.Reason = "  "
	denied(blank, commonapi.ErrBadRequest)
	if err := db.Exec(`CREATE FUNCTION system.reject_security_lock_audit() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN IF NEW.event_name='iam.user.security_locked' THEN RAISE EXCEPTION 'security lock audit failed'; END IF; RETURN NEW; END $$;
        CREATE TRIGGER security_lock_failure BEFORE INSERT ON system.audit_logs FOR EACH ROW EXECUTE FUNCTION system.reject_security_lock_audit()`).Error; err != nil {
		t.Fatal(err)
	}
	result, failure := users.ChangeSecurityLock(ctx, request)
	if err := db.Exec("DROP TRIGGER security_lock_failure ON system.audit_logs; DROP FUNCTION system.reject_security_lock_audit()").Error; err != nil {
		t.Fatal(err)
	}
	if failure == nil || result != nil || read().SecurityLocked || read().AuthorizationVersion != initial.AuthorizationVersion {
		t.Fatal("rejected audit changed user")
	}
	assertContextSelectionTicketConsumed(t, db, pending, false)
	checkChallenge(false)
	for _, s := range sessions {
		if _, err := resolveFirstPartyAccessTokenSnapshot(ctx, repo, s.AccessToken); err != nil {
			t.Fatalf("session revoked on rollback: %v", err)
		}
	}
	race := make(chan error, 2)
	for range 2 {
		go func() {
			changed, err := users.ChangeSecurityLock(ctx, request)
			if err == nil && (changed == nil || changed.RevokedFamilyCount != 2 || !changed.User.SecurityLocked) {
				err = errors.New("incorrect lock result")
			}
			race <- err
		}()
	}
	first, second := <-race, <-race
	if !(first == nil && errors.Is(second, commonapi.ErrConflict) || second == nil && errors.Is(first, commonapi.ErrConflict)) {
		t.Fatalf("concurrent lock: %v, %v", first, second)
	}
	locked := read()
	if !locked.SecurityLocked || locked.Status != PrincipalStatusActive || locked.AuthorizationVersion != initial.AuthorizationVersion+1 {
		t.Fatal("lock did not change exactly once")
	}
	assertContextSelectionTicketConsumed(t, db, pending, true)
	checkChallenge(true)
	if _, err := login(password); !errors.Is(err, commonapi.ErrUnauthorized) {
		t.Fatalf("locked login: %v", err)
	}
	for _, s := range sessions {
		if _, err := resolveFirstPartyAccessTokenSnapshot(ctx, repo, s.AccessToken); err == nil {
			t.Fatal("active access after lock")
		}
		if _, err := resolveResourceAccessTicketSnapshot(ctx, repo, s.ResourceAccessTickets["manager"]); err == nil {
			t.Fatal("active resource ticket after lock")
		}
	}
	if _, err := users.ResetLocalAccountPassword(ctx, ResetManagedLocalAccountPasswordInput{UserID: id, NewPassword: "security-reset-password", Reason: "incident", Audit: audit}); err != nil || !read().SecurityLocked {
		t.Fatalf("password reset changed lock: %v", err)
	}
	if _, err := users.ResetMFACredential(ctx, ResetManagedMFACredentialInput{UserID: id, Reason: "incident", Audit: audit}); err != nil || !read().SecurityLocked {
		t.Fatalf("MFA reset changed lock: %v", err)
	}
	request.Locked = false
	request.ExpectedVersion = locked.AuthorizationVersion
	denied(request, commonapi.ErrConflict)
	lifecycle := ChangeManagedUserStatusInput{UserID: id, Reason: "leave", Audit: audit}
	if _, err := users.Suspend(ctx, lifecycle); err != nil {
		t.Fatal(err)
	}
	if _, err := users.Reactivate(ctx, lifecycle); err != nil || !read().SecurityLocked {
		t.Fatalf("reactivation changed lock: %v", err)
	}
	if _, err := users.Suspend(ctx, lifecycle); err != nil {
		t.Fatal(err)
	}
	suspended := read()
	request.ExpectedVersion = suspended.AuthorizationVersion
	unlocked, err := users.ChangeSecurityLock(ctx, request)
	if err != nil || unlocked.User.SecurityLocked || unlocked.User.Status != PrincipalStatusSuspended || unlocked.User.AuthorizationVersion != suspended.AuthorizationVersion+1 {
		t.Fatalf("unlock altered suspension: %v", err)
	}
	if _, err := login("security-reset-password"); err == nil {
		t.Fatal("unlock bypassed suspension")
	}
	if _, err := users.Reactivate(ctx, lifecycle); err != nil {
		t.Fatal(err)
	}
	if _, err := selection.BeginContextSelection(ctx, BeginContextSelectionInput{PrincipalID: id, authenticatedVersion: proof.AuthorizationVersion, Authentication: auth, Audit: audit}); err == nil {
		t.Fatal("stale login survived unlock")
	}
	for _, s := range sessions {
		if _, err := tokens.RotateBrowserRefreshToken(ctx, RotateBrowserRefreshTokenInput{RefreshToken: s.RefreshToken, Audit: audit}); err == nil {
			t.Fatal("old session restored")
		}
	}
	fresh, err := login("security-reset-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := selection.BeginContextSelection(ctx, BeginContextSelectionInput{PrincipalID: id, authenticatedVersion: fresh.AuthorizationVersion, Authentication: auth, Audit: audit}); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"iam.user.security_locked", "iam.user.security_unlocked"} {
		assertIAMServiceAuditCount(t, db, event, AuditResultSucceeded, 1)
	}
	t.Log("security administrator only; failed audit rolled back; two tenant sessions revoked once; suspension preserved and stale proofs refused")
}

func createGovernedManagementUser(
	t *testing.T,
	ctx context.Context,
	identityService *IdentityService,
	username string,
	roleKey string,
	audit AuditMetadata,
	db *gorm.DB,
) *CreatedLocalUser {
	t.Helper()
	created, err := identityService.CreateLocalUser(ctx, CreateLocalUserInput{
		Username: username, Password: "governed-password", DisplayName: username, Audit: audit,
	})
	if err != nil {
		t.Fatalf("create governed user %s: %v", username, err)
	}
	if err := db.Exec(`
		INSERT INTO system.role_assignments (
			principal_id, role_id, scope_type, status, valid_from, source_type,
			created_by_principal_id, grant_reason
		)
		SELECT ?, role.id, 'platform', 'active', now(), 'bootstrap', NULL, 'management integration test'
		FROM system.roles role
		WHERE role.tenant_id IS NULL AND role.role_key = ?
	`, created.PrincipalID, roleKey).Error; err != nil {
		t.Fatalf("assign governed role %s: %v", roleKey, err)
	}
	return created
}

func createManagementMFACredential(
	t *testing.T,
	ctx context.Context,
	repository *Repository,
	userID int64,
) *MFACredentialCipher {
	t.Helper()
	cipher, err := NewMFACredentialCipher([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("create management MFA cipher: %v", err)
	}
	ciphertext, nonce, keyVersion, err := cipher.EncryptTOTPSecret(userID, "JBSWY3DPEHPK3PXP")
	if err != nil {
		t.Fatalf("encrypt management MFA credential: %v", err)
	}
	if err := repository.CreateMFACredential(ctx, &MFACredential{
		UserID: userID, Method: "totp", Status: MFACredentialStatusActive,
		SecretCiphertext: ciphertext, SecretNonce: nonce, KeyVersion: keyVersion,
	}); err != nil {
		t.Fatalf("create management MFA credential: %v", err)
	}
	return cipher
}
