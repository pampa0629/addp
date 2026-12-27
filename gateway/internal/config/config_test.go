package config

import (
	"testing"
	"time"
)

func TestLoadGatewayRoutingDefaults(t *testing.T) {
	t.Setenv("SYSTEM_URL", "")
	t.Setenv("MODULE_WATCH_TIMEOUT", "")

	cfg := Load()
	if cfg.SystemServiceURL != "http://localhost:8180" {
		t.Fatalf("system service URL = %q", cfg.SystemServiceURL)
	}
	if cfg.ModuleWatchTimeout != 10*time.Second {
		t.Fatalf("module watch timeout = %s", cfg.ModuleWatchTimeout)
	}
}

func TestLoadGatewayRejectsWatchTimeoutOutsideSystemContract(t *testing.T) {
	t.Setenv("MODULE_WATCH_TIMEOUT", "45s")
	if got := Load().ModuleWatchTimeout; got != 10*time.Second {
		t.Fatalf("module watch timeout = %s, want safe default", got)
	}
}

func TestLoadGatewayTrustedProxiesAndRejectsWholeAddressSpace(t *testing.T) {
	t.Setenv("GATEWAY_TRUSTED_PROXIES", "10.0.0.0/24, ::1")
	cfg := Load()
	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0] != "10.0.0.0/24" {
		t.Fatalf("trusted proxies = %#v", cfg.TrustedProxies)
	}
	if err := cfg.ValidateTrustedProxies(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_TRUSTED_PROXIES", "0.0.0.0/0")
	if err := Load().ValidateTrustedProxies(); err == nil {
		t.Fatal("whole address space was accepted")
	}
}
