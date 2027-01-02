package main

import (
	"errors"
	"testing"

	"github.com/addp/knowledge/executor/internal/privatedb"
)

func TestExplicitTenant(t *testing.T) {
	for _, args := range [][]string{nil, {""}, {"0"}, {"-1"}, {"01"}, {"+1"}, {"7 "}, {"1", "2"}, {"9999999999999999999999999"}} {
		if _, err := tenantID(args); err == nil {
			t.Fatal("invalid tenant accepted")
		}
	}
	if id, err := tenantID([]string{"7"}); err != nil || id != 7 {
		t.Fatal("valid tenant rejected")
	}
	t.Setenv("KNOWLEDGE_DSN", "")
	if !errors.Is(run(t.Context(), []string{"7"}), privatedb.ErrLogin) {
		t.Fatal("missing dedicated login")
	}
}
