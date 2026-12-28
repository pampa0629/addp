package config

import (
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/infra/database"
)

type Config struct {
	commonConfig.BaseConfig

	Port     string
	DBSchema string

	SystemURL           string
	ServiceClientSecret string

	CatalogURL   string
	WorkbenchURL string
	ServiceURL   string

	SearchIndex string
}

func LoadConfig() (*Config, error) {

	cfg := &Config{
		Port:     commonConfig.GetEnv("ASSET_BACKEND_PORT", "8183"),
		DBSchema: "asset",

		SystemURL:           commonConfig.GetEnv("SYSTEM_URL", "http://localhost:8180"),
		ServiceClientSecret: commonConfig.GetEnv("ASSET_SERVICE_CLIENT_SECRET", ""),

		CatalogURL:   commonConfig.GetEnv("CATALOG_URL", "http://localhost:8192"),
		WorkbenchURL: commonConfig.GetEnv("WORKBENCH_URL", "http://localhost:8193"),
		ServiceURL:   commonConfig.GetEnv("SERVICE_URL", "http://localhost:8086"),

		SearchIndex: commonConfig.GetEnv("ASSET_SEARCH_INDEX", "asset_published"),
	}

	commonConfig.LoadDeploymentConfig(&cfg.BaseConfig)
	cfg.BaseConfig.SystemServiceURL = cfg.SystemURL

	return cfg, nil
}

func (c *Config) PlatformDatabase() database.Config {
	return database.Config{
		Host:   commonConfig.GetEnv("POSTGRES_HOST", "localhost"),
		Port:   commonConfig.GetEnv("POSTGRES_PORT", "15432"),
		DBName: commonConfig.GetEnv("POSTGRES_DB", "addp"),
		Schema: c.DBSchema,
	}
}
