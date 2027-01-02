package privatedb

import (
	"errors"
	"net/url"
	"os"
	"testing"
)

func TestMissingPrivateDSN(t *testing.T) {
	if !errors.Is(WithLogin(t.Context(), "", nil), ErrLogin) {
		t.Fatal("missing DSN must not use a default connection")
	}
}

func TestRejectNonKnowledgeLogin(t *testing.T) {
	dsn := os.Getenv("KNOWLEDGE_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated Knowledge test database")
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Port() == "" || u.RawQuery != "sslmode=disable" ||
		(u.Path != "/addp_test" && u.Path != "/addp_knowledge_disposable") ||
		(u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") || u.User.Username() == "addp_knowledge" {
		t.Fatal("expected the local PostgreSQL test login")
	}
	if !errors.Is(WithLogin(t.Context(), dsn, nil), ErrLogin) {
		t.Fatal("non-Knowledge login was not rejected before running the command")
	}
}
