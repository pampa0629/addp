package repository

import (
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/system/internal/config"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func InitDB(cfg *config.Config) (*gorm.DB, error) {
	connection := cfg.PlatformDatabase()
	connection.Schema = "system"
	db, err := bootstrap.OpenPlatformRuntime(connection, "system", &gorm.Config{Logger: logger.Default.LogMode(logger.Warn)})
	if err != nil {
		return nil, err
	}
	if err := configureRuntimePool(db); err != nil {
		return nil, err
	}
	return db, nil
}

func configureRuntimePool(db *gorm.DB) error {
	if err := bootstrap.ReuseBackgroundConnections(db); err != nil {
		return err
	}
	if db.Dialector.Name() != "postgres" {
		return nil
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	// Overlapping IAM lookups otherwise reconnect on each burst. Keep the
	// shared one-minute idle timeout and the existing active connection limit.
	pool.SetMaxIdleConns(16)
	return nil
}
