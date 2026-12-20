package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	commonconfig "github.com/addp/common/config"
	"github.com/addp/common/infra/database"
)

type Config struct {
	commonconfig.BaseConfig
	CPUPython           string
	Port                string
	SystemURL           string
	DevelopURL          string
	ServiceClientSecret string
}

func Load() (*Config, error) {
	commonconfig.LoadEnv()
	if strings.TrimSpace(os.Getenv("ENCRYPTION_KEY")) == "" {
		return nil, fmt.Errorf("ENCRYPTION_KEY is required for inference credentials")
	}
	cfg := &Config{
		CPUPython:           strings.TrimSpace(os.Getenv("INFERENCE_CPU_PYTHON")),
		Port:                commonconfig.GetEnv("INFERENCE_BACKEND_PORT", "8191"),
		DevelopURL:          commonconfig.GetEnv("DEVELOP_URL", "http://localhost:8185"),
		SystemURL:           commonconfig.GetEnv("SYSTEM_URL", "http://localhost:8180"),
		ServiceClientSecret: commonconfig.GetEnv("INFERENCE_SERVICE_CLIENT_SECRET", ""),
	}
	if cfg.CPUPython != "" && !filepath.IsAbs(cfg.CPUPython) {
		return nil, fmt.Errorf("INFERENCE_CPU_PYTHON must be an absolute path")
	}
	commonconfig.LoadDeploymentConfig(&cfg.BaseConfig)
	cfg.BaseConfig.SystemServiceURL = cfg.SystemURL
	if len(cfg.EncryptionKey) != 32 {
		return nil, fmt.Errorf("ENCRYPTION_KEY must decode to 32 bytes")
	}
	return cfg, nil
}

func PlatformDatabase() database.Config {
	return database.Config{Host: commonconfig.GetEnv("POSTGRES_HOST", "localhost"), Port: commonconfig.GetEnv("POSTGRES_PORT", "15432"), DBName: commonconfig.GetEnv("POSTGRES_DB", "addp"), Schema: "inference"}
}
