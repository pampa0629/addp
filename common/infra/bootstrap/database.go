// Package bootstrap selects the platform infrastructure for a process at startup.
package bootstrap

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/addp/common/config"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/common/infra/database/postgres"
	"gorm.io/gorm"
)

func OpenDatabase(cfg database.Config, options *gorm.Config) (*gorm.DB, error) {
	if err := requirePostgreSQL(); err != nil {
		return nil, err
	}
	dialector, err := postgres.Dialector(cfg)
	if err != nil {
		return nil, err
	}
	return gorm.Open(dialector, options)
}

// OpenPostgreSQLDSN preserves the explicit connection settings of PostgreSQL
// maintenance commands without substituting runtime or deployment credentials.
func OpenPostgreSQLDSN(dsn string, options *gorm.Config) (*gorm.DB, error) {
	if err := requirePostgreSQL(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(dsn) == "" {
		return nil, fmt.Errorf("explicit PostgreSQL DSN is required")
	}
	return gorm.Open(postgres.DialectorFromDSN(dsn), options)
}

// OpenPlatformRuntime uses one runtime identity for the dedicated platform instance.
func OpenPlatformRuntime(pg database.Config, owner string, options *gorm.Config) (*gorm.DB, error) {
	pg.User, pg.Password = os.Getenv("ADDP_DATABASE_RUNTIME_USER"), os.Getenv("ADDP_DATABASE_RUNTIME_PASSWORD")
	if pg.User == "" || pg.Password == "" {
		return nil, fmt.Errorf("platform database runtime credentials are required")
	}
	return OpenRuntimeDatabase(pg, owner, "ADDP_DATABASE_RUNTIME", options)
}

// ReuseBackgroundConnections lets backends with overlapping periodic jobs
// retain a small burst beyond database/sql's two idle connections. It never
// limits active work. Unused connections age out after two 30s check cycles.
func ReuseBackgroundConnections(db *gorm.DB) error {
	pool, err := db.DB()
	if err != nil {
		return err
	}
	pool.SetMaxIdleConns(4)
	pool.SetConnMaxIdleTime(time.Minute)
	return nil
}

// OpenPlatformInstallation connects a module's explicit schema preparation command.
func OpenPlatformInstallation(pg database.Config, owner string) (*gorm.DB, error) {
	if database.UsesMySQLDialect(databaseProvider()) {
		return platformmysql.OpenInstallation(owner)
	}
	pg.User, pg.Password = os.Getenv("ADDP_DATABASE_DEPLOY_USER"), os.Getenv("ADDP_DATABASE_DEPLOY_PASSWORD")
	if pg.User == "" || pg.Password == "" {
		return nil, fmt.Errorf("platform database deployment credentials are required")
	}
	return OpenDatabase(pg, &gorm.Config{})
}

// OpenRuntimeDatabase is for consumers with a MySQL startup contract. The
// physical database and credential prefix belong to the calling process.
func OpenRuntimeDatabase(pg database.Config, mysqlDatabase, credentialPrefix string, options *gorm.Config) (*gorm.DB, error) {
	provider := databaseProvider()
	if !database.UsesMySQLDialect(provider) {
		return OpenDatabase(pg, options)
	}
	cfg := database.Config{
		Host:           os.Getenv("ADDP_MYSQL_HOST"),
		Port:           os.Getenv("ADDP_MYSQL_PORT"),
		DBName:         mysqlDatabase,
		User:           os.Getenv(credentialPrefix + "_USER"),
		Password:       os.Getenv(credentialPrefix + "_PASSWORD"),
		SSLMode:        os.Getenv("ADDP_MYSQL_SSLMODE"),
		ConnectTimeout: 5 * time.Second,
	}
	if cfg.Host == "" || cfg.Port == "" || cfg.User == "" || cfg.Password == "" {
		return nil, fmt.Errorf("MySQL %s startup requires explicit host, port and %s credentials", mysqlDatabase, credentialPrefix)
	}
	return platformmysql.Open(provider, cfg, options)
}

// PostgreSQLDSN supplies the selected connection settings to native migration tools.
func PostgreSQLDSN(cfg database.Config) (string, error) {
	if err := requirePostgreSQL(); err != nil {
		return "", err
	}
	return postgres.DSN(cfg)
}

func requirePostgreSQL() error {
	if provider := databaseProvider(); provider != "postgres" {
		return fmt.Errorf("unsupported platform database provider %q", provider)
	}
	return nil
}

func databaseProvider() string {
	return config.GetEnv("ADDP_INFRA_DATABASE_PROVIDER", "postgres")
}
