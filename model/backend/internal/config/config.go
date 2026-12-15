package config

import (
	"os"

	commonConfig "github.com/addp/common/config"
)

type Config struct {
	commonConfig.BaseConfig

	// Model 模块特有配置
	Port string

	// System 模块配置
	SystemURL           string
	ServiceClientSecret string

	// Standard 模块配置（用于代理）
	StandardURL string
	MetaURL     string
}

// LoadConfig 加载配置
func LoadConfig() (*Config, error) {

	cfg := &Config{
		Port: commonConfig.GetEnv("MODEL_BACKEND_PORT", "8181"),

		SystemURL:           commonConfig.GetEnv("SYSTEM_URL", "http://localhost:8180"),
		ServiceClientSecret: os.Getenv("MODEL_SERVICE_CLIENT_SECRET"),

		MetaURL:     commonConfig.GetEnv("META_URL", "http://localhost:8082"),
		StandardURL: commonConfig.GetEnv("STANDARD_URL", "http://localhost:8110"),
	}

	commonConfig.LoadDeploymentConfig(&cfg.BaseConfig)

	// 设置 System 服务 URL
	cfg.BaseConfig.SystemServiceURL = cfg.SystemURL

	return cfg, nil
}
