package engineaccess

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestGrantRevocationRejectsInvalidCommandBeforeDatabase(t *testing.T) {
	service := NewService(NewRepository(nil), nil)
	for _, input := range []RevokeGrantInput{
		{Reason: "missing Grant identity"},
		{RequestID: uuid.New(), Reason: " "},
		{RequestID: uuid.New(), Reason: strings.Repeat("字", 2001)},
		{RequestID: uuid.New(), Reason: "no authenticated actor"},
	} {
		if result, err := service.RevokeGrant(context.Background(), input); result != nil || !errors.Is(err, commonapi.ErrBadRequest) {
			t.Fatalf("invalid input reached database: %+v %v", result, err)
		}
	}
}

func TestGrantRevocationUsesNaturalExpiryNotAcceptanceWindow(t *testing.T) {
	expires := time.Date(2026, 10, 3, 0, 10, 0, 0, time.UTC)
	grant := sourceGrant{ExpiryMode: shared.SharingExpiryAtTime, ExpiresAt: &expires}
	for _, tc := range []struct {
		name string
		now  time.Time
		want error
	}{
		{"after acceptance window", expires.Add(-time.Minute), nil},
		{"just before natural expiry", expires.Add(-time.Nanosecond), nil},
		{"at natural expiry", expires, ErrGrantRevocationExpired},
		{"after natural expiry", expires.Add(time.Nanosecond), ErrGrantRevocationExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkGrantRevocationExpiry(grant, tc.now); !errors.Is(err, tc.want) {
				t.Fatalf("expiry=%v want=%v", err, tc.want)
			}
		})
	}
	grant.ExpiryMode, grant.ExpiresAt = shared.SharingExpiryUntilRevoked, nil
	if err := checkGrantRevocationExpiry(grant, expires.Add(100*365*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []sourceGrant{
		{}, {ExpiryMode: shared.SharingExpiryAtTime},
		{ExpiryMode: shared.SharingExpiryUntilRevoked, ExpiresAt: &expires},
	} {
		if err := checkGrantRevocationExpiry(invalid, expires); err == nil || errors.Is(err, ErrGrantRevocationExpired) {
			t.Fatalf("invalid immutable expiry was treated as a valid Grant: %v", err)
		}
	}
}

func TestGrantRevocationExpiryConstraintMapping(t *testing.T) {
	constraint := &pgconn.PgError{Code: "23514", ConstraintName: "engine_access_grant_revocation_expiry"}
	if err := mapError(constraint); !errors.Is(err, ErrGrantRevocationExpired) || !errors.Is(err, commonapi.ErrConflict) {
		t.Fatal(err)
	}
	unknown := &pgconn.PgError{Code: "23514", ConstraintName: "other_constraint"}
	if err := mapError(unknown); err != unknown {
		t.Fatal("unrelated storage error disguised as expiry")
	}
}

func TestSourceGrantDuplicateRelationSignal(t *testing.T) {
	const message = "engine_access_grant_relation_exists"
	for _, v := range []struct {
		code    uint16
		message string
		want    bool
	}{
		{1644, message, true}, {1644, message + "\n[10.0.0.1:2882] [timestamp] [query]", true},
		{1644, message + "\n[other]", false}, {1644, message + "_other", false}, {1062, message, false}, {1644, message + "\nunknown", false},
	} {
		err := &mysql.MySQLError{Number: v.code, Message: v.message}
		if got := mapError(err); errors.Is(got, ErrGrantRelationExists) != v.want || (!v.want && got != err) {
			t.Errorf("signal %d %q: %v", v.code, v.message, got)
		}
	}
}
