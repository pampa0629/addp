package config

import "testing"

func TestLoadConfigLoadsSharedDeploymentFields(t *testing.T) {
	// ENCRYPTION_KEY 契约是 32 字节原始密钥的 Base64 编码。
	t.Setenv("ENCRYPTION_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if cfg.DBHost == "" || cfg.DBPort == "" || cfg.DBUser == "" || cfg.DBName == "" {
		t.Fatalf("database config was not loaded: %#v", cfg.BaseConfig)
	}
	if cfg.SearchIndex != "asset_published" {
		t.Fatalf("published Asset index = %q", cfg.SearchIndex)
	}
}

func TestLoadConfigUsesPublishedAssetSearchProjectionName(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("ASSET_SEARCH_INDEX", "asset_published_test")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if cfg.SearchIndex != "asset_published_test" {
		t.Fatalf("published Asset index = %q", cfg.SearchIndex)
	}
}
