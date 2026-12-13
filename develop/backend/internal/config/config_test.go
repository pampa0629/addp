package config

import (
	"testing"
	"time"
)

func TestLoadDefaultsServerAddrToDevelopStandardPort(t *testing.T) {
	t.Setenv("DEVELOP_BACKEND_PORT", "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ServerAddr != ":8185" {
		t.Fatalf("expected develop server addr :8185, got %s", cfg.ServerAddr)
	}
}

func TestLoadDefaultsDevelopServiceURLToStandardPort(t *testing.T) {
	t.Setenv("DEVELOP_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DevelopServiceURL != "http://localhost:8185" {
		t.Fatalf("expected develop service URL http://localhost:8185, got %s", cfg.DevelopServiceURL)
	}
}

func TestLoadQuerySupervisorLeaseDefaults(t *testing.T) {
	t.Setenv("DEVELOP_EXECUTION_LEASE_SECONDS", "")
	t.Setenv("DEVELOP_EXECUTION_HEARTBEAT_SECONDS", "")
	t.Setenv("DEVELOP_EXECUTION_CLAIM_INTERVAL_SECONDS", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ExecutionLeaseDuration != 120*time.Second || cfg.ExecutionHeartbeatInterval != 30*time.Second || cfg.ExecutionClaimInterval != time.Second {
		t.Fatalf("unexpected lease config: %#v", cfg)
	}
}

func TestInvalidEncryptionKeyReturnsError(t *testing.T) {
	for _, key := range []string{"not-base64", "YWJj"} {
		t.Setenv("ENCRYPTION_KEY", key)
		if _, err := Load(); err == nil {
			t.Fatal("invalid encryption key accepted")
		}
	}
}
