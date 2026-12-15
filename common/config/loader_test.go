package config

import (
	"os"
	"path/filepath"
	"testing"
)

func resetProjectRootForTest(t *testing.T) {
	t.Helper()
	projectRootMu.Lock()
	previousRoot := projectRoot
	projectRoot = ""
	projectRootMu.Unlock()
	t.Cleanup(func() {
		projectRootMu.Lock()
		projectRoot = previousRoot
		projectRootMu.Unlock()
	})
}

func TestLoadEnvKeepsInjectedDeploymentValue(t *testing.T) {
	resetProjectRootForTest(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("POSTGRES_PORT=15432\nREDIS_PORT=16379\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROJECT_ROOT", root)
	t.Setenv("POSTGRES_PORT", "25432")
	t.Setenv("REDIS_PORT", "26379")
	LoadEnv()
	if got := os.Getenv("POSTGRES_PORT"); got != "25432" {
		t.Fatalf("POSTGRES_PORT = %q, want injected port 25432", got)
	}
	if got := os.Getenv("REDIS_PORT"); got != "26379" {
		t.Fatalf("REDIS_PORT = %q, want injected port 26379", got)
	}
}

func TestDevelopmentEncryptionKeyIsAES256Length(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "")
	key := LoadEncryptionKey()
	if len(key) != 32 {
		t.Fatalf("development encryption key length = %d, want 32", len(key))
	}
}

func TestLoadEnvRespectsNativeLaunchScope(t *testing.T) {
	resetProjectRootForTest(t)
	root := t.TempDir()
	const dotenv = "META_SERVICE_CLIENT_SECRET=from-file\nQUALITY_SERVICE_CLIENT_SECRET=other\nTRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET=shared\n"
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte(dotenv), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROJECT_ROOT", root)
	t.Setenv("META_SERVICE_CLIENT_SECRET", "injected")
	denied := []string{"QUALITY_SERVICE_CLIENT_SECRET", "TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET"}
	for _, name := range denied {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ADDP_DEV_ENV_READY", "1")
	LoadEnv()
	LoadEnv()
	if ProjectRoot() != root || os.Getenv("META_SERVICE_CLIENT_SECRET") != "injected" {
		t.Fatal("native load lost project root or injected identity")
	}
	for _, name := range denied {
		if _, ok := os.LookupEnv(name); ok {
			t.Fatalf("native load restored %s", name)
		}
	}
	t.Setenv("ADDP_DEV_ENV_READY", "")
	LoadEnv()
	if os.Getenv("QUALITY_SERVICE_CLIENT_SECRET") != "other" || os.Getenv("META_SERVICE_CLIENT_SECRET") != "injected" {
		t.Fatal("standalone load must fill missing values and keep injected values")
	}
}
