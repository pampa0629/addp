package middleware

import (
	"fmt"

	"github.com/addp/common/schema"
	"gorm.io/gorm"
)

const (
	postgresAccessLogTable = "gateway.api_access_logs"
	mysqlAccessLogTable    = "api_access_logs"
	accessLogVersion       = 2
)

// RequireAccessLog verifies the installed revision with the runtime identity.
func RequireAccessLog(db *gorm.DB) error {
	return schema.Require(db, "gateway", accessLogVersion)
}

// MigrateAccessLog prepares the Gateway-owned access log in the selected database.
func MigrateAccessLog(db *gorm.DB) error {
	switch db.Dialector.Name() {
	case "postgres":
		return schema.Migrate(db, "gateway", accessLogVersion, func(tx *gorm.DB) error {
			if err := tx.Exec(`ALTER TABLE IF EXISTS gateway.api_access_logs
				DROP COLUMN IF EXISTS application_id, DROP COLUMN IF EXISTS api_key_prefix`).Error; err != nil {
				return fmt.Errorf("remove obsolete Gateway access log columns: %w", err)
			}
			return tx.AutoMigrate(&AccessLog{})
		})
	case "mysql":
		return schema.MigrateMySQL(db, "gateway", accessLogVersion, func(conn *gorm.DB) error {
			if err := conn.Exec(`CREATE TABLE IF NOT EXISTS api_access_logs (
				id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
				api_consumer_id BIGINT UNSIGNED,
				service_type VARCHAR(32),
				service_id BIGINT UNSIGNED,
				request_id VARCHAR(128),
				success BOOLEAN DEFAULT FALSE,
				api_credential_prefix VARCHAR(20),
				service_name VARCHAR(255),
				request_method VARCHAR(10),
				request_path TEXT,
				request_params JSON,
				response_status BIGINT,
				response_time_ms BIGINT,
				cache_hit BOOLEAN DEFAULT FALSE,
				rate_limited BOOLEAN DEFAULT FALSE,
				accessed_at DATETIME(6) DEFAULT CURRENT_TIMESTAMP(6)
			) ENGINE=InnoDB`).Error; err != nil {
				return err
			}
			return ensureMySQLAccessLogColumns(conn)
		})
	default:
		return fmt.Errorf("unsupported Gateway access log database %q", db.Dialector.Name())
	}
}

func ensureMySQLAccessLogColumns(db *gorm.DB) error {
	columns := []struct {
		name, definition string
	}{
		{"service_type", "VARCHAR(32)"},
		{"service_id", "BIGINT UNSIGNED"},
		{"request_id", "VARCHAR(128)"},
		{"success", "BOOLEAN DEFAULT FALSE"},
	}
	for _, column := range columns {
		var count int64
		if err := db.Raw(`SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema = DATABASE() AND table_name = 'api_access_logs' AND column_name = ?`, column.name).Scan(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			if err := db.Exec("ALTER TABLE api_access_logs ADD COLUMN " + column.name + " " + column.definition).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
