// Package mysql assembles a MySQL 8 platform database session.
package mysql

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/addp/common/config"
	"github.com/addp/common/infra/database"
	driver "github.com/go-sql-driver/mysql"
	dialect "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// Dialector opens the selected physical database. Namespace allocation belongs
// to deployment and the migration owner.
func Dialector(cfg database.Config) (gorm.Dialector, error) {
	if cfg.DBName == "" || cfg.Schema != "" {
		return nil, fmt.Errorf("platform MySQL requires a physical database and no PostgreSQL schema")
	}
	tlsMode := ""
	switch cfg.SSLMode {
	case "", "disable":
	case "verify-full":
		tlsMode = "true"
	default:
		return nil, fmt.Errorf("unsupported platform MySQL TLS mode %q", cfg.SSLMode)
	}
	zone := config.GetTimezone()
	location, err := time.LoadLocation(zone)
	if err != nil {
		return nil, fmt.Errorf("platform database timezone: %w", err)
	}
	connection := driver.NewConfig()
	connection.User = cfg.User
	connection.Passwd = cfg.Password
	connection.Net = "tcp"
	connection.Addr = net.JoinHostPort(cfg.Host, cfg.Port)
	connection.DBName = cfg.DBName
	connection.TLSConfig = tlsMode
	connection.Timeout = cfg.ConnectTimeout
	connection.ParseTime = true
	connection.ClientFoundRows = true
	connection.Loc = location
	connection.Params = map[string]string{
		"charset":               "utf8mb4",
		"time_zone":             "'" + zone + "'",
		"transaction_isolation": "'READ-COMMITTED'",
	}
	return &platformDialector{Dialector: &dialect.Dialector{Config: &dialect.Config{
		DSN: connection.FormatDSN(), DSNConfig: connection,
	}}}, nil
}

type platformDialector struct {
	*dialect.Dialector
}

// IsOceanBase uses the server version negotiated during driver initialization.
func (d *platformDialector) IsOceanBase() bool {
	return strings.Contains(d.ServerVersion, "-OceanBase_")
}

// RequiresTransactionRollback recognizes OceanBase's explicit rollback request.
// The caller must still confirm that ROLLBACK succeeded before trying again.
func (d *platformDialector) RequiresTransactionRollback(err error) bool {
	var server *driver.MySQLError
	return d.IsOceanBase() && errors.As(err, &server) && server.Number == 6002 &&
		server.SQLState == [5]byte{'2', '5', '0', '0', '0'}
}
