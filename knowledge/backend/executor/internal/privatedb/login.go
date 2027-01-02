// Package privatedb confines the two private Knowledge commands to their runtime login.
package privatedb

import (
	"context"
	"errors"
	"strings"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var ErrLogin = errors.New("dedicated Knowledge login required")

func WithLogin(ctx context.Context, dsn string, use func(*gorm.DB) error) error {
	if strings.TrimSpace(dsn) == "" {
		return ErrLogin
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	// Execution is supported only for a dedicated Knowledge login. In
	// particular a privileged connection with SET ROLE is not equivalent.
	var dedicated bool
	if err := pool.QueryRowContext(ctx, "SELECT session_user = 'addp_knowledge' AND current_user = session_user").Scan(&dedicated); err != nil {
		return err
	}
	if !dedicated {
		return ErrLogin
	}
	return use(db)
}
