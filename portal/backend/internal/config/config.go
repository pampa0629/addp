package config

import (
	"os"

	commonConfig "github.com/addp/common/config"
)

type Config struct {
	Port string

	SystemURL           string
	AssetURL            string
	ServiceClientSecret string
}

func LoadConfig() *Config {
	commonConfig.LoadEnv()

	return &Config{
		Port:                commonConfig.GetEnv("PORTAL_BACKEND_PORT", "8184"),
		SystemURL:           commonConfig.GetEnv("SYSTEM_URL", "http://localhost:8180"),
		AssetURL:            commonConfig.GetEnv("ASSET_URL", "http://localhost:8183"),
		ServiceClientSecret: os.Getenv("PORTAL_SERVICE_CLIENT_SECRET"),
	}
}
