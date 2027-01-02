package main

import (
	"errors"
	"testing"

	"github.com/addp/knowledge/executor/internal/privatedb"
)

func TestExplicitTenant(t *testing.T) {
	for _, args := range [][]string{nil, {""}, {"0"}, {"-1"}, {"01"}, {"+1"}, {"7 "}, {"1", "2"}, {"9999999999999999999999999"}} {
		if _, err := parse(args); err == nil {
			t.Fatal("invalid tenant accepted")
		}
	}
	if cmd, err := parse([]string{"7"}); err != nil || cmd != (command{tenant: 7}) {
		t.Fatal("valid tenant rejected")
	}
	t.Setenv("KNOWLEDGE_DSN", "")
	if !errors.Is(run(t.Context(), []string{"7"}), privatedb.ErrLogin) {
		t.Fatal("missing dedicated login")
	}
}

func TestCheckAndTarget(t *testing.T) {
	const target = "1769dc70-88cd-40dd-8c99-544c2a70e48c"
	if cmd, err := parse([]string{"7", target}); err != nil || cmd != (command{tenant: 7, target: target}) {
		t.Fatal("valid target rejected")
	}
	if cmd, err := parse([]string{"--check"}); err != nil || cmd != (command{check: true}) {
		t.Fatal("check must not select a tenant or an execution")
	}
	for _, args := range [][]string{
		{"--check", target}, {"7", "--check"}, {"7", ""}, {"7", target, "8"},
		{"7", "00000000-0000-0000-0000-000000000000"}, {"7", "1769DC70-88CD-40DD-8C99-544C2A70E48C"},
		{"7", "1769dc7088cd40dd8c99544c2a70e48c"}, {"7", "{" + target + "}"},
	} {
		if _, err := parse(args); err == nil {
			t.Fatal("invalid command accepted")
		}
	}
	t.Setenv("KNOWLEDGE_DSN", "")
	for _, args := range [][]string{{"--check"}, {"7", target}} {
		if !errors.Is(run(t.Context(), args), privatedb.ErrLogin) {
			t.Fatal("command bypassed the dedicated login")
		}
	}
}
