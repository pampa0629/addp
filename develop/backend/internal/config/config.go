package config

import (
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/addp/common/infra/database"
)

type Config struct {
	Env        string
	ServerAddr string

	// PostgreSQL 配置
	PostgresHost string
	PostgresPort string
	PostgresDB   string
	DBSchema     string // develop schema

	// System 服务配置（用于获取资源配置和认证）
	SystemServiceURL    string
	DevelopServiceURL   string
	EncryptionKey       []byte
	ServiceClientSecret string

	// 其他模块服务配置（用于算子发现）
	MetaServiceURL     string
	SecurityServiceURL string
	TransferServiceURL string
	ManagerServiceURL  string
	CopilotServiceURL  string

	ExecutionLeaseDuration     time.Duration
	ExecutionHeartbeatInterval time.Duration
	ExecutionClaimInterval     time.Duration

	// Redis 文件审批唤醒订阅
	RedisHost              string
	RedisPort              string
	AdmissionRedisPassword string
}

func Load() (*Config, error) {
	env := getEnv("ENV", "development")

	// 加载加密密钥
	encryptionKey, err := loadEncryptionKey()
	if err != nil {
		return nil, err
	}

	return &Config{
		Env:        env,
		ServerAddr: ":" + getEnv("DEVELOP_BACKEND_PORT", "8185"),

		// PostgreSQL 配置
		PostgresHost: getEnv("POSTGRES_HOST", "localhost"),
		PostgresPort: getEnv("POSTGRES_PORT", "5432"),
		PostgresDB:   getEnv("POSTGRES_DB", "addp"),
		DBSchema:     "develop",

		// System 服务集成
		SystemServiceURL:    getEnv("SYSTEM_URL", "http://localhost:8180"),
		DevelopServiceURL:   getEnv("DEVELOP_URL", "http://localhost:8185"),
		EncryptionKey:       encryptionKey,
		ServiceClientSecret: getEnv("DEVELOP_SERVICE_CLIENT_SECRET", ""),

		// 其他模块服务配置
		MetaServiceURL:     getEnv("META_URL", "http://localhost:8082"),
		SecurityServiceURL: getEnv("SECURITY_URL", "http://localhost:8194"),
		TransferServiceURL: getEnv("TRANSFER_URL", "http://localhost:8083"),
		ManagerServiceURL:  getEnv("MANAGER_URL", "http://localhost:8081"),
		CopilotServiceURL:  getEnv("COPILOT_URL", "http://localhost:8087"),

		ExecutionLeaseDuration:     time.Duration(getEnvAsInt("DEVELOP_EXECUTION_LEASE_SECONDS", 120)) * time.Second,
		ExecutionHeartbeatInterval: time.Duration(getEnvAsInt("DEVELOP_EXECUTION_HEARTBEAT_SECONDS", 30)) * time.Second,
		ExecutionClaimInterval:     time.Duration(getEnvAsInt("DEVELOP_EXECUTION_CLAIM_INTERVAL_SECONDS", 1)) * time.Second,

		// Redis 配置
		RedisHost:              getEnv("REDIS_HOST", "localhost"),
		RedisPort:              getEnv("REDIS_PORT", "16379"),
		AdmissionRedisPassword: os.Getenv("DEVELOP_ADMISSION_REDIS_PASSWORD"),
	}, nil
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvAsBool(key string, defaultValue bool) bool {
	if value, ok := os.LookupEnv(key); ok {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "true", "t", "yes", "y":
			return true
		case "0", "false", "f", "no", "n":
			return false
		}
	}
	return defaultValue
}

func getEnvAsInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		var intVal int
		if _, err := fmt.Sscanf(value, "%d", &intVal); err == nil {
			return intVal
		}
	}
	return defaultValue
}

// loadEncryptionKey 加载加密密钥 (32字节 AES-256)
func loadEncryptionKey() ([]byte, error) {
	keyStr := os.Getenv("ENCRYPTION_KEY")
	if keyStr == "" {
		// 开发环境使用默认密钥
		log.Println("WARNING: ENCRYPTION_KEY not set, using default key (INSECURE for production!)")
		return []byte("addp-dev-encryption-key-2025!!!!"), nil
	}

	// 从 Base64 解码密钥
	key, err := base64.StdEncoding.DecodeString(keyStr)
	if err != nil {
		return nil, fmt.Errorf("Failed to decode ENCRYPTION_KEY: %w", err)
	}

	if len(key) != 32 {
		return nil, fmt.Errorf("ENCRYPTION_KEY must be 32 bytes (256 bits), got %d bytes", len(key))
	}

	return key, nil
}

func (c *Config) PlatformDatabase() database.Config {
	return database.Config{Host: c.PostgresHost, Port: c.PostgresPort, DBName: c.PostgresDB, Schema: c.DBSchema + ",public"}
}
