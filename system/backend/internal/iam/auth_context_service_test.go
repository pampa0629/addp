package iam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestCredentialValidationCapturesOriginalTimeEvidence(t *testing.T) {
	now := time.Date(2026, time.October, 2, 12, 0, 0, 123456000, time.UTC)
	for _, test := range []struct {
		condition string
		modify    func(*SessionCredentialAuthSnapshot)
	}{
		{"credential_created_after_database", func(s *SessionCredentialAuthSnapshot) { s.CredentialCreatedAt = now.Add(time.Nanosecond) }},
		{"family_authenticated_after_database", func(s *SessionCredentialAuthSnapshot) { s.FamilyAuthenticatedAt = now.Add(time.Nanosecond) }},
		{"credential_exceeds_family", func(s *SessionCredentialAuthSnapshot) { s.CredentialExpiresAt = s.FamilyExpiresAt.Add(time.Nanosecond) }},
		{"step_up_exceeds_family", func(s *SessionCredentialAuthSnapshot) {
			expiry := s.FamilyExpiresAt.Add(time.Nanosecond)
			s.FamilyStepUpExpiresAt = &expiry
		}},
		{"platform_context_invalid", func(s *SessionCredentialAuthSnapshot) { s.FamilyAssuranceLevel = AssuranceLevelAAL1 }},
		{"tenant_membership_binding_invalid", func(s *SessionCredentialAuthSnapshot) { s.FamilyContextType = ContextTypeTenant }},
		{"context_type_invalid", func(s *SessionCredentialAuthSnapshot) { s.FamilyContextType = ContextType("invalid") }},
	} {
		t.Run(test.condition, func(t *testing.T) {
			snapshot := &SessionCredentialAuthSnapshot{
				CredentialCreatedAt: now.Add(-time.Minute), CredentialExpiresAt: now.Add(time.Minute),
				FamilyContextType: ContextTypePlatform, FamilyAuthenticatedAt: now.Add(-time.Minute),
				FamilyExpiresAt: now.Add(2 * time.Minute), FamilyAssuranceLevel: AssuranceLevelAAL2,
				PrincipalType: PrincipalTypeUser, PrincipalStatus: PrincipalStatusActive, DatabaseTime: now,
			}
			test.modify(snapshot)
			original := *snapshot
			err := validateSessionCredentialSnapshot(snapshot)
			var validation *CredentialValidationError
			if !errors.As(fmt.Errorf("wrapped: %w", err), &validation) || validation.Reason != CredentialInvalidContext || validation.diagnostic == nil {
				t.Fatalf("validation must preserve original evidence: %v", err)
			}
			// A later read or mutation must not replace the failed snapshot's times.
			snapshot.DatabaseTime = now.Add(time.Hour)
			snapshot.CredentialCreatedAt = now.Add(time.Hour)
			snapshot.FamilyAuthenticatedAt = now.Add(time.Hour)
			snapshot.CredentialExpiresAt = now.Add(time.Hour)
			snapshot.FamilyExpiresAt = now.Add(time.Hour)
			if snapshot.FamilyStepUpExpiresAt != nil {
				*snapshot.FamilyStepUpExpiresAt = now.Add(time.Hour)
			}
			d := validation.diagnostic
			if d.condition != test.condition || !d.databaseTime.Equal(original.DatabaseTime) ||
				!d.credentialCreatedAt.Equal(original.CredentialCreatedAt) || !d.familyAuthenticatedAt.Equal(original.FamilyAuthenticatedAt) ||
				!d.credentialExpiresAt.Equal(original.CredentialExpiresAt) || !d.familyExpiresAt.Equal(original.FamilyExpiresAt) {
				t.Fatalf("original evidence was replaced: %#v", d)
			}
			if test.condition == "step_up_exceeds_family" && !d.stepUpExpiresAt.Equal(now.Add(2*time.Minute+time.Nanosecond)) {
				t.Fatalf("step-up expiry aliases source snapshot: %v", d.stepUpExpiresAt)
			}
			body, marshalErr := json.Marshal(validation)
			if marshalErr != nil || string(body) != `{"Reason":"context_invalid"}` || validation.Error() != commonapi.ErrUnauthorized.Error() || !errors.Is(validation, commonapi.ErrUnauthorized) {
				t.Fatalf("diagnostics changed public error semantics: body=%s error=%v", body, marshalErr)
			}
		})
	}
}

func TestValidateSessionCredentialSnapshotPlatformAssuranceByPrincipalType(t *testing.T) {
	now := time.Date(2026, time.July, 28, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name          string
		principalType PrincipalType
		assurance     AssuranceLevel
		wantValid     bool
	}{
		{name: "user aal2", principalType: PrincipalTypeUser, assurance: AssuranceLevelAAL2, wantValid: true},
		{name: "user aal3", principalType: PrincipalTypeUser, assurance: AssuranceLevelAAL3, wantValid: true},
		{name: "user not applicable", principalType: PrincipalTypeUser, assurance: AssuranceLevelNotApplicable},
		{name: "service principal not applicable", principalType: PrincipalTypeServicePrincipal, assurance: AssuranceLevelNotApplicable, wantValid: true},
		{name: "service principal aal2", principalType: PrincipalTypeServicePrincipal, assurance: AssuranceLevelAAL2},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			snapshot := &SessionCredentialAuthSnapshot{
				CredentialExpiresAt:           now.Add(time.Minute),
				CredentialCreatedAt:           now.Add(-time.Minute),
				FamilyContextType:             ContextTypePlatform,
				FamilyAuthorizationVersion:    3,
				FamilyAssuranceLevel:          test.assurance,
				FamilyAuthenticatedAt:         now.Add(-time.Minute),
				FamilyExpiresAt:               now.Add(time.Minute),
				PrincipalType:                 test.principalType,
				PrincipalStatus:               PrincipalStatusActive,
				PrincipalAuthorizationVersion: 3,
				DatabaseTime:                  now,
			}

			err := validateSessionCredentialSnapshot(snapshot)
			if test.wantValid && err != nil {
				t.Fatalf("validate platform snapshot: %v", err)
			}
			var validationError *CredentialValidationError
			if !test.wantValid && (!errors.As(err, &validationError) || validationError.Reason != CredentialInvalidContext) {
				t.Fatalf("validate platform snapshot error = %v, want %s", err, CredentialInvalidContext)
			}
		})
	}
}

func TestSecurityLockRejectsCurrentSessionRegardlessOfLifecycle(t *testing.T) {
	now := time.Now()
	snapshot := &SessionCredentialAuthSnapshot{CredentialExpiresAt: now.Add(time.Minute), FamilyExpiresAt: now.Add(time.Hour),
		FamilyContextType: ContextTypePlatform, FamilyAssuranceLevel: AssuranceLevelAAL2, DatabaseTime: now,
		PrincipalType: PrincipalTypeUser, PrincipalStatus: PrincipalStatusActive, PrincipalAuthorizationVersion: 1, FamilyAuthorizationVersion: 1}
	if err := validateSessionCredentialSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.SecurityLocked = true
	var invalid *CredentialValidationError
	if !errors.As(validateSessionCredentialSnapshot(snapshot), &invalid) || invalid.Reason != CredentialInvalidPrincipalInactive {
		t.Fatal("security lock not enforced")
	}
	for _, status := range []PrincipalStatus{PrincipalStatusActive, PrincipalStatusSuspended, PrincipalStatusDeactivated} {
		p := Principal{Status: status, SecurityLocked: true}
		if p.CanAuthenticate() {
			t.Fatal("locked principal admitted")
		}
		p.SecurityLocked = false
		if p.CanAuthenticate() != (status == PrincipalStatusActive) {
			t.Fatal("unlock changed lifecycle eligibility")
		}
	}
}

func TestBuildRoleAssignmentsUsesAuthContextCanonicalOrder(t *testing.T) {
	validFrom := time.Date(2026, time.July, 27, 12, 0, 0, 0, time.UTC)
	tenantID := int64(1)
	rows := []RoleAssignmentPermissionProjection{
		{
			AssignmentID: 2, RoleKey: "tenant.role_assignment", ScopeType: "tenant", TenantID: &tenantID,
			SourceType: "manual", ValidFrom: validFrom, PermissionKey: "iam.tenant_role_assignment.read",
		},
		{
			AssignmentID: 1, RoleKey: "tenant.role", ScopeType: "tenant", TenantID: &tenantID,
			SourceType: "manual", ValidFrom: validFrom, PermissionKey: "iam.tenant_role.update",
		},
		{
			AssignmentID: 1, RoleKey: "tenant.role", ScopeType: "tenant", TenantID: &tenantID,
			SourceType: "manual", ValidFrom: validFrom, PermissionKey: "iam.tenant_role.create",
		},
	}

	assignments, err := buildRoleAssignments(rows)
	if err != nil {
		t.Fatalf("build role assignments: %v", err)
	}
	if len(assignments) != 2 || assignments[0].RoleKey != "tenant.role" || assignments[1].RoleKey != "tenant.role_assignment" {
		t.Fatalf("assignment order = %#v", assignments)
	}
	permissions := assignments[0].Permissions
	if len(permissions) != 2 || permissions[0] != "iam.tenant_role.create" || permissions[1] != "iam.tenant_role.update" {
		t.Fatalf("permission order = %#v", permissions)
	}
}

func TestSnapshotClockSQL(t *testing.T) {
	for _, tc := range []struct {
		dialect gorm.Dialector
		clock   string
	}{
		{mysql.New(mysql.Config{SkipInitializeWithVersion: true}), "CURRENT_TIMESTAMP(6)"},
		{postgres.New(postgres.Config{}), "statement_timestamp()"},
	} {
		t.Run(tc.dialect.Name(), func(t *testing.T) {
			db, err := gorm.Open(tc.dialect, &gorm.Config{DisableAutomaticPing: true, DryRun: true, Logger: logger.Discard})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { pool.Close() })
			var query string
			var args []any
			if err := db.Callback().Row().Before("gorm:row").Register("capture-clock", func(tx *gorm.DB) {
				query = tx.Statement.SQL.String()
				args = tx.Statement.Vars
			}); err != nil {
				t.Fatal(err)
			}
			repo := NewRepository(db)
			for name, read := range map[string]func(context.Context, string) (*SessionCredentialAuthSnapshot, error){
				"access":    repo.GetAccessTokenAuthSnapshot,
				"ticket":    repo.GetResourceAccessTicketAuthSnapshot,
				"delegated": repo.GetDelegatedAccessTokenAuthSnapshot,
			} {
				for _, slow := range []bool{false, true} {
					query = ""
					repo.observeSlowBegin = slow
					_, _ = read(t.Context(), "fixture")
					if strings.Contains(query, "begin_to_snapshot_us") != (slow && tc.dialect.Name() == "postgres") {
						t.Errorf("%s slow=%t unexpected server interval", name, slow)
					}
					if !strings.Contains(query, tc.clock+" AS database_time") {
						t.Errorf("%s slow=%t snapshot missing %s", name, slow, tc.clock)
					}
				}
				repo.observeSlowBegin = false
			}
			at := time.Date(2026, 12, 31, 15, 59, 59, 999999000, time.UTC)
			_, _ = repo.ListEffectiveRoleAssignmentPermissions(t.Context(), 1, PrincipalTypeUser, ContextTypePlatform, nil, nil, at)
			if !strings.Contains(query, "assignment.valid_from <= ") || !strings.Contains(query, "assignment.valid_until IS NULL OR assignment.valid_until > ") ||
				len(args) < 3 || args[1] != at || args[2] != at {
				t.Fatal("role bounds must use the same snapshot time and a half-open interval")
			}
		})
	}
}

func TestSessionCredentialTimeBoundaries(t *testing.T) {
	end := time.Date(2027, 1, 1, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	before, after := end.Add(-time.Minute), end.Add(time.Minute)
	id := int64(1)
	member, tenant := TenantMembershipStatusActive, TenantStatusActive
	// An expired family rejects even a token with a later recorded expiry.
	err := validateSessionCredentialSnapshot(&SessionCredentialAuthSnapshot{DatabaseTime: end.UTC(), CredentialExpiresAt: after, FamilyExpiresAt: end})
	var familyErr *CredentialValidationError
	if !errors.As(err, &familyErr) || familyErr.Reason != CredentialInvalidFamilyExpired {
		t.Fatalf("family at expiry: %#v", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*SessionCredentialAuthSnapshot)
		reason CredentialInvalidReason
	}{
		{"token", func(s *SessionCredentialAuthSnapshot) { s.CredentialExpiresAt = end }, CredentialInvalidTokenExpired},
		{"membership", func(s *SessionCredentialAuthSnapshot) { s.TenantMembershipExpiresAt = &end }, CredentialInvalidMembershipInactive},
		{"join", func(s *SessionCredentialAuthSnapshot) { s.TenantMembershipJoinedAt = &end }, CredentialInvalidMembershipInactive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, delta := range []time.Duration{-time.Microsecond, 0, time.Microsecond} {
				s := &SessionCredentialAuthSnapshot{
					DatabaseTime: end.UTC().Add(delta), CredentialCreatedAt: before, CredentialExpiresAt: after,
					FamilyAuthenticatedAt: before, FamilyExpiresAt: after.Add(time.Minute), FamilyContextType: ContextTypeTenant,
					PrincipalStatus: PrincipalStatusActive, FamilyTenantMembershipID: &id, TenantMembershipID: &id,
					TenantID: &id, TenantMembershipStatus: &member, TenantStatus: &tenant, TenantMembershipJoinedAt: &before,
				}
				tc.change(s)
				err := validateSessionCredentialSnapshot(s)
				valid := delta < 0
				if tc.name == "join" {
					valid = delta >= 0
				}
				if valid {
					if err != nil {
						t.Fatalf("%s: expected valid, got %v", delta, err)
					}
					continue
				}
				var invalid *CredentialValidationError
				if !errors.As(err, &invalid) || invalid.Reason != tc.reason {
					t.Fatalf("%s: want %s, got %#v", delta, tc.reason, err)
				}
			}
		})
	}
}
